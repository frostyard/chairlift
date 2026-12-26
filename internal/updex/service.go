package updex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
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
}

func (e *OutcomeUnknownError) Error() string {
	return fmt.Sprintf("lost the connection to the update service: %v", e.Err)
}

// UpdateFeatures updates every feature that is on and returns the result of
// each. A nil error does not mean every feature updated: a feature held by
// the next-boot image gate or a rollback record reports so in its results
// (see SummarizeUpdate).
//
// The service asks for the administrator password itself, and its time limit
// starts after that, so the call has no deadline of its own. Results can come
// with an *ActivationIncompleteError (the extensions merged, a reboot finishes
// the activation) or an *Error (the update failed). The other errors carry
// none: *NotPermittedError, *NotStartedError, *OutcomeUnknownError and
// *ResultsUnreadableError. Under dry-run nothing is called, and the results
// and the error are both nil.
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

// parseReply turns the service's reply into UpdateFeatures's result.
func parseReply(message []byte) ([]FeatureUpdate, error) {
	var reply struct {
		Error      string          `json:"error"`
		Parameters json.RawMessage `json:"parameters"`
	}
	if err := json.Unmarshal(message, &reply); err != nil {
		return nil, &OutcomeUnknownError{Err: fmt.Errorf("unreadable reply: %w", err)}
	}

	switch reply.Error {
	case "", errActivationIncomplete, errUpdateFailed:
		// These carry results; read them below.
	case errPermissionDenied:
		return nil, &NotPermittedError{}
	case errInteractionRequired:
		return nil, &NotStartedError{Reason: "no password window could open, because this session has no PolicyKit agent"}
	case errOperationInProgress:
		return nil, &NotStartedError{Reason: "another updex operation is running. Try again when it has finished"}
	default:
		if strings.HasPrefix(reply.Error, varlinkServicePrefix) {
			return nil, &NotStartedError{Reason: "the updex update service refused the request", Err: errors.New(reply.Error)}
		}
		return nil, &Error{Message: "the updex update service answered " + reply.Error}
	}

	var parameters struct {
		Features json.RawMessage `json:"features"`
		Message  string          `json:"message"`
	}
	var features []FeatureUpdate
	parseErr := json.Unmarshal(reply.Parameters, &parameters)
	if parseErr == nil {
		features, parseErr = parseFeatures(parameters.Features)
	}
	if parseErr != nil {
		log.Printf("updex service: cannot read update results: %v", parseErr)
	}
	reason := parameters.Message
	if reason == "" {
		reason = "the updex update service gave no reason"
	}
	switch {
	case reply.Error == errActivationIncomplete:
		return features, &ActivationIncompleteError{Message: reason}
	case reply.Error == errUpdateFailed:
		return features, &Error{Message: reason}
	case parseErr != nil:
		unreadable := &ResultsUnreadableError{Message: fmt.Sprintf("cannot read update results: %v", parseErr)}
		selfreport.Error(selfreport.CodeUpdexResultsUnreadable, unreadable)
		return nil, unreadable
	}
	return features, nil
}

// parseFeatures reads the features of a reply. Go's decoder turns a null or a
// missing field into a zero value, and a feature without results reads as
// already up to date. So every field that the interface requires must be
// there, or nothing is returned but the error.
func parseFeatures(message json.RawMessage) ([]FeatureUpdate, error) {
	if len(message) == 0 {
		return nil, errors.New("the reply has no features")
	}
	var required []*struct {
		Feature *string `json:"feature"`
		Results []*struct {
			Component  *string `json:"component"`
			Version    *string `json:"version"`
			Downloaded *bool   `json:"downloaded"`
			Installed  *bool   `json:"installed"`
		} `json:"results"`
	}
	if err := json.Unmarshal(message, &required); err != nil {
		return nil, err
	}
	if required == nil {
		return nil, errors.New("features is null")
	}
	for i, feature := range required {
		if feature == nil || feature.Feature == nil || *feature.Feature == "" || feature.Results == nil {
			return nil, fmt.Errorf("feature %d has no name or no results", i)
		}
		for j, r := range feature.Results {
			if r == nil || r.Component == nil || *r.Component == "" || r.Version == nil || r.Downloaded == nil || r.Installed == nil {
				return nil, fmt.Errorf("result %d of feature %q is incomplete", j, *feature.Feature)
			}
		}
	}
	var features []FeatureUpdate
	if err := json.Unmarshal(message, &features); err != nil {
		return nil, err
	}
	return features, nil
}
