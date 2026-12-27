package views

import "time"

// updateStartDelay is how long the window must have the keyboard before the
// start of an update is spoken: time for the password dialog to open, and for
// the answer to a dismissed one to arrive.
const updateStartDelay = time.Second

// updateStart speaks "Updating features" after the password dialog closed.
// updex's service asks for the password itself and sends nothing before its
// one final reply, so ChairLift is not told when the password was accepted.
// It follows the window instead, which loses the keyboard to the dialog and
// gets it back.
//
// The start is spoken when the window has had the keyboard for
// updateStartDelay while the update runs, counted from the start of the
// update and again from each return of the keyboard. The window cannot tell
// the password dialog from another window, so each return says it again.
//
// It belongs to the UI thread.
type updateStart struct {
	say func(string)
	// after runs fn on the UI thread after d; replaced in tests.
	after func(d time.Duration, fn func())

	inactive bool // the window does not have the keyboard
	running  bool
	// wait is the current wait's number: an older one speaks nothing.
	wait int
}

func newUpdateStart(env *Env) *updateStart {
	return &updateStart{
		say:   env.say,
		after: func(d time.Duration, fn func()) { time.AfterFunc(d, func() { env.Post(fn) }) },
	}
}

// setRunning follows the update: on when it runs, not while it waits in the
// queue, and off when it ended.
func (u *updateStart) setRunning(on bool) {
	u.running = on
	u.arm()
}

// windowActive follows the window getting (on) and losing the keyboard.
func (u *updateStart) windowActive(on bool) {
	u.inactive = !on
	u.arm()
}

// arm drops the current wait and, while the update runs in a window that has
// the keyboard, begins a new one.
func (u *updateStart) arm() {
	u.wait++
	if !u.running || u.inactive {
		return
	}
	wait := u.wait
	u.after(updateStartDelay, func() {
		if wait == u.wait {
			u.say("Updating features")
		}
	})
}
