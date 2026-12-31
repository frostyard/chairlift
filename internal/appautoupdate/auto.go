// Package appautoupdate controls Snow's existing Flatpak timer for this user.
// It does not run the updater or change Flatpak authorization.
package appautoupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

const (
	timerUnit  = "snow-flatpak-update.timer"
	vendorUnit = "/usr/lib/systemd/user/" + timerUnit
	bazaarID   = "io.github.kolunmi.Bazaar"
)

// State is the current effective setting, not a requested change.
type State uint8

const (
	Unknown State = iota
	Unavailable
	Off
	On
)

type timerStatus struct {
	present, masked, active bool
	persistentMask          bool
}

type backend struct {
	installed   func() (bool, error)
	systemctl   func(args ...string) (string, error)
	manual      func() (bool, error)
	resetManual func() error
}

func live() backend {
	return backend{
		installed: func() (bool, error) {
			if os.Geteuid() == 0 {
				return false, nil
			}
			_, err := os.Stat(vendorUnit)
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			return err == nil, err
		},
		systemctl: func(args ...string) (string, error) {
			return command(args[0] == "show", "/usr/bin/systemctl", append([]string{"--user", "--no-pager"}, args...)...)
		},
		manual: func() (bool, error) {
			home, err := os.UserHomeDir()
			if err != nil {
				return false, err
			}
			return readManual(filepath.Join(home, ".var/app", bazaarID, "config/glib-2.0/settings/keyfile"))
		},
		resetManual: func() error {
			_, err := command(false, "/usr/bin/flatpak", "run", "--env=GSETTINGS_BACKEND=keyfile", "--command=gsettings",
				bazaarID, "reset", bazaarID, "auto-update")
			return err
		},
	}
}

// Read measures the user timer and Bazaar's explicit Manual opt-out.
func Read() (State, error) { return live().read() }

// Set changes only this user's scheduling and measures it again, including
// after a failure that may have left some steps applied.
func Set(on bool) (State, error) { return live().set(on) }

func (b backend) timer() (timerStatus, error) {
	installed, err := b.installed()
	if err != nil || !installed {
		return timerStatus{}, err
	}
	out, err := b.systemctl("show", "--property=LoadState,ActiveState,UnitFileState", "--", timerUnit)
	if err != nil {
		return timerStatus{}, fmt.Errorf("read Snow's user timer: %w", err)
	}
	props := make(map[string]string, 3)
	for line := range strings.SplitSeq(out, "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			props[key] = value
		}
	}
	fileState := props["UnitFileState"]
	st := timerStatus{present: true, persistentMask: fileState == "masked"}
	switch props["LoadState"] {
	case "not-found":
		return timerStatus{}, nil
	case "masked":
		st.masked = true
	case "loaded":
		st.masked = st.persistentMask || fileState == "masked-runtime"
	default:
		return timerStatus{}, fmt.Errorf("unexpected Snow timer load state %q", props["LoadState"])
	}
	switch props["ActiveState"] {
	case "active", "activating", "reloading":
		st.active = true
	case "inactive", "failed":
	default:
		return timerStatus{}, fmt.Errorf("unexpected Snow timer active state %q", props["ActiveState"])
	}
	return st, nil
}

func (b backend) read() (State, error) {
	st, err := b.timer()
	if err != nil {
		return Unknown, err
	}
	return b.effective(st)
}

func (b backend) effective(st timerStatus) (State, error) {
	if !st.present {
		return Unavailable, nil
	}
	if st.masked || !st.active {
		return Off, nil
	}
	manual, err := b.manual()
	if err != nil {
		return Unknown, fmt.Errorf("read Bazaar's update preference: %w", err)
	}
	if manual {
		return Off, nil
	}
	return On, nil
}

func (b backend) set(on bool) (State, error) {
	changeErr := b.change(on)
	st, readErr := b.timer()
	if readErr != nil {
		return Unknown, errors.Join(changeErr, readErr)
	}
	state, readErr := b.effective(st)
	if changeErr == nil && readErr == nil && ((on && state != On) ||
		(!on && (state != Off || !st.persistentMask || st.active))) {
		changeErr = errors.New("the requested setting could not be verified")
	}
	return state, errors.Join(changeErr, readErr)
}

func (b backend) change(on bool) error {
	st, err := b.timer()
	if err != nil {
		return err
	}
	if !st.present {
		return errors.New("no Snow user timer is available")
	}
	if !on {
		_, err := b.systemctl("mask", "--now", "--", timerUnit)
		return err
	}
	manual, err := b.manual()
	if err != nil {
		return err
	}
	if st.masked {
		if _, err := b.systemctl("unmask", "--", timerUnit); err != nil {
			return err
		}
		if _, err := b.systemctl("unmask", "--runtime", "--", timerUnit); err != nil {
			return err
		}
	}
	if _, err := b.systemctl("start", "--", timerUnit); err != nil {
		return err
	}
	if manual {
		// Reset the saved key; setting it to true would enable Bazaar's updater.
		return b.resetManual()
	}
	return nil
}

func command(capture bool, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	trace := cmdlog.Start(name, args...)
	cmd.Stderr = trace.Stderr(io.Discard)
	var out []byte
	var err error
	if capture {
		out, err = cmd.Output()
	} else {
		cmd.Stdout = trace.Stdout(io.Discard)
		err = cmd.Run()
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	trace.End(err)
	return string(out), err
}
