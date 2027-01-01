// Package phonelink measures and changes the guarded Snow phone link for the
// current GNOME session. It does not activate the service directly.
package phonelink

import "errors"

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
	available func() (bool, error)
	extension func() (extension, error)
	settings  func() (settings, error)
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

func (b backend) inspect() (State, extension, settings, error) {
	ok, err := b.available()
	if err != nil || !ok {
		return Unavailable, extension{}, settings{}, err
	}
	info, err := b.extension()
	if err != nil {
		return Unknown, info, settings{}, err
	}
	switch {
	case info.path == "":
		return Unavailable, info, settings{}, nil
	case info.path != imageExtension:
		return OwnCopy, info, settings{}, nil
	}
	s, err := b.settings()
	if err != nil {
		return Unknown, info, s, err
	}
	if s.globalOff {
		return ExtensionsOff, info, s, nil
	}
	return Off, info, s, nil
}

func (b backend) read() (State, error) {
	state, info, s, err := b.inspect()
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
	state, _, s, err := b.inspect()
	if err != nil {
		return err
	}
	if state != Off {
		return errors.New("the guarded phone link cannot be changed in this session")
	}
	if !on {
		// Close the guard's opt-in first, including while Shell is still
		// applying the extension change.
		if s.tileOn {
			if err := b.tileSet(false); err != nil {
				return err
			}
		}
		if s.selected() {
			return b.shellSet(false)
		}
		return nil
	}
	if !s.selected() {
		if err := b.shellSet(true); err != nil {
			return err
		}
		// If the session or selected copy changed while waiting on Shell,
		// do not open the tile's opt-in too.
		state, _, s, err = b.inspect()
		if err != nil {
			return err
		}
		if state != Off || !s.selected() {
			return errors.New("shell did not select the guarded phone link")
		}
	}
	if !s.tileOn {
		return b.tileSet(true)
	}
	return nil
}
