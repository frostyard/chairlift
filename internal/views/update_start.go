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
// updateStartDelay while the update runs. Without a password dialog (polkit
// remembers an earlier password) that is once, shortly after the click. When
// the window loses the keyboard after that, the dialog may have come late, so
// the start is spoken once more on the first return and never again. An
// update that ends first says only its result.
//
// It belongs to the UI thread.
type updateStart struct {
	say func(string)
	// after runs fn on the UI thread after d; replaced in tests.
	after func(d time.Duration, fn func())

	inactive bool // the window does not have the keyboard
	running  bool
	left     bool // the window lost the keyboard during this update
	spoken   bool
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
	u.running, u.left, u.spoken = true, u.inactive, false
	u.arm()
}

// end is called when the update ended.
func (u *updateStart) end() {
	u.running = false
	u.wait++
}

// windowActive follows the window getting (on) and losing the keyboard.
func (u *updateStart) windowActive(on bool) {
	u.inactive = !on
	if !on {
		u.wait++
		if u.running && !u.left {
			u.left, u.spoken = true, false
		}
		return
	}
	u.arm()
}

func (u *updateStart) arm() {
	u.wait++
	if !u.running || u.spoken || u.inactive {
		return
	}
	wait := u.wait
	u.after(updateStartDelay, func() {
		if wait == u.wait {
			u.spoken = true
			u.say("Updating features")
		}
	})
}
