package updex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"reflect"
	"strings"

	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/selfreport"
)

// updex's root service (ADR-0020). systemd listens on the socket and starts
// one service process for each connection. The service asks polkit about the
// caller, so ChairLift needs no privilege and no policy of its own.
const (
	updateMethod = "org.frostyard.Updex.UpdateFeatures"

	errActivationIncomplete = "org.frostyard.Updex.ActivationIncomplete"
	errUpdateFailed         = "org.frostyard.Updex.UpdateFailed"
	errOperationInProgress  = "org.frostyard.Updex.OperationInProgress"
	errPermissionDenied     = "org.varlink.service.PermissionDenied"
	errInteractionRequired  = "io.systemd.InteractiveAuthenticationRequired"
	// Every other error of this interface refuses the call itself.
	varlinkServicePrefix = "org.varlink.service."
)

// serviceSocket is where systemd listens for updex's service. It is a variable
// only so that the tests can put a fake service behind UpdateFeatures.
var serviceSocket = "/run/frostyard/org.frostyard.Updex"

// NotStartedError is returned by UpdateFeatures when no update ran, so
// nothing changed: the service is missing, it refused the call, or updex is
// busy.
type NotStartedError struct {
	// Reason completes the sentence "Nothing was updated: ...".
	Reason string
	// Err is the cause, for the log. It may be nil.
	Err error
}

func (e *NotStartedError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s (%v)", e.Reason, e.Err)
	}
	return e.Reason
}

func (e *NotStartedError) Unwrap() error { return e.Err }

// NotPermittedError is returned by UpdateFeatures when polkit gave no
// permission: the user dismissed the password question, or may not update.
// The service does not say which, and nothing changed either way. It is a
// context.Canceled, so the job queue ends the job as canceled, not as failed.
type NotPermittedError struct{}

func (*NotPermittedError) Error() string { return "administrator permission was not given" }

func (*NotPermittedError) Unwrap() error { return context.Canceled }

// OutcomeUnknownError is returned by UpdateFeatures when the call reached the
// service and no readable answer came back. The update may not have started,
// may have finished, or may still run, because the service goes on without
// its caller. Never run the update again on its own after this error.
type OutcomeUnknownError struct {
	Err error
	// Unreadable is set when an answer came but could not be read, and not
	// when the connection was lost.
	Unreadable bool
}

func (e *OutcomeUnknownError) Error() string {
	if e.Unreadable {
		return fmt.Sprintf("cannot read the answer of the update service: %v", e.Err)
	}
	return fmt.Sprintf("lost the connection to the update service: %v", e.Err)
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
	return updateFeatures(ctx, dialSocket(serviceSocket))
}

// dialFunc connects to updex's service.
type dialFunc func(ctx context.Context) (net.Conn, error)

func dialSocket(path string) dialFunc {
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}
}

// updateFeatures is UpdateFeatures with the connection as a test seam.
func updateFeatures(ctx context.Context, dial dialFunc) ([]FeatureUpdate, error) {
	if dryRun {
		log.Printf("[DRY-RUN] would call: %s", updateMethod)
		cmdlog.DryRunCall(updateMethod)
		return nil, nil
	}
	trace := cmdlog.Call(updateMethod)
	results, err := callUpdate(ctx, dial)
	trace.End(err)
	return results, err
}

// callUpdate makes the one call and waits for its one reply. A Varlink
// message is a JSON object that ends with a NUL byte.
func callUpdate(ctx context.Context, dial dialFunc) ([]FeatureUpdate, error) {
	request, err := json.Marshal(map[string]any{
		"method":     updateMethod,
		"parameters": map[string]bool{"allowInteractiveAuthentication": true},
	})
	if err != nil {
		return nil, &NotStartedError{Reason: "ChairLift could not make the request", Err: err}
	}
	conn, err := dial(ctx)
	if err != nil {
		return nil, &NotStartedError{Reason: "the updex update service is not available", Err: err}
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	if _, err := conn.Write(append(request, 0)); err != nil {
		// The service runs nothing before it has the final NUL byte.
		return nil, &NotStartedError{Reason: "the updex update service did not take the request", Err: err}
	}
	message, err := bufio.NewReader(conn).ReadBytes(0)
	if err != nil {
		return nil, &OutcomeUnknownError{Err: err}
	}
	return parseReply(message[:len(message)-1])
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
	case errPermissionDenied:
		return nil, &NotPermittedError{}
	case errInteractionRequired:
		return nil, &NotStartedError{Reason: "no password window could open, because this session has no PolicyKit agent"}
	case errOperationInProgress:
		return nil, &NotStartedError{Reason: "another updex operation is running. Try again when it has finished"}
	default:
		if strings.HasPrefix(errorName, varlinkServicePrefix) {
			return nil, &NotStartedError{Reason: "the updex update service refused the request", Err: errors.New(errorName)}
		}
		return nil, &Error{Message: "the updex update service answered " + errorName}
	}

	var features []FeatureUpdate
	parseErr := decodeStrict(parameters["features"], reflect.ValueOf(&features).Elem(), "features")
	if parseErr != nil {
		features = nil // no half-read results
		log.Printf("updex service: cannot read update results: %v", parseErr)
	}
	reason, _ := parameters["message"].(string)
	if reason == "" {
		reason = "the updex update service gave no reason"
	}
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

// parseEnvelope reads the parts of a Varlink reply: the error name, which is
// empty for a success, and the parameters. It refuses a reply that announces
// more replies (continues): the call did not ask for them, and the update has
// not ended.
func parseEnvelope(message []byte) (errorName string, parameters map[string]any, err error) {
	var reply map[string]any
	if err := json.Unmarshal(message, &reply); err != nil {
		return "", nil, err
	}
	if reply == nil {
		return "", nil, errors.New("the reply is null")
	}
	if err := uniqueFields(json.NewDecoder(bytes.NewReader(message))); err != nil {
		return "", nil, err
	}
	if value, ok := reply["error"]; ok {
		if errorName, _ = value.(string); errorName == "" {
			return "", nil, errors.New("error is not a name")
		}
	}
	if value, ok := reply["continues"]; ok {
		if more, isBool := value.(bool); !isBool || more {
			return "", nil, errors.New("the reply is not the final one")
		}
	}
	if value, ok := reply["parameters"]; ok {
		if parameters, ok = value.(map[string]any); !ok {
			return "", nil, errors.New("parameters is not an object")
		}
	}
	return errorName, parameters, nil
}

// uniqueFields reads one JSON value and fails if an object in it has a field
// twice. json.Unmarshal silently keeps the last one.
func uniqueFields(d *json.Decoder) error {
	start, err := d.Token()
	if _, nested := start.(json.Delim); err != nil || !nested {
		return err
	}
	seen := map[json.Token]bool{}
	for d.More() {
		if start == json.Delim('{') {
			name, err := d.Token()
			if err != nil {
				return err
			}
			if seen[name] {
				return fmt.Errorf("field %v is there twice", name)
			}
			seen[name] = true
		}
		if err := uniqueFields(d); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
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
