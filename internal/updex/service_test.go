package updex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

// fakeService listens on a socket of its own and gives every connection to
// answer, with the request without its NUL byte. It counts the calls.
type fakeService struct {
	path string

	mu       sync.Mutex
	requests []string
}

func startFakeService(t *testing.T, answer func(conn net.Conn)) *fakeService {
	t.Helper()
	s := &fakeService{path: filepath.Join(t.TempDir(), "updex")}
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

func reply(text string) func(net.Conn) {
	return func(conn net.Conn) { _, _ = io.WriteString(conn, text+"\x00") }
}

// outcome names the type of an UpdateFeatures error.
func outcome(err error) string {
	var (
		plain        *Error
		activation   *ActivationIncompleteError
		unreadable   *ResultsUnreadableError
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
	case errors.As(err, &unreadable):
		return "results unreadable"
	case errors.As(err, &notPermitted):
		return "not permitted"
	case errors.As(err, &notStarted):
		return "not started"
	case errors.As(err, &unknown):
		return "unknown"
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
			name:    "failed with unreadable parameters",
			reply:   reply(`{"error":"org.frostyard.Updex.UpdateFailed","parameters":7}`),
			outcome: "failed", text: "gave no reason",
		},
		{name: "busy", reply: reply(`{"error":"org.frostyard.Updex.OperationInProgress","parameters":{}}`), outcome: "not started", text: "another updex operation is running"},
		{name: "permission denied", reply: reply(`{"error":"org.varlink.service.PermissionDenied","parameters":{}}`), outcome: "not permitted"},
		{name: "no agent", reply: reply(`{"error":"io.systemd.InteractiveAuthenticationRequired","parameters":{}}`), outcome: "not started", text: "no password window"},
		{name: "method unknown", reply: reply(`{"error":"org.varlink.service.MethodNotFound","parameters":{"method":"x"}}`), outcome: "not started", text: "refused the request"},
		{name: "error of a newer updex", reply: reply(`{"error":"org.frostyard.Updex.Later","parameters":{}}`), outcome: "failed", text: "org.frostyard.Updex.Later"},
		{name: "success without features", reply: reply(`{"parameters":{}}`), outcome: "results unreadable"},
		{name: "success without parameters", reply: reply(`{}`), outcome: "results unreadable"},
		{name: "success with wrong features", reply: reply(`{"parameters":{"features":[{"feature":1}]}}`), outcome: "results unreadable"},
		{name: "reply that is not JSON", reply: reply(`{"parameters":`), outcome: "unknown"},
		{name: "connection lost", reply: func(net.Conn) {}, outcome: "unknown", text: "lost the connection"},
		{
			name:    "connection lost inside a success",
			reply:   func(conn net.Conn) { _, _ = io.WriteString(conn, `{"parameters":{"features":[]}}`) },
			outcome: "unknown",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := startFakeService(t, tt.reply)
			got, err := updateFeatures(context.Background(), dialSocket(service.path))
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
	if _, err := updateFeatures(context.Background(), dialSocket(service.path)); err != nil {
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

// A reply that lacks a field of the interface says nothing about the update,
// so it must not read as "already up to date".
func TestUpdateFeaturesRefusesIncompleteResults(t *testing.T) {
	const good = `{"feature":"good","results":[]}`
	for name, features := range map[string]string{
		"null features":           `null`,
		"null feature":            `[null]`,
		"null after a good one":   `[` + good + `,null]`,
		"empty feature":           `[{}]`,
		"no feature name":         `[{"results":[]}]`,
		"empty feature name":      `[{"feature":"","results":[]}]`,
		"no results":              `[{"feature":"dev"}]`,
		"null results":            `[{"feature":"dev","results":null}]`,
		"null result":             `[{"feature":"dev","results":[null]}]`,
		"no component":            `[{"feature":"dev","results":[{"version":"1","downloaded":true,"installed":true}]}]`,
		"empty component":         `[{"feature":"dev","results":[{"component":"","version":"1","downloaded":true,"installed":true}]}]`,
		"no version":              `[{"feature":"dev","results":[{"component":"dev","downloaded":true,"installed":true}]}]`,
		"no downloaded":           `[{"feature":"dev","results":[{"component":"dev","version":"1","installed":true}]}]`,
		"null installed":          `[{"feature":"dev","results":[{"component":"dev","version":"1","downloaded":true,"installed":null}]}]`,
		"wrong type of an option": `[{"feature":"dev","results":[{"component":"dev","version":"1","downloaded":true,"installed":true,"needs_image":1}]}]`,
	} {
		t.Run(name, func(t *testing.T) {
			service := startFakeService(t, reply(`{"parameters":{"features":`+features+`}}`))
			got, err := updateFeatures(context.Background(), dialSocket(service.path))
			if got != nil || outcome(err) != "results unreadable" {
				t.Errorf("= %+v, %v; want unreadable results", got, err)
			}

			// With an error the error stays, without half-read results.
			service = startFakeService(t, reply(`{"error":"org.frostyard.Updex.UpdateFailed","parameters":{"features":`+features+`,"message":"boom"}}`))
			got, err = updateFeatures(context.Background(), dialSocket(service.path))
			if got != nil || outcome(err) != "failed" || !strings.Contains(err.Error(), "boom") {
				t.Errorf("failed update = %+v, %v; want the failure without results", got, err)
			}
		})
	}
}

func TestUpdateFeaturesWithoutTheService(t *testing.T) {
	dir := t.TempDir()
	stopped := filepath.Join(dir, "stopped")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: stopped, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	_ = listener.Close()

	for name, path := range map[string]string{
		"no socket":              filepath.Join(dir, "missing"),
		"nothing listens on it":  stopped,
		"no socket, but a place": dir,
	} {
		t.Run(name, func(t *testing.T) {
			results, err := updateFeatures(context.Background(), dialSocket(path))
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
	_, err := updateFeatures(ctx, dialSocket(service.path))
	if outcome(err) != "unknown" || errors.Is(err, context.Canceled) {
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

	_, err := updateFeatures(context.Background(), dialSocket(service.path))
	SetDryRun(true)
	_, _ = updateFeatures(context.Background(), dialSocket(service.path))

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
