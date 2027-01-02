package bootc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"

	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/stageexec"
	"github.com/frostyard/chairlift/internal/varlink"
)

// StageScriptPath is the snow-shipped workaround script that pulls the OS
// image via podman and stages it with `bootc switch --transport
// containers-storage`. See the design spec for why plain `bootc upgrade`
// is not used.
const StageScriptPath = "/usr/libexec/bootc-update-stage"

// EventType classifies a ProgressEvent.
type EventType = stageexec.EventType

const (
	EventMessage  = stageexec.EventMessage
	EventComplete = stageexec.EventComplete
)

// ProgressEvent is a single line of progress from the stage script.
type ProgressEvent = stageexec.ProgressEvent

// StageScriptAvailable reports whether the stage script is installed.
func StageScriptAvailable() bool {
	_, err := os.Stat(StageScriptPath)
	return err == nil
}

const (
	imageInterface  = "org.frostyard.SystemImage"
	upgradeMethod   = imageInterface + ".Upgrade"
	imageSocketUnit = "snosi-system-image.socket"
)

// imageSocket can be redirected only by tests in this package.
var imageSocket = "/run/frostyard/org.frostyard.SystemImage"

// StageAvailable is a host capability check, not a connection probe. An image
// with the service installed still offers the action when the listener is down,
// so the user can see why the check didn't start.
func StageAvailable() bool {
	return !absent(imageSocket) || !absent("/usr/lib/systemd/system/"+imageSocketUnit) || StageScriptAvailable()
}

// legacyImage requires absence, not a permission or other lookup failure.
// A stopped or masked unit on a service-capable image is not an old image.
func legacyImage(socket string, absent func(string) bool, stagerPresent func() bool) bool {
	return absent(socket) &&
		absent("/etc/systemd/system/"+imageSocketUnit) &&
		absent("/run/systemd/system/"+imageSocketUnit) &&
		absent("/usr/lib/systemd/system/"+imageSocketUnit) && stagerPresent()
}

func absent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// StageResult is the result of this service invocation, not a snapshot of the
// deployments. A dry run or a legacy run has no Varlink result.
type StageResult struct {
	Outcomes []string
	Message  string
}

// ErrStageNotPermitted reports no authorization, without guessing whether the
// user dismissed a prompt. It ends the queue job as canceled.
var ErrStageNotPermitted error = stageNotPermitted{}

type stageNotPermitted struct{}

func (stageNotPermitted) Error() string {
	return "Administrator permission was not given. No system image update was started."
}
func (stageNotPermitted) Unwrap() error { return context.Canceled }

// StageUpdate asks Snow's system service to check for and stage an update.
// Only an old image with no socket can use the fixed legacy stager. Both paths
// close progressCh, and no request is sent in dry-run mode.
func StageUpdate(ctx context.Context, progressCh chan<- ProgressEvent) (StageResult, error) {
	return stageUpdate(ctx, progressCh, varlink.DialSocket(imageSocket),
		func() bool { return legacyImage(imageSocket, absent, StageScriptAvailable) },
		func() error { return adaptStageError(stageexec.Run(ctx, progressCh, pkexecCommand, StageScriptPath)) })
}

func stageUpdate(ctx context.Context, progressCh chan<- ProgressEvent, dial varlink.DialFunc, legacyAvailable func() bool, legacy func() error) (StageResult, error) {
	closeProgress := true
	defer func() {
		if closeProgress {
			close(progressCh)
		}
	}()
	send := func(text string) {
		select {
		case progressCh <- ProgressEvent{Type: EventMessage, Message: text}:
		case <-ctx.Done():
		}
	}
	if dryRun {
		log.Printf("[DRY-RUN] would call: %s", upgradeMethod)
		cmdlog.DryRunCall(upgradeMethod)
		send("[DRY-RUN] would call " + upgradeMethod)
		return StageResult{}, nil
	}
	trace := cmdlog.Call(upgradeMethod)
	message, err := varlink.Exchange(ctx, dial, upgradeMethod, map[string]any{}, func(reply varlink.Reply) error {
		step, _ := reply.Parameters["step"].(string)
		text, _ := reply.Parameters["message"].(string)
		if reply.Error != "" || step == "" || strings.TrimSpace(text) == "" {
			return errors.New("invalid progress reply")
		}
		// A step introduced by a newer service still has display text.
		trace.Line(text)
		if step == "preparing" {
			// Snow reports this before the stager runs, with no separate
			// signal for checking the registry or pulling the image.
			text = "Checking for a system image update and downloading it if available. This can take several minutes."
		}
		send(text)
		return nil
	})
	if err != nil {
		var callErr *varlink.CallError
		if ctx.Err() == nil && errors.As(err, &callErr) && callErr.Phase == varlink.Dial &&
			errors.Is(callErr, fs.ErrNotExist) && legacyAvailable() {
			const text = "This image has no system image update service. Using the older updater."
			trace.Line(text)
			trace.End(err)
			send(text)
			closeProgress = false // stageexec owns the channel on this path
			return StageResult{}, legacy()
		}
		trace.Line(err.Error())
		friendly := stageExchangeError(err)
		trace.End(friendly)
		return StageResult{}, friendly
	}
	result, err := stageReply(message)
	if err == nil {
		trace.Line(result.Message)
	} else if serviceErr, ok := errors.AsType[*StageServiceError](err); ok && serviceErr.Err != nil {
		trace.Line(serviceErr.Err.Error())
	}
	trace.End(err)
	return result, err
}

// StageServiceError is a display-ready explanation from the service path.
// Transport causes are diagnostic only: a canceled connection does not mean
// the update was canceled.
type StageServiceError struct {
	Message     string
	Err         error
	Unconfirmed bool // the service may have received the request without a final result
}

func (e *StageServiceError) Error() string { return e.Message }

func stageExchangeError(err error) error {
	var callErr *varlink.CallError
	if errors.As(err, &callErr) {
		switch callErr.Phase {
		case varlink.Dial:
			return &StageServiceError{Message: "The system image update service is unavailable. No update was started.", Err: err}
		case varlink.Encode, varlink.Send:
			return &StageServiceError{Message: launchmode.DisplayName + " could not send the system image update request. No update was started.", Err: err}
		case varlink.Decode:
			return unreadableStageReply(err)
		}
	}
	return &StageServiceError{Message: "The connection to the system image update service was lost. The update may still be running.", Err: err, Unconfirmed: true}
}

func unreadableStageReply(err error) error {
	return &StageServiceError{Message: "The system image update service sent an unreadable reply. The update may still be running.", Err: err, Unconfirmed: true}
}

func stageReply(frame []byte) (StageResult, error) {
	reply, err := varlink.ParseReply(frame)
	if err != nil {
		return StageResult{}, unreadableStageReply(err)
	}
	text, _ := reply.Parameters["message"].(string)
	switch reply.Error {
	case "":
		outcomes, _ := reply.Parameters["outcomes"].([]any)
		if tags := stageOutcomes(outcomes); len(tags) > 0 && strings.TrimSpace(text) != "" {
			return StageResult{Outcomes: tags, Message: text}, nil
		}
		return StageResult{}, unreadableStageReply(errors.New("the final reply lacks a known outcome or a message"))
	case imageInterface + ".Busy":
		return StageResult{}, &StageServiceError{Message: "Another run has the system image updater in use. Try again after it finishes."}
	case imageInterface + ".Failed":
		if strings.TrimSpace(text) == "" {
			text = "The system image update did not report completion. See the system journal."
		}
		return StageResult{}, &StageServiceError{Message: text}
	case "org.varlink.service.PermissionDenied":
		return StageResult{}, ErrStageNotPermitted
	case "io.systemd.InteractiveAuthenticationRequired":
		return StageResult{}, &StageServiceError{Message: "No administrator password window could open. No system image update was started."}
	default:
		return StageResult{}, &StageServiceError{Message: "The system image update service did not confirm completion.", Err: fmt.Errorf("service replied %s", reply.Error), Unconfirmed: !strings.HasPrefix(reply.Error, "org.varlink.service.")}
	}
}

// stageOutcomes accepts the ordered tokens of the stager's final reply: an
// optional new, an optional unlocked, then the terminal outcome.
func stageOutcomes(raw []any) []string {
	var outcomes []string
	for _, prefix := range []string{"new", "unlocked"} {
		if len(raw) > 1 && raw[0] == prefix {
			outcomes = append(outcomes, prefix)
			raw = raw[1:]
		}
	}
	if len(raw) != 1 {
		return nil
	}
	switch raw[0] {
	case "unlocked":
		if len(outcomes) > 0 && outcomes[len(outcomes)-1] == "unlocked" {
			return nil
		}
		return append(outcomes, "unlocked")
	case "nothing-new", "held", "going-back":
		return append(outcomes, raw[0].(string))
	}
	return nil
}

func adaptStageError(err error) error {
	if err == nil {
		return nil
	}
	var notFound *stageexec.NotFoundError
	if errors.As(err, &notFound) {
		return &NotFoundError{Message: notFound.Message}
	}
	var stageErr *stageexec.Error
	if errors.As(err, &stageErr) {
		return &Error{Message: stageErr.Message, Err: stageErr.Err}
	}
	return &Error{Message: err.Error(), Err: err}
}
