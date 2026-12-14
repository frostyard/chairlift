package views

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/frostui"
)

// A view's body runs once, so a theme value it reads stays as it was when
// the body ran. These give styles functions instead, which MyGo calls again
// when the theme or the desktop's text size changes. Colors MyGo's palette
// has (s.Palette) follow the theme by themselves.

// textSize is a font size, or a height, given at the usual text size, that
// follows the desktop's text size (frostui.TextSize read in a binding).
func textSize(size float32) func() float32 {
	return func() float32 { return frostui.TextSize(size) }
}

// themeColor is a color pick makes of the window's theme as it is now.
func themeColor(pick func(t *ui.Theme) s.Color) func() s.Color {
	c := ui.Current()
	return func() s.Color { return pick(c.Theme()) }
}

// themeRadius is the theme's corner radius.
func themeRadius() func() float32 {
	c := ui.Current()
	return func() float32 { return c.Theme().Radius }
}
