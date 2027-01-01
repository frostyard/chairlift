// Package phonelink measures and changes the guarded Snow phone link for the
// current GNOME session. It does not activate the service directly.
package phonelink

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	shellSelectionWait  = time.Second
	shellSelectionCheck = 100 * time.Millisecond
)

// State is an observation, not the last requested setting.
type State uint8

const (
	Unavailable State = iota
	Unknown
	OwnCopy
	ExtensionsOff
	Off
	TileOff
	Starting
	On
	Stopping
)

type settings struct {
	globalOff, enabled, disabled, tileOn bool
}

func (s settings) selected() bool { return s.enabled && !s.disabled }
func (s settings) optedIn() bool  { return !s.globalOff && s.selected() && s.tileOn }

type extension struct {
	path   string
	active bool
}

type sockets struct{ tcp, udp bool }

type backend struct {
	available func(context.Context) (bool, error)
	extension func(context.Context) (extension, error)
	settings  func(context.Context) (settings, error)
	sockets   func() (sockets, error)
	shellSet  func(bool) error
	tileSet   func(bool) error
}

// Read checks the settings and the service's own listening sockets without
// starting it. No session or no guarded image copy is not Off.
func Read() (State, error) { return live().read() }

// Set changes this account's settings and reads them back, even on error.
// A successful enable may still be Starting.
func Set(on bool) (State, error) { return live().set(on) }

func (b backend) inspect(ctx context.Context) (State, extension, settings, error) {
	ok, err := b.available(ctx)
	if err != nil || !ok {
		return Unavailable, extension{}, settings{}, err
	}
	info, err := b.extension(ctx)
	if err != nil {
		return Unknown, info, settings{}, err
	}
	switch {
	case info.path == "":
		return Unavailable, info, settings{}, nil
	case info.path != imageExtension:
		return OwnCopy, info, settings{}, nil
	}
	s, err := b.settings(ctx)
	if err != nil {
		return Unknown, info, s, err
	}
	if s.globalOff {
		return ExtensionsOff, info, s, nil
	}
	return Off, info, s, nil
}

func (b backend) read() (State, error) {
	state, info, s, err := b.inspect(context.Background())
	if err != nil || state != Off {
		return state, err
	}
	ports, err := b.sockets()
	if err != nil {
		return Unknown, err
	}
	switch {
	case s.optedIn():
		if info.active && ports.tcp && ports.udp {
			return On, nil
		}
		return Starting, nil
	case ports.tcp || ports.udp:
		return Stopping, nil
	case s.selected() && !s.tileOn:
		return TileOff, nil
	default:
		return Off, nil
	}
}

func (b backend) set(on bool) (State, error) {
	changeErr := b.change(on)
	state, readErr := b.read()
	if changeErr == nil && readErr == nil &&
		((on && state != On && state != Starting) || (!on && state != Off && state != Stopping)) {
		changeErr = errors.New("could not verify the requested phone link setting")
	}
	return state, errors.Join(changeErr, readErr)
}

func (b backend) change(on bool) error {
	state, _, s, err := b.inspect(context.Background())
	if err != nil {
		return err
	}
	if state != Off {
		return errors.New("the guarded phone link cannot be changed in this session")
	}
	// Close the guard's opt-in before asking Shell to disable the extension.
	if !on && s.tileOn {
		if err := b.tileSet(false); err != nil {
			return err
		}
	}
	if s.selected() != on {
		if err := b.shellSet(on); err != nil {
			return err
		}
		s, err = b.waitForSelection(on)
		if err != nil {
			return err
		}
	}
	if on && !s.tileOn {
		return b.tileSet(true)
	}
	return nil
}

// Shell can reply before a separate GSettings reader sees the new selection.
func (b backend) waitForSelection(on bool) (settings, error) {
	ctx, cancel := context.WithTimeout(context.Background(), shellSelectionWait)
	defer cancel()
	ticker := time.NewTicker(shellSelectionCheck)
	defer ticker.Stop()
	for ctx.Err() == nil {
		state, _, s, err := b.inspect(ctx)
		if err != nil {
			return settings{}, err
		}
		if state != Off {
			return settings{}, errors.New("the guarded phone link cannot be changed in this session")
		}
		if s.selected() == on {
			return s, nil
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return settings{}, fmt.Errorf("verify shell phone link selection: %w", ctx.Err())
}
