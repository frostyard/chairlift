package bootc

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/varlink"
)

const rollbackMethod = imageInterface + ".RollBack"

// RollbackAvailable checks for Snow's socket without activating it. Do not
// offer a live call as root: the service would bypass the password question.
func RollbackAvailable() bool {
	info, err := os.Lstat(imageSocket)
	return err == nil && info.Mode().Type() == os.ModeSocket && (dryRun || ordinaryRollbackCaller())
}

func ordinaryRollbackCaller() bool { return os.Getuid() != 0 && os.Geteuid() != 0 }

// Rollback errors distinguish refusals before mutation from missing evidence
// after a request may have reached the service.
var (
	ErrRollbackUnknown     = errors.New("going back could not be confirmed")
	ErrRollbackStateChange = errors.New("the selected Snow or waiting update could not be checked; this request changed nothing")
	ErrRollbackBusy        = errors.New("another system image change is running; try again when it finishes")
	ErrRollbackNoPassword  = errors.New("an administrator password window could not open; nothing was changed")
	ErrRollbackUnavailable = errors.New("the service for going back is unavailable; nothing was changed")
	ErrRollbackDenied      = errors.New("administrator permission was not given; nothing was changed")
)

// RollbackResult describes a confirmed selection of the previous deployment.
// A changed selection leaves no staged image, whether or not there was a
// staged image to discard in the first place.
type RollbackResult struct {
	Changed bool
}

// PreviewRollback records the call that a dry run skipped.
func PreviewRollback() { cmdlog.DryRunCall(rollbackMethod) }

// RollBack requests one desired next boot, not a toggle or a command. Pass a
// staged digest only if the person has agreed to discard that download.
func RollBack(ctx context.Context, target, staged string) (RollbackResult, error) {
	if dryRun {
		PreviewRollback()
		return RollbackResult{}, ErrRollbackUnavailable // A rehearsal is not a service receipt.
	}
	if !ordinaryRollbackCaller() {
		return RollbackResult{}, ErrRollbackNoPassword
	}
	return rollBack(ctx, varlink.DialSocket(imageSocket), target, staged)
}

func rollBack(ctx context.Context, dial varlink.DialFunc, target, staged string) (RollbackResult, error) {
	if !sysupdate.ValidImageDigest(target) || (staged != "" && !sysupdate.ValidImageDigest(staged)) {
		return RollbackResult{}, ErrRollbackStateChange
	}
	parameters := map[string]any{"targetDigest": target}
	if staged != "" {
		parameters["expectedStagedDigest"] = staged
	}
	trace := cmdlog.Call(rollbackMethod)
	frame, err := varlink.ExchangeSingle(ctx, dial, rollbackMethod, parameters)
	if err != nil {
		trace.Line(err.Error())
		if call, ok := errors.AsType[*varlink.CallError](err); ok &&
			(call.Phase == varlink.Dial || call.Phase == varlink.Encode || call.Phase == varlink.Send) {
			err = ErrRollbackUnavailable
		} else {
			err = ErrRollbackUnknown
		}
		trace.End(err)
		return RollbackResult{}, err
	}
	result, err := rollbackReply(frame, staged != "")
	trace.End(err)
	return result, err
}

func rollbackReply(frame []byte, allowedDiscard bool) (RollbackResult, error) {
	reply, err := varlink.ParseReply(frame)
	if err != nil || reply.Continues {
		return RollbackResult{}, ErrRollbackUnknown
	}
	switch reply.Error {
	case "":
		queued, queuedOK := reply.Parameters["rollbackQueued"].(bool)
		changed, changedOK := reply.Parameters["changed"].(bool)
		discarded, discardedOK := reply.Parameters["discardedStagedUpdate"].(bool)
		if !queuedOK || !queued || !changedOK || !discardedOK || (discarded && (!changed || !allowedDiscard)) {
			return RollbackResult{}, ErrRollbackUnknown
		}
		return RollbackResult{Changed: changed}, nil
	case imageInterface + ".Busy":
		return RollbackResult{}, ErrRollbackBusy
	case imageInterface + ".StateChanged":
		return RollbackResult{}, ErrRollbackStateChange
	case "org.varlink.service.MethodNotFound", "org.varlink.service.InterfaceNotFound":
		return RollbackResult{}, ErrRollbackUnavailable
	case "org.varlink.service.PermissionDenied":
		return RollbackResult{}, ErrRollbackDenied
	case "io.systemd.InteractiveAuthenticationRequired":
		return RollbackResult{}, ErrRollbackNoPassword
	default:
		// Failed includes cases where the toggle ran but could not be
		// verified. Unknown error names are not evidence of refusal either.
		return RollbackResult{}, fmt.Errorf("%w (%s)", ErrRollbackUnknown, reply.Error)
	}
}
