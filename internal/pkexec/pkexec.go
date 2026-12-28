// Package pkexec interprets the result of a PolicyKit command.
package pkexec

import (
	"context"
	"errors"
	"os/exec"
)

type promptCanceled struct{}

func (promptCanceled) Error() string { return "Administrator authentication was canceled" }
func (promptCanceled) Unwrap() error { return context.Canceled }

// Result turns pkexec's documented dismissal status into a cancellation.
// pkexec also passes through the program's status, so a program that returns
// 126 itself is indistinguishable by status. Never apply this convention to
// a command run directly, or to pkexec's status 127 (denial or another error).
func Result(name string, err error) error {
	if name == "pkexec" {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 126 {
			return promptCanceled{}
		}
	}
	return err
}
