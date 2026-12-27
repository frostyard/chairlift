package views

import "time"

// updateStartDelay is how long the window must have the keyboard before the
// start of an update is spoken. The password dialog opens well within it, and
// the answer to a dismissed one arrives well within it.
const updateStartDelay = time.Second

// updateStart speaks "Updating features" once the user can hear it. updex's
// service asks for the password itself and sends nothing before its one final
// reply, so ChairLift is not told when the password was accepted. What it can
// see is the window: the password dialog takes the keyboard from it and gives
// it back.
//
// The start is spoken when the window has had the keyboard for
// updateStartDelay while the update runs, counted from the start of the
// update and again from each time the window gets the keyboard back. The
// window cannot tell the password dialog from another window, so any return
// during the update says it again; that also covers a dialog that comes late
// and a window that lost the keyboard for a moment before the dialog opened.
// An update that ends first says only its result.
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

// begin is called when the update runs, not while it waits in the queue.
func (u *updateStart) begin() {
	u.running = true
	u.arm()
}

// end is called when the update ended.
func (u *updateStart) end() {
	u.running = false
	u.arm()
}

// windowActive follows the window getting (on) and losing the keyboard.
func (u *updateStart) windowActive(on bool) {
	u.inactive = !on
	u.arm()
}

// arm drops the current wait and, while the start can be heard, begins one.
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
