package updex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/selfreport"
	"github.com/frostyard/chairlift/internal/varlink"
)

// updex's root service (ADR-0020, ADR-0021). systemd listens on the socket and
// starts one service process for each connection. The service asks polkit about
// the caller, so ChairLift needs no privilege and no policy of its own.
const (
	updateMethod  = "org.frostyard.Updex.UpdateFeatures"
	enableMethod  = "org.frostyard.Updex.EnableFeature"
	disableMethod = "org.frostyard.Updex.DisableFeature"

	errActivationIncomplete = "org.frostyard.Updex.ActivationIncomplete"
	errUpdateFailed         = "org.frostyard.Updex.UpdateFailed"
	errFeatureChangeFailed  = "org.frostyard.Updex.FeatureChangeFailed"
	errOperationInProgress  = "org.frostyard.Updex.OperationInProgress"
	errMethodNotFound       = "org.varlink.service.MethodNotFound"
	errPermissionDenied     = "org.varlink.service.PermissionDenied"
	errInteractionRequired  = "io.systemd.InteractiveAuthenticationRequired"
	// Every other error of this interface refuses the call itself.
	varlinkServicePrefix = "org.varlink.service."
)

// serviceSocket is where systemd listens for updex's service. It is a variable
// only so that the tests can put a fake service behind the exported functions.
var serviceSocket = "/run/frostyard/org.frostyard.Updex"

// NeedsNewerSystem is the reason of a NotStartedError when the running systemd
// is older than updex's service needs.
const NeedsNewerSystem = "this needs a newer system, with systemd 262 or later"

// minSystemd is the version in the condition of updex's socket unit.
const minSystemd = 262

// systemctlPath is absolute because PATH can name another systemd first, such
// as Homebrew's. It is a variable only for the tests.
var systemctlPath = "/usr/bin/systemctl"

// systemdTooOld reports whether the running systemd is older than minSystemd.
// It asks the service manager for its version, not the installed program. It is
// false when there is no readable answer, so that an unknown version never
// reads as an old system.
func systemdTooOld(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{"show", "--property=Version", "--value"}
	var out bytes.Buffer
	trace := cmdlog.Start(systemctlPath, args...)
	cmd := exec.CommandContext(ctx, systemctlPath, args...)
	cmd.Stdout, cmd.Stderr = trace.Stdout(&out), trace.Stderr(nil)
	err := cmd.Run()
	trace.End(err)
	if err != nil {
		return false
	}
	// For example "257.13-1~deb13u1".
	version := strings.TrimSpace(out.String())
	end := strings.IndexFunc(version, func(r rune) bool { return r < '0' || r > '9' })
	if end < 0 {
		end = len(version)
	}
	major, err := strconv.Atoi(version[:end])
	return err == nil && major < minSystemd
}

// NotStartedError is returned when the operation did not run, so nothing
// changed: the service is missing, it refused the call, or updex is busy.
type NotStartedError struct {
	// Reason is the diagnostic explanation, without the underlying cause.
	Reason string
	// Err is the cause, for the log. It may be nil.
	Err     error
	display string // optional UI wording; Error keeps the diagnostic text
}

func (e *NotStartedError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s (%v)", e.Reason, e.Err)
	}
	return e.Reason
}

func (e *NotStartedError) Unwrap() error { return e.Err }

// DisplayReason completes the on-screen sentences "Nothing was updated: ..."
// and "Nothing was changed: ...".
func (e *NotStartedError) DisplayReason() string {
	if e.display != "" {
		return e.display
	}
	return e.Reason
}

// NotPermittedError is returned when polkit gave no permission: the user
// dismissed the password question, or may not do this.
// The service does not say which, and nothing changed either way. It is a
// context.Canceled, so the job queue ends the job as canceled, not as failed.
type NotPermittedError struct{}

func (*NotPermittedError) Error() string { return "administrator permission was not given" }

func (*NotPermittedError) Unwrap() error { return context.Canceled }

// OutcomeUnknownError is returned when the call reached the service and no
// readable answer came back. The operation may not have started, may have
// finished, or may still run, because the service goes on without its caller.
// Never repeat the call on its own after this error.
type OutcomeUnknownError struct {
	Err error
	// Unreadable is set when an answer came but could not be read, and not
	// when the connection was lost.
	Unreadable bool
}

func (e *OutcomeUnknownError) Error() string {
	if e.Unreadable {
		return fmt.Sprintf("cannot read the answer of the updex service: %v", e.Err)
	}
	return fmt.Sprintf("lost the connection to the updex service: %v", e.Err)
}

// UpdateFeatures updates every feature that is on and returns the result of
// each. A nil error does not mean every feature updated: a feature held by
// the next-boot image gate or a rollback record reports so in its results
// (see SummarizeUpdate).
//
// The service asks for the administrator password itself. The call has no
// deadline of its own. Results can come with an *ActivationIncompleteError
// (the extensions merged, a reboot finishes the activation) or an *Error (the
// update failed). The other errors carry none: *NotPermittedError,
// *NotStartedError and *OutcomeUnknownError. Under dry-run nothing is called,
// and the results and the error are both nil.
func UpdateFeatures(ctx context.Context) ([]FeatureUpdate, error) {
	return updateFeatures(ctx, varlink.DialSocket(serviceSocket))
}

// updateFeatures is UpdateFeatures with the connection as a test seam.
func updateFeatures(ctx context.Context, dial varlink.DialFunc) (results []FeatureUpdate, err error) {
	err = callService(ctx, dial, updateMethod, map[string]any{}, func(message []byte) (err error) {
		results, err = parseReply(message)
		return err
	})
	return results, err
}

// EnableFeature asks updex to save the on setting, install the feature's
// applicable extensions and refresh them in one authorized operation. A nil
// error confirms the saved setting, not that it took effect or that an
// extension is active. The service can skip steps without an error.
//
// The service asks for administrator permission itself, and the call has no
// deadline of its own. The errors are *NotPermittedError, *NotStartedError,
// *OutcomeUnknownError, and *Error with the service's own text when the change
// failed, possibly after saving the setting. Under dry-run nothing is called
// and the error is nil.
func EnableFeature(ctx context.Context, name string) error {
	parameters := map[string]any{"feature": name, "now": true}
	return callService(ctx, varlink.DialSocket(serviceSocket), enableMethod, parameters, parseChangeReply)
}

// DisableFeature only saves the off setting. It does not request an unmerge
// or remove any files. The authorization, errors and dry-run behavior are as
// for EnableFeature.
func DisableFeature(ctx context.Context, name string) error {
	return callService(ctx, varlink.DialSocket(serviceSocket), disableMethod, map[string]any{"feature": name}, parseChangeReply)
}

// callService shows the call in the console, makes it and gives the reply to
// parse. Under dry-run it only says what it would call.
func callService(ctx context.Context, dial varlink.DialFunc, method string, parameters map[string]any, parse func([]byte) error) error {
	if dryRun {
		log.Printf("[DRY-RUN] would call: %s", method)
		cmdlog.DryRunCall(method)
		return nil
	}
	trace := cmdlog.Call(method)
	message, err := exchange(ctx, dial, method, parameters)
	if err == nil {
		err = parse(message)
	}
	trace.End(err)
	return err
}

// exchange keeps the feature service's availability and outcome messages.
func exchange(ctx context.Context, dial varlink.DialFunc, method string, parameters map[string]any) ([]byte, error) {
	message, err := varlink.Exchange(ctx, dial, method, parameters, nil)
	if err == nil {
		return message, nil
	}
	var callErr *varlink.CallError
	if !errors.As(err, &callErr) {
		return nil, &OutcomeUnknownError{Err: err}
	}
	switch callErr.Phase {
	case varlink.Encode:
		const explanation = " could not make the request"
		return nil, &NotStartedError{Reason: "ChairLift" + explanation, Err: err, display: launchmode.DisplayName + explanation}
	case varlink.Dial:
		if systemdTooOld(ctx) {
			log.Printf("updex service: %v", err)
			return nil, &NotStartedError{Reason: NeedsNewerSystem}
		}
		return nil, &NotStartedError{Reason: "the updex service is not available", Err: err}
	case varlink.Send:
		return nil, &NotStartedError{Reason: "the updex service did not take the request", Err: err}
	default:
		return nil, &OutcomeUnknownError{Err: err}
	}
}

// refusal is the error for a reply that says why the operation did not run.
func refusal(errorName string) error {
	switch errorName {
	case errPermissionDenied:
		return &NotPermittedError{}
	case errInteractionRequired:
		return &NotStartedError{Reason: "no password window could open, because this session has no PolicyKit agent"}
	case errOperationInProgress:
		return &NotStartedError{Reason: "another updex operation is running. Try again when it has finished"}
	case errMethodNotFound:
		return &NotStartedError{Reason: "the installed updex does not offer this", Err: errors.New(errorName)}
	}
	if strings.HasPrefix(errorName, varlinkServicePrefix) {
		return &NotStartedError{Reason: "the updex service refused the request", Err: errors.New(errorName)}
	}
	return &Error{Message: "the updex service answered " + errorName}
}

// parseChangeReply turns the reply to EnableFeature or DisableFeature into
// their result. Only a reply that names the saved file and no failed step says
// that the setting was saved.
func parseChangeReply(message []byte) error {
	errorName, parameters, err := parseEnvelope(message)
	if err != nil {
		return &OutcomeUnknownError{Err: err, Unreadable: true}
	}
	switch errorName {
	case "":
		var steps struct {
			DropIn string   `json:"drop_in"`
			Failed []string `json:"failed,omitempty"`
		}
		err := decodeStrict(parameters["steps"], reflect.ValueOf(&steps).Elem(), "steps")
		if err == nil && (steps.DropIn == "" || len(steps.Failed) > 0) {
			err = errors.New("the steps do not say that the setting was saved")
		}
		if err != nil {
			return &OutcomeUnknownError{Err: err, Unreadable: true}
		}
		return nil
	case errFeatureChangeFailed:
		return &Error{Message: serviceMessage(parameters)}
	}
	return refusal(errorName)
}

// serviceMessage is the service's own text for people about an error.
func serviceMessage(parameters map[string]any) string {
	if text, _ := parameters["message"].(string); text != "" {
		return text
	}
	return "the updex service gave no reason"
}

// parseReply turns the service's reply into UpdateFeatures's result. Only a
// complete final reply says how the update ended.
func parseReply(message []byte) ([]FeatureUpdate, error) {
	errorName, parameters, err := parseEnvelope(message)
	if err != nil {
		return nil, &OutcomeUnknownError{Err: err, Unreadable: true}
	}

	switch errorName {
	case "", errActivationIncomplete, errUpdateFailed:
		// These carry results; read them below.
	default:
		return nil, refusal(errorName)
	}

	var features []FeatureUpdate
	parseErr := decodeStrict(parameters["features"], reflect.ValueOf(&features).Elem(), "features")
	if parseErr != nil {
		features = nil // no half-read results
		log.Printf("updex service: cannot read update results: %v", parseErr)
	}
	reason := serviceMessage(parameters)
	switch {
	case errorName == errActivationIncomplete:
		return features, &ActivationIncompleteError{Message: reason}
	case errorName == errUpdateFailed:
		return features, &Error{Message: reason}
	case parseErr != nil:
		unreadable := &OutcomeUnknownError{Err: parseErr, Unreadable: true}
		selfreport.Error(selfreport.CodeUpdexResultsUnreadable, unreadable)
		return nil, unreadable
	}
	return features, nil
}

// parseEnvelope accepts only a final reply for a feature call.
func parseEnvelope(message []byte) (string, map[string]any, error) {
	reply, err := varlink.ParseReply(message)
	if err != nil {
		return "", nil, err
	}
	if reply.Continues {
		return "", nil, errors.New("the reply is not the final one")
	}
	return reply.Error, reply.Parameters, nil
}

// decodeStrict stores the decoded JSON value in target and is the one place
// that checks results against updex's types, at every depth. encoding/json
// turns a null or a missing field into a zero value, and zero values read as
// "already up to date". Here a field is optional only when updex's JSON tag
// lets updex leave it out (omitempty, omitzero), as the interface's nullable
// types do; for those, null is the same as absent. Everything else must be
// there with its own type, a list has no null element, and a feature or
// component has a name. Fields that updex's types do not have are ignored: a
// newer updex may add them.
func decodeStrict(value any, target reflect.Value, path string) error {
	switch target.Kind() {
	case reflect.String:
		text, ok := value.(string)
		if !ok {
			return fmt.Errorf("%s is not a string", path)
		}
		target.SetString(text)
	case reflect.Bool:
		flag, ok := value.(bool)
		if !ok {
			return fmt.Errorf("%s is not a boolean", path)
		}
		target.SetBool(flag)
	case reflect.Slice:
		list, ok := value.([]any)
		if !ok {
			return fmt.Errorf("%s is not a list", path)
		}
		target.Set(reflect.MakeSlice(target.Type(), len(list), len(list)))
		for i, element := range list {
			if err := decodeStrict(element, target.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case reflect.Struct:
		object, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("%s is not an object", path)
		}
		for i := range target.NumField() {
			name, options, _ := strings.Cut(target.Type().Field(i).Tag.Get("json"), ",")
			if name == "-" {
				continue // not part of the JSON form
			}
			field, fieldPath := object[name], path+"."+name
			if field == nil && strings.Contains(options, "omit") {
				continue
			}
			if err := decodeStrict(field, target.Field(i), fieldPath); err != nil {
				return err
			}
			if (name == "feature" || name == "component") && field == "" {
				return fmt.Errorf("%s is empty", fieldPath)
			}
		}
	default:
		return fmt.Errorf("%s: ChairLift cannot read a %s", path, target.Type())
	}
	return nil
}
