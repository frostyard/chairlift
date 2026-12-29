package updex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/varlink"
)

// fakeService listens on a socket of its own and gives every connection to
// answer, with the request without its NUL byte. It counts the calls.
type fakeService struct {
	path string

	mu       sync.Mutex
	requests []string
}

// startFakeService listens on a relative path in a directory of its own: the
// path of a Unix socket has at most 107 bytes, and TMPDIR can be long.
func startFakeService(t *testing.T, answer func(conn net.Conn)) *fakeService {
	t.Helper()
	t.Chdir(t.TempDir())
	s := &fakeService{path: "updex"}
	listener, err := net.Listen("unix", s.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				request, err := bufio.NewReader(conn).ReadString(0)
				if err != nil {
					return
				}
				s.mu.Lock()
				s.requests = append(s.requests, strings.TrimSuffix(request, "\x00"))
				s.mu.Unlock()
				answer(conn)
			}()
		}
	}()
	return s
}

func (s *fakeService) calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

// useSystemd puts a fake systemctl in place for this test. It runs script only
// for the question about the running systemd's version.
func useSystemd(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "systemctl")
	text := "#!/bin/sh\n[ \"$*\" = 'show --property=Version --value' ] || exit 9\n" + script + "\n"
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	real := systemctlPath
	systemctlPath = path
	t.Cleanup(func() { systemctlPath = real })
}

func reply(text string) func(net.Conn) {
	return func(conn net.Conn) { _, _ = io.WriteString(conn, text+"\x00") }
}

// outcome names the type of an error of the service client.
func outcome(err error) string {
	var (
		plain        *Error
		activation   *ActivationIncompleteError
		notPermitted *NotPermittedError
		notStarted   *NotStartedError
		unknown      *OutcomeUnknownError
	)
	switch {
	case err == nil:
		return "success"
	case errors.As(err, &plain):
		return "failed"
	case errors.As(err, &activation):
		return "activation incomplete"
	case errors.As(err, &notPermitted):
		return "not permitted"
	case errors.As(err, &notStarted):
		return "not started"
	case errors.As(err, &unknown) && unknown.Unreadable:
		return "unreadable"
	case errors.As(err, &unknown):
		return "connection lost"
	}
	return "other: " + err.Error()
}

func TestUpdateFeaturesReadsEveryReply(t *testing.T) {
	const features = `[{"feature":"desktop","results":[{"component":"app","version":"2","downloaded":true,"installed":true,"linked":true}]},` +
		`{"feature":"dev","results":[{"component":"dev","version":"1","downloaded":false,"installed":true,"held_by_rollback":true,"next_action_message":"held at 1"}]}]`
	want := []FeatureUpdate{
		{Feature: "desktop", Results: []TransferUpdate{{Component: "app", Version: "2", Downloaded: true, Installed: true, Linked: true}}},
		{Feature: "dev", Results: []TransferUpdate{{Component: "dev", Version: "1", Installed: true, Held: true, NextActionMessage: "held at 1"}}},
	}

	tests := []struct {
		name    string
		reply   func(net.Conn)
		want    []FeatureUpdate
		outcome string
		text    string
	}{
		{name: "results", reply: reply(`{"parameters":{"features":` + features + `}}`), want: want, outcome: "success"},
		{name: "no enabled feature", reply: reply(`{"parameters":{"features":[]}}`), want: []FeatureUpdate{}, outcome: "success"},
		{name: "a field of a newer updex", reply: reply(`{"parameters":{"features":[],"later":1}}`), want: []FeatureUpdate{}, outcome: "success"},
		{
			name:  "activation incomplete",
			reply: reply(`{"error":"org.frostyard.Updex.ActivationIncomplete","parameters":{"features":` + features + `,"message":"tmpfiles failed"}}`),
			want:  want, outcome: "activation incomplete", text: "tmpfiles failed",
		},
		{
			name:  "failed with results",
			reply: reply(`{"error":"org.frostyard.Updex.UpdateFailed","parameters":{"features":` + features + `,"message":"download failed"}}`),
			want:  want, outcome: "failed", text: "download failed",
		},
		{
			name:  "failed before a feature",
			reply: reply(`{"error":"org.frostyard.Updex.UpdateFailed","parameters":{"features":[],"message":"no config"}}`),
			want:  []FeatureUpdate{}, outcome: "failed", text: "no config",
		},
		{
			name:    "failed without parameters",
			reply:   reply(`{"error":"org.frostyard.Updex.UpdateFailed"}`),
			outcome: "failed", text: "gave no reason",
		},
		{name: "busy", reply: reply(`{"error":"org.frostyard.Updex.OperationInProgress","parameters":{}}`), outcome: "not started", text: "another updex operation is running"},
		{name: "permission denied", reply: reply(`{"error":"org.varlink.service.PermissionDenied","parameters":{}}`), outcome: "not permitted"},
		{name: "no agent", reply: reply(`{"error":"io.systemd.InteractiveAuthenticationRequired","parameters":{}}`), outcome: "not started", text: "no password window"},
		{name: "method unknown", reply: reply(`{"error":"org.varlink.service.MethodNotFound","parameters":{"method":"x"}}`), outcome: "not started", text: "does not offer this"},
		{name: "wrong parameter", reply: reply(`{"error":"org.varlink.service.InvalidParameter","parameters":{"parameter":"x"}}`), outcome: "not started", text: "refused the request"},
		{name: "error of a newer updex", reply: reply(`{"error":"org.frostyard.Updex.Later","parameters":{}}`), outcome: "failed", text: "org.frostyard.Updex.Later"},
		{name: "success without features", reply: reply(`{"parameters":{}}`), outcome: "unreadable"},
		{name: "success without parameters", reply: reply(`{}`), outcome: "unreadable", text: "cannot read the answer"},
		{name: "success with wrong features", reply: reply(`{"parameters":{"features":[{"feature":1}]}}`), outcome: "unreadable"},
		{name: "reply that is not JSON", reply: reply(`{"parameters":`), outcome: "unreadable", text: "cannot read the answer"},
		{name: "connection lost", reply: func(net.Conn) {}, outcome: "connection lost", text: "lost the connection"},
		{
			name:    "connection lost inside a success",
			reply:   func(conn net.Conn) { _, _ = io.WriteString(conn, `{"parameters":{"features":[]}}`) },
			outcome: "connection lost",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := startFakeService(t, tt.reply)
			got, err := updateFeatures(context.Background(), varlink.DialSocket(service.path))
			if o := outcome(err); o != tt.outcome {
				t.Fatalf("outcome = %s (%v), want %s", o, err, tt.outcome)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("results = %#v, want %#v", got, tt.want)
			}
			if tt.text != "" && !strings.Contains(err.Error(), tt.text) {
				t.Errorf("error = %q, want it to contain %q", err, tt.text)
			}
			// Only a missing permission reads as canceled in the job queue.
			if errors.Is(err, context.Canceled) != (tt.outcome == "not permitted") {
				t.Errorf("errors.Is(%v, context.Canceled) = %v", err, errors.Is(err, context.Canceled))
			}
			if calls := service.calls(); len(calls) != 1 {
				t.Errorf("the service got %d calls, want exactly one: %q", len(calls), calls)
			}
		})
	}
}

func TestUpdateFeaturesSendsTheRequest(t *testing.T) {
	service := startFakeService(t, reply(`{"parameters":{"features":[]}}`))
	if _, err := updateFeatures(context.Background(), varlink.DialSocket(service.path)); err != nil {
		t.Fatal(err)
	}
	var got any
	if err := json.Unmarshal([]byte(service.calls()[0]), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"method":     "org.frostyard.Updex.UpdateFeatures",
		"parameters": map[string]any{"allowInteractiveAuthentication": true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("request = %v, want %v", got, want)
	}
}

// UpdateFeatures itself, as the Features page calls it, must reach the service
// on updex's socket and return what the service answers.
func TestUpdateFeaturesEntryPointCallsTheService(t *testing.T) {
	if serviceSocket != "/run/frostyard/org.frostyard.Updex" {
		t.Errorf("serviceSocket = %q is not updex's socket", serviceSocket)
	}
	service := startFakeService(t, reply(`{"error":"org.frostyard.Updex.UpdateFailed","parameters":{"features":[`+
		`{"feature":"desktop","results":[{"component":"app","version":"2","downloaded":true,"installed":true}]}],"message":"download failed"}}`))
	real := serviceSocket
	serviceSocket = service.path
	t.Cleanup(func() {
		serviceSocket = real
		SetDryRun(false)
	})

	got, err := UpdateFeatures(context.Background())
	want := []FeatureUpdate{{Feature: "desktop", Results: []TransferUpdate{{Component: "app", Version: "2", Downloaded: true, Installed: true}}}}
	if !reflect.DeepEqual(got, want) || outcome(err) != "failed" || !strings.Contains(err.Error(), "download failed") {
		t.Errorf("UpdateFeatures = %+v, %v; want the service's answer", got, err)
	}
	if calls := service.calls(); len(calls) != 1 || !strings.Contains(calls[0], `"org.frostyard.Updex.UpdateFeatures"`) {
		t.Errorf("calls = %q, want one UpdateFeatures", calls)
	}

	SetDryRun(true)
	if got, err := UpdateFeatures(context.Background()); got != nil || err != nil {
		t.Errorf("dry run = %v, %v; want nil, nil", got, err)
	}
	if calls := service.calls(); len(calls) != 1 {
		t.Errorf("dry run called the service: %q", calls)
	}
}

// fullFeatures has every field of updex's result types, none of them zero.
const fullFeatures = `[{
	"feature": "dev",
	"results": [{
		"component": "tool", "version": "2", "downloaded": true, "installed": true,
		"dry_run": true, "error": "e", "next_action_message": "n",
		"removed_versions": ["1"], "removed_other_suite_images": ["i"],
		"held_by_rollback": true, "rejected_version": "3", "needs_image": "x",
		"not_linked": true, "next_boot_image_version": "9", "linked": true
	}],
	"inactive": [{"component": "extra", "missing_requisites": ["base"], "needs_one_of": ["gui"]}],
	"pending_activations": [{"component": "other", "running_version": "1", "linked_version": "2", "deactivate": true}],
	"refresh_skipped": "why"
}]`

// nullableFields are the fields that the interface org.frostyard.Updex marks
// with "?". Every other field is required.
var nullableFields = map[string]bool{
	"inactive": true, "pending_activations": true, "refresh_skipped": true,
	"dry_run": true, "error": true, "next_action_message": true,
	"removed_versions": true, "removed_other_suite_images": true,
	"held_by_rollback": true, "rejected_version": true, "needs_image": true,
	"not_linked": true, "next_boot_image_version": true, "linked": true,
	"missing_requisites": true, "needs_one_of": true, "deactivate": true,
}

// requireNoZero fails for a field that value leaves zero, so that a field that
// a later updex adds cannot be missing from fullFeatures.
func requireNoZero(t *testing.T, value reflect.Value, path string) {
	t.Helper()
	if value.IsZero() || (value.Kind() == reflect.Slice && value.Len() == 0) {
		t.Errorf("fullFeatures does not set %s", path)
		return
	}
	switch value.Kind() {
	case reflect.Slice:
		for i := range value.Len() {
			requireNoZero(t, value.Index(i), path)
		}
	case reflect.Struct:
		for i := range value.NumField() {
			if value.Type().Field(i).Tag.Get("json") == "-" {
				continue
			}
			requireNoZero(t, value.Field(i), path+"."+value.Type().Field(i).Name)
		}
	}
}

// Every place of the results is checked against the interface: a null, a
// missing required field or a wrong type anywhere is not a readable success,
// because it would otherwise read as "already up to date".
func TestUpdateFeaturesChecksEveryPlaceOfTheResults(t *testing.T) {
	parse := func(features any, name string) ([]FeatureUpdate, error) {
		t.Helper()
		reply := map[string]any{"parameters": map[string]any{"features": features, "message": "boom"}}
		if name != "" {
			reply["error"] = name
		}
		message, err := json.Marshal(reply)
		if err != nil {
			t.Fatal(err)
		}
		return parseReply(message)
	}
	var root any
	if err := json.Unmarshal([]byte(fullFeatures), &root); err != nil {
		t.Fatal(err)
	}
	var want []FeatureUpdate
	if err := json.Unmarshal([]byte(fullFeatures), &want); err != nil {
		t.Fatal(err)
	}
	requireNoZero(t, reflect.ValueOf(want), "features")
	if got, err := parse(root, ""); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("full results = %+v, %v; want %+v", got, err, want)
	}

	places := 0
	check := func(place string, readable bool) {
		t.Helper()
		places++
		got, err := parse(root, "")
		if readable && err != nil {
			t.Errorf("%s: %v, want readable results", place, err)
		}
		if !readable && (got != nil || outcome(err) != "unreadable") {
			t.Errorf("%s: %+v, %v; want unreadable results", place, got, err)
		}
		// The service's own error stays, without half-read results.
		if got, err = parse(root, errUpdateFailed); outcome(err) != "failed" || err.Error() != "boom" || (got != nil) != readable {
			t.Errorf("%s in a failed update: %+v, %v", place, got, err)
		}
	}
	// wrong is a value that no field at the place of value can have.
	wrong := func(value any) any {
		if _, ok := value.(string); ok {
			return true
		}
		return "wrong"
	}
	// walk puts faults at value, which set replaces, and at all below it.
	var walk func(value any, path string, nullable bool, set func(any))
	walk = func(value any, path string, nullable bool, set func(any)) {
		set(nil)
		check(path+" null", nullable)
		set(wrong(value))
		check(path+" of a wrong type", false)
		set(value)
		switch value := value.(type) {
		case []any:
			for i, element := range value {
				walk(element, path+"[]", false, func(v any) { value[i] = v })
			}
		case map[string]any:
			for name, field := range value {
				fieldPath := path + "." + name
				delete(value, name)
				check(fieldPath+" missing", nullableFields[name])
				value[name] = field
				if name == "feature" || name == "component" {
					value[name] = ""
					check(fieldPath+" empty", false)
					value[name] = field
				}
				walk(field, fieldPath, nullableFields[name], func(v any) { value[name] = v })
			}
		}
	}
	walk(root, "features", false, func(v any) { root = v })
	if places < 70 {
		t.Errorf("checked only %d places", places)
	}
}

// updex can keep a field out of the JSON form. Its absence is not a fault.
func TestDecodeStrictSkipsFieldsOutsideTheJSON(t *testing.T) {
	var got struct {
		Name  string `json:"name"`
		Class string `json:"-"`
	}
	err := decodeStrict(map[string]any{"name": "dev", "-": "x"}, reflect.ValueOf(&got).Elem(), "value")
	if err != nil || got.Name != "dev" || got.Class != "" {
		t.Errorf("= %+v, %v; want only the name", got, err)
	}
}

// Empty strings that the interface gives a meaning are not faults.
func TestUpdateFeaturesReadsEmptyVersions(t *testing.T) {
	got, err := parseReply([]byte(`{"parameters":{"features":[{"feature":"dev",` +
		`"results":[{"component":"tool","version":"","downloaded":false,"installed":false,"error":"offline"}],` +
		`"pending_activations":[{"component":"other","running_version":"","linked_version":""}]}]}}`))
	if err != nil || len(got) != 1 || got[0].Results[0].Error != "offline" {
		t.Errorf("= %+v, %v; want the results", got, err)
	}
}

// Only a well-formed final reply says how the update ended.
func TestUpdateFeaturesRefusesAReplyThatIsNotFinal(t *testing.T) {
	const parameters = `"parameters":{"features":[],"message":"boom"}`
	for name, tc := range map[string]struct{ reply, outcome string }{
		"continues":                {`{"continues":true,` + parameters + `}`, "unreadable"},
		"continues with an error":  {`{"continues":true,"error":"org.frostyard.Updex.UpdateFailed",` + parameters + `}`, "unreadable"},
		"continues with a refusal": {`{"continues":true,"error":"org.varlink.service.PermissionDenied"}`, "unreadable"},
		"continues null":           {`{"continues":null,` + parameters + `}`, "unreadable"},
		"continues of wrong type":  {`{"continues":"no",` + parameters + `}`, "unreadable"},
		"null":                     {`null`, "unreadable"},
		"list":                     {`[]`, "unreadable"},
		"error null":               {`{"error":null,` + parameters + `}`, "unreadable"},
		"error empty":              {`{"error":"",` + parameters + `}`, "unreadable"},
		"error of wrong type":      {`{"error":1,` + parameters + `}`, "unreadable"},
		"parameters null":          {`{"parameters":null}`, "unreadable"},
		"parameters a list":        {`{"parameters":[]}`, "unreadable"},
		"continues twice":          {`{"continues":true,"continues":false,` + parameters + `}`, "unreadable"},
		"nested field twice":       {`{"parameters":{"features":[{"feature":"dev","results":null,"results":[]}]}}`, "unreadable"},
		"same field in two places": {`{"parameters":{"features":[{"feature":"a","results":[]},{"feature":"b","results":[]}]}}`, "success"},
		"final":                    {`{"continues":false,` + parameters + `}`, "success"},
	} {
		t.Run(name, func(t *testing.T) {
			service := startFakeService(t, reply(tc.reply))
			got, err := updateFeatures(context.Background(), varlink.DialSocket(service.path))
			if outcome(err) != tc.outcome || (tc.outcome == "unreadable" && got != nil) {
				t.Errorf("= %+v, %v; want %s", got, err, tc.outcome)
			}
			if calls := service.calls(); len(calls) != 1 {
				t.Errorf("the service got %d calls, want one", len(calls))
			}
		})
	}
}

func TestUpdateFeaturesWithoutTheService(t *testing.T) {
	useSystemd(t, "echo 262.1-1")
	t.Chdir(t.TempDir())
	const stopped = "stopped"
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: stopped, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	_ = listener.Close()

	for name, path := range map[string]string{
		"no socket":              "missing",
		"nothing listens on it":  stopped,
		"no socket, but a place": ".",
	} {
		t.Run(name, func(t *testing.T) {
			results, err := updateFeatures(context.Background(), varlink.DialSocket(path))
			if results != nil || outcome(err) != "not started" || !strings.Contains(err.Error(), "not available") {
				t.Errorf("= %v, %v; want the service not available", results, err)
			}
		})
	}
}

// The request ends with its NUL byte, so the service never runs a call that
// was cut off: nothing changed.
func TestUpdateFeaturesRequestNotTaken(t *testing.T) {
	client, server := net.Pipe()
	_ = server.Close()
	_, err := updateFeatures(context.Background(), func(context.Context) (net.Conn, error) { return client, nil })
	if outcome(err) != "not started" {
		t.Errorf("error = %v, want not started", err)
	}
}

// A person can take as long as they like for the password, and the update can
// then take its whole time in the service.
func TestUpdateFeaturesWaitsForThePassword(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		go func() {
			defer func() { _ = server.Close() }()
			_, _ = bufio.NewReader(server).ReadString(0)
			time.Sleep(time.Hour)
			reply(`{"parameters":{"features":[]}}`)(server)
		}()
		started := time.Now()
		_, err := updateFeatures(context.Background(), func(context.Context) (net.Conn, error) { return client, nil })
		if err != nil {
			t.Errorf("after %v: %v, want the answer", time.Since(started), err)
		}
	})
}

// The end of the caller's context after the call says nothing about the update.
func TestUpdateFeaturesContextEndsDuringTheCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	service := startFakeService(t, func(conn net.Conn) {
		cancel()
		_, _ = conn.Read(make([]byte, 1)) // until the client leaves
	})
	_, err := updateFeatures(ctx, varlink.DialSocket(service.path))
	if outcome(err) != "connection lost" || errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want an unknown outcome that does not read as canceled", err)
	}
}

func TestUpdateFeaturesDryRunCallsNothing(t *testing.T) {
	SetDryRun(true)
	t.Cleanup(func() { SetDryRun(false) })
	results, err := updateFeatures(context.Background(), func(context.Context) (net.Conn, error) {
		t.Error("dry run connected to the service")
		return nil, errors.New("dry run")
	})
	if results != nil || err != nil {
		t.Errorf("dry run = %v, %v; want nil, nil", results, err)
	}
}

func TestUpdateFeaturesShowsInTheConsole(t *testing.T) {
	var events []cmdlog.Event
	cmdlog.SetSink(func(e cmdlog.Event) { events = append(events, e) })
	t.Cleanup(func() {
		cmdlog.SetSink(nil)
		SetDryRun(false)
	})
	service := startFakeService(t, reply(`{"error":"org.varlink.service.PermissionDenied","parameters":{}}`))

	_, err := updateFeatures(context.Background(), varlink.DialSocket(service.path))
	SetDryRun(true)
	_, _ = updateFeatures(context.Background(), varlink.DialSocket(service.path))

	if len(events) != 3 {
		t.Fatalf("events = %+v, want a start, an end and a dry run", events)
	}
	for i, kind := range []cmdlog.Kind{cmdlog.KindStart, cmdlog.KindEnd, cmdlog.KindDryRun} {
		if events[i].Kind != kind || !events[i].Call {
			t.Errorf("event %d = %+v, want kind %d of a call", i, events[i], kind)
		}
	}
	if got := events[0].Argv; !reflect.DeepEqual(got, []string{updateMethod}) {
		t.Errorf("the console names %q, want the method", got)
	}
	if events[1].Err != err || err == nil {
		t.Errorf("the console ends with %v, want %v", events[1].Err, err)
	}
}

// changes are the two feature changes, as the Features page calls them.
var changes = []struct {
	name, method string
	call         func(context.Context, string) error
}{
	{"enable", "org.frostyard.Updex.EnableFeature", EnableFeature},
	{"disable", "org.frostyard.Updex.DisableFeature", DisableFeature},
}

// useService puts the exported functions on the fake service for this test.
func useService(t *testing.T, path string) {
	t.Helper()
	real := serviceSocket
	serviceSocket = path
	t.Cleanup(func() { serviceSocket = real })
}

// One change is one call, so polkit asks at most once. Only enabling asks
// to download and activate extensions; disabling still saves the setting only.
func TestFeatureChangeIsOneCallAndOnlyEnableRequestsNow(t *testing.T) {
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			service := startFakeService(t, reply(`{"parameters":{"steps":{"drop_in":"/etc/updex/demo.feature.d/00-updex.conf"}}}`))
			useService(t, service.path)
			if err := change.call(context.Background(), "demo"); err != nil {
				t.Fatal(err)
			}
			calls := service.calls()
			if len(calls) != 1 {
				t.Fatalf("the service got %d calls, want one: %q", len(calls), calls)
			}
			var got any
			if err := json.Unmarshal([]byte(calls[0]), &got); err != nil {
				t.Fatal(err)
			}
			parameters := map[string]any{"feature": "demo", "allowInteractiveAuthentication": true}
			if change.name == "enable" {
				parameters["now"] = true
			}
			want := map[string]any{"method": change.method, "parameters": parameters}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("request = %v, want %v", got, want)
			}
		})
	}
}

// Only a well-formed answer that names the saved file is a success. A lost
// connection and an unreadable answer are an unknown outcome, never a failure
// or a success, and the call is not repeated.
func TestFeatureChangeReadsEveryReply(t *testing.T) {
	const refused = "This system has no feature with this name. Nothing was changed."
	tests := []struct {
		name    string
		reply   func(net.Conn)
		outcome string
		text    string
	}{
		{name: "saved", reply: reply(`{"parameters":{"steps":{"drop_in":"/etc/x"}}}`), outcome: "success"},
		{name: "null fields and fields of a newer updex", reply: reply(`{"parameters":{"steps":{"drop_in":"/etc/x","failed":null,"later":1},"later":1}}`), outcome: "success"},
		{
			name:    "refused",
			reply:   reply(`{"error":"org.frostyard.Updex.FeatureChangeFailed","parameters":{"steps":{},"message":"` + refused + `"}}`),
			outcome: "failed", text: refused,
		},
		{
			name:    "setting not saved",
			reply:   reply(`{"error":"org.frostyard.Updex.FeatureChangeFailed","parameters":{"steps":{"failed":["save"]},"message":"The setting of the feature could not be saved."}}`),
			outcome: "failed", text: "The setting of the feature could not be saved.",
		},
		{
			name:    "install failed after saving",
			reply:   reply(`{"error":"org.frostyard.Updex.FeatureChangeFailed","parameters":{"steps":{"drop_in":"/etc/x","failed":["install"]},"message":"The extensions could not be installed."}}`),
			outcome: "failed", text: "The extensions could not be installed.",
		},
		{name: "failed without parameters", reply: reply(`{"error":"org.frostyard.Updex.FeatureChangeFailed"}`), outcome: "failed", text: "gave no reason"},
		{name: "busy", reply: reply(`{"error":"org.frostyard.Updex.OperationInProgress","parameters":{}}`), outcome: "not started", text: "another updex operation is running"},
		{name: "permission denied", reply: reply(`{"error":"org.varlink.service.PermissionDenied","parameters":{}}`), outcome: "not permitted"},
		{name: "no agent", reply: reply(`{"error":"io.systemd.InteractiveAuthenticationRequired","parameters":{}}`), outcome: "not started", text: "no password window"},
		{name: "updex 2.5.0", reply: reply(`{"error":"org.varlink.service.MethodNotFound","parameters":{"method":"x"}}`), outcome: "not started", text: "does not offer this"},
		{name: "error of a newer updex", reply: reply(`{"error":"org.frostyard.Updex.Later","parameters":{}}`), outcome: "failed", text: "org.frostyard.Updex.Later"},
		{name: "no parameters", reply: reply(`{}`), outcome: "unreadable"},
		{name: "no steps", reply: reply(`{"parameters":{}}`), outcome: "unreadable"},
		{name: "steps null", reply: reply(`{"parameters":{"steps":null}}`), outcome: "unreadable"},
		{name: "no saved file", reply: reply(`{"parameters":{"steps":{}}}`), outcome: "unreadable"},
		{name: "saved file null", reply: reply(`{"parameters":{"steps":{"drop_in":null}}}`), outcome: "unreadable"},
		{name: "saved file of a wrong type", reply: reply(`{"parameters":{"steps":{"drop_in":true}}}`), outcome: "unreadable"},
		{name: "a failed step in a success", reply: reply(`{"parameters":{"steps":{"drop_in":"/etc/x","failed":["refresh"]}}}`), outcome: "unreadable"},
		{name: "failed steps of a wrong type", reply: reply(`{"parameters":{"steps":{"drop_in":"/etc/x","failed":"save"}}}`), outcome: "unreadable"},
		{name: "not the final reply", reply: reply(`{"continues":true,"parameters":{"steps":{"drop_in":"/etc/x"}}}`), outcome: "unreadable"},
		{name: "not JSON", reply: reply(`{"parameters":`), outcome: "unreadable"},
		{name: "connection lost", reply: func(net.Conn) {}, outcome: "connection lost"},
		{
			name:    "connection lost inside a success",
			reply:   func(conn net.Conn) { _, _ = io.WriteString(conn, `{"parameters":{"steps":{"drop_in":"/etc/x"}}}`) },
			outcome: "connection lost",
		},
	}
	for _, change := range changes {
		for _, tt := range tests {
			t.Run(change.name+"/"+tt.name, func(t *testing.T) {
				service := startFakeService(t, tt.reply)
				useService(t, service.path)
				err := change.call(context.Background(), "demo")
				if o := outcome(err); o != tt.outcome {
					t.Fatalf("outcome = %s (%v), want %s", o, err, tt.outcome)
				}
				if tt.text != "" && !strings.Contains(err.Error(), tt.text) {
					t.Errorf("error = %q, want it to contain %q", err, tt.text)
				}
				if errors.Is(err, context.Canceled) != (tt.outcome == "not permitted") {
					t.Errorf("errors.Is(%v, context.Canceled) = %v", err, errors.Is(err, context.Canceled))
				}
				if calls := service.calls(); len(calls) != 1 {
					t.Errorf("the service got %d calls, want exactly one: %q", len(calls), calls)
				}
			})
		}
	}
}

// Only a running systemd that says it is older than 262 makes this an old
// system. A lost socket on a newer one, or no readable version, does not.
func TestMissingServiceNamesAnOldSystem(t *testing.T) {
	const (
		old     = "this needs a newer system, with systemd 262 or later"
		missing = "the updex service is not available"
	)
	calls := map[string]func() error{
		"enable":  func() error { return EnableFeature(context.Background(), "demo") },
		"disable": func() error { return DisableFeature(context.Background(), "demo") },
		"update":  func() error { _, err := UpdateFeatures(context.Background()); return err },
	}
	for name, tt := range map[string]struct{ systemctl, want string }{
		"Debian 13":         {"echo 257.13-1~deb13u1", old},
		"the last too old":  {"echo 261", old},
		"the first":         {"echo 262", missing},
		"a candidate":       {"echo 262~rc1-1", missing},
		"newer":             {"echo 263.2-1.fc46", missing},
		"no answer":         {"exit 1", missing},
		"old, but an error": {"echo 257; exit 1", missing},
		"an empty answer":   {"echo", missing},
		"no version":        {"echo unknown 257", missing},
	} {
		for method, call := range calls {
			t.Run(name+"/"+method, func(t *testing.T) {
				useSystemd(t, tt.systemctl)
				t.Chdir(t.TempDir())
				useService(t, "missing")
				err := call()
				var notStarted *NotStartedError
				if !errors.As(err, &notStarted) || notStarted.Reason != tt.want {
					t.Fatalf("= %v, want %q", err, tt.want)
				}
				if tt.want == old && err.Error() != old {
					t.Errorf("error = %q, want the reason alone", err)
				}
			})
		}
	}
	t.Run("no systemctl", func(t *testing.T) {
		useSystemd(t, "")
		systemctlPath += "-missing"
		t.Chdir(t.TempDir())
		useService(t, "missing")
		if err := EnableFeature(context.Background(), "demo"); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("= %v, want %q", err, missing)
		}
	})
}

// A connection that is lost after the request is an unknown result, whatever
// the version of systemd.
func TestLostConnectionIsNotAnOldSystem(t *testing.T) {
	useSystemd(t, "echo 257")
	service := startFakeService(t, func(net.Conn) {})
	useService(t, service.path)
	if err := EnableFeature(context.Background(), "demo"); outcome(err) != "connection lost" {
		t.Errorf("= %v, want a lost connection", err)
	}
}

// Homebrew's shellenv puts its own programs first in PATH, and the cask runs
// ChairLift with it.
func TestSystemctlDoesNotComeFromPath(t *testing.T) {
	if systemctlPath != "/usr/bin/systemctl" {
		t.Errorf("systemctl = %q, want the system's own", systemctlPath)
	}
}

func TestFeatureChangeDryRunCallsNothing(t *testing.T) {
	service := startFakeService(t, reply(`{}`))
	useService(t, service.path)
	var events []cmdlog.Event
	cmdlog.SetSink(func(e cmdlog.Event) { events = append(events, e) })
	SetDryRun(true)
	t.Cleanup(func() {
		cmdlog.SetSink(nil)
		SetDryRun(false)
	})
	for i, change := range changes {
		if err := change.call(context.Background(), "demo"); err != nil {
			t.Errorf("%s in a dry run: %v", change.name, err)
		}
		if len(events) != i+1 || events[i].Kind != cmdlog.KindDryRun || !reflect.DeepEqual(events[i].Argv, []string{change.method}) {
			t.Errorf("console after %s = %+v, want a dry run of %s", change.name, events, change.method)
		}
	}
	if calls := service.calls(); len(calls) != 0 {
		t.Errorf("a dry run called the service: %q", calls)
	}
}

func TestRequestEncodingFailureUsesDisplayNameInTheJobAndConsole(t *testing.T) {
	var end error
	cmdlog.SetSink(func(event cmdlog.Event) {
		if event.Kind == cmdlog.KindEnd {
			end = event.Err
		}
	})
	t.Cleanup(func() { cmdlog.SetSink(nil) })

	err := callService(context.Background(), func(context.Context) (net.Conn, error) {
		t.Fatal("could not encode the request, but connected to updex")
		return nil, nil
	}, updateMethod, map[string]any{"unsupported": make(chan int)}, func([]byte) error {
		t.Fatal("could not encode the request, but parsed a reply")
		return nil
	})
	notStarted, ok := errors.AsType[*NotStartedError](err)
	if !ok {
		t.Fatalf("expected a request that did not start, got %v", err)
	}
	if got := notStarted.Reason; got != "Snow Manager could not make the request" {
		t.Errorf("toast reason = %q", got)
	}
	if got := err.Error(); !strings.HasPrefix(got, "Snow Manager could not make the request (encode request:") {
		t.Errorf("job error = %q", got)
	}
	if end != err {
		t.Errorf("console end error = %v, want the job error %v", end, err)
	}
}
