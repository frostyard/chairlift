package phonelink

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

type fakeSession struct {
	present bool
	info    extension
	prefs   settings
	ports   sockets
	writes  []string
	refuse  bool
}

func (f *fakeSession) backend() backend {
	return backend{
		available: func(context.Context) (bool, error) { return f.present, nil },
		extension: func(context.Context) (extension, error) { return f.info, nil },
		settings:  func(context.Context) (settings, error) { return f.prefs, nil },
		sockets:   func() (sockets, error) { return f.ports, nil },
		shellSet: func(on bool) error {
			if on {
				f.writes = append(f.writes, "enable this UUID")
			} else {
				f.writes = append(f.writes, "disable this UUID")
			}
			if f.refuse {
				return errors.New("shell refused")
			}
			f.prefs.enabled, f.prefs.disabled, f.info.active = on, !on, on
			return nil
		},
		tileSet: func(on bool) error {
			if on {
				f.writes = append(f.writes, "tile on")
			} else {
				f.writes = append(f.writes, "tile off")
			}
			f.prefs.tileOn = on
			if !on {
				f.ports = sockets{}
			}
			return nil
		},
	}
}

func TestReadPhoneLinkRequiresAllSettingsAndBothListeners(t *testing.T) {
	for _, tc := range []struct {
		name  string
		prefs settings
		info  extension
		ports sockets
		want  State
	}{
		{"off despite tile default on", settings{tileOn: true}, extension{imageExtension, false}, sockets{}, Off},
		{"globally off", settings{globalOff: true, enabled: true, tileOn: true}, extension{imageExtension, false}, sockets{}, ExtensionsOff},
		{"explicitly disabled wins", settings{enabled: true, disabled: true, tileOn: true}, extension{imageExtension, false}, sockets{}, Off},
		{"tile off", settings{enabled: true}, extension{imageExtension, true}, sockets{}, TileOff},
		{"start pending", settings{enabled: true, tileOn: true}, extension{imageExtension, true}, sockets{}, Starting},
		{"only one listener", settings{enabled: true, tileOn: true}, extension{imageExtension, true}, sockets{tcp: true}, Starting},
		{"shell inactive", settings{enabled: true, tileOn: true}, extension{imageExtension, false}, sockets{true, true}, Starting},
		{"on", settings{enabled: true, tileOn: true}, extension{imageExtension, true}, sockets{true, true}, On},
		{"still listening after opt-out", settings{enabled: true}, extension{imageExtension, true}, sockets{udp: true}, Stopping},
		{"home copy", settings{enabled: true, tileOn: true}, extension{"/home/test/.local/share/gnome-shell/extensions/" + uuid, true}, sockets{true, true}, OwnCopy},
		{"not loaded in Shell", settings{}, extension{}, sockets{}, Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fakeSession{present: true, info: tc.info, prefs: tc.prefs, ports: tc.ports}
			got, err := f.backend().read()
			if got != tc.want || err != nil || len(f.writes) != 0 {
				t.Fatalf("read = %v, %v, writes %v; want %v, nil, none", got, err, f.writes, tc.want)
			}
		})
	}
}

func TestSetPhoneLinkUsesShellAndOnlyTheTileKey(t *testing.T) {
	for _, tc := range []struct {
		name       string
		prefs      settings
		on, refuse bool
		want       State
		writes     []string
		fail       bool
	}{
		{"enable", settings{}, true, false, Starting, []string{"enable this UUID", "tile on"}, false},
		{"unmask using Shell", settings{enabled: true, disabled: true}, true, false, Starting, []string{"enable this UUID", "tile on"}, false},
		{"tile repair", settings{enabled: true}, true, false, Starting, []string{"tile on"}, false},
		{"disable", settings{enabled: true, tileOn: true}, false, false, Off, []string{"tile off", "disable this UUID"}, false},
		{"global off rejected", settings{globalOff: true}, true, false, ExtensionsOff, nil, true},
		{"Shell refusal leaves tile alone", settings{}, true, true, Off, []string{"enable this UUID"}, true},
		{"failed disable reads back the tile", settings{enabled: true, tileOn: true}, false, true, TileOff, []string{"tile off", "disable this UUID"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fakeSession{present: true, info: extension{imageExtension, tc.prefs.selected()}, prefs: tc.prefs, refuse: tc.refuse}
			got, err := f.backend().set(tc.on)
			if got != tc.want || (err != nil) != tc.fail || !reflect.DeepEqual(f.writes, tc.writes) {
				t.Fatalf("set = %v, %v, writes %v; want %v, err=%v, %v", got, err, f.writes, tc.want, tc.fail, tc.writes)
			}
		})
	}
}

func TestSetPhoneLinkWaitsForDelayedShellSetting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		on     bool
		want   State
		writes []string
	}{
		{"enable", true, Starting, []string{"enable this UUID", "tile on"}},
		{"disable", false, Off, []string{"tile off", "disable this UUID"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := fakeSession{present: true, info: extension{imageExtension, !tc.on},
					prefs: settings{enabled: !tc.on, tileOn: !tc.on}}
				b := f.backend()
				shellSet := b.shellSet
				var visibleAt time.Time
				b.shellSet = func(on bool) error {
					visibleAt = time.Now().Add(3 * time.Second)
					return shellSet(on)
				}
				var failedRead bool
				b.settings = func(ctx context.Context) (settings, error) {
					if !failedRead && !visibleAt.IsZero() && time.Until(visibleAt) <= 2*time.Second {
						failedRead = true
						if tc.on {
							return settings{}, errors.New("settings read failed")
						}
						readCtx, cancel := context.WithTimeout(ctx, time.Second)
						defer cancel()
						<-readCtx.Done()
						return settings{}, readCtx.Err()
					}
					s := f.prefs
					if !visibleAt.IsZero() && time.Now().Before(visibleAt) {
						s.enabled, s.disabled = !tc.on, false
					}
					return s, nil
				}
				got, err := b.set(tc.on)
				if got != tc.want || err != nil || !failedRead || !reflect.DeepEqual(f.writes, tc.writes) {
					t.Fatalf("set = %v, %v, writes %v; want %v, nil, %v after a failed read (failedRead = %v)", got, err, f.writes, tc.want, tc.writes, failedRead)
				}
			})
		})
	}
}

func TestSetPhoneLinkLimitsSelectionWaitAndReadsBackAfterTimeout(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stall bool
	}{
		{name: "selection stays unchanged"},
		{name: "selection read stalls", stall: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := fakeSession{present: true, info: extension{path: imageExtension}, prefs: settings{tileOn: true}}
				b := f.backend()
				b.settings = func(ctx context.Context) (settings, error) {
					if len(f.writes) == 0 {
						return f.prefs, nil
					}
					if _, bounded := ctx.Deadline(); bounded {
						if tc.stall {
							<-ctx.Done()
							return settings{}, ctx.Err()
						}
						return settings{tileOn: true}, nil
					}
					// The final read sees the selection and listeners even though verification timed out.
					f.ports = sockets{tcp: true, udp: true}
					return f.prefs, nil
				}
				start := time.Now()
				got, err := b.set(true)
				if got != On || !errors.Is(err, context.DeadlineExceeded) || !reflect.DeepEqual(f.writes, []string{"enable this UUID"}) {
					t.Fatalf("set = %v, %v, writes %v; want observed On, deadline error and one Shell call", got, err, f.writes)
				}
				if elapsed := time.Since(start); elapsed != 15*time.Second {
					t.Fatalf("selection wait took %v, want 15s", elapsed)
				}
			})
		})
	}
}

func TestSetPhoneLinkDoesNotTouchAnUnavailableOrDifferentCopy(t *testing.T) {
	for _, on := range []bool{false, true} {
		f := fakeSession{present: false}
		if got, err := f.backend().set(on); got != Unavailable || err == nil || len(f.writes) != 0 {
			t.Fatalf("set(%v) without the image or session: state %v, error %v, writes %v", on, got, err, f.writes)
		}
		f.present = true
		f.info.path = "/home/test/" + uuid
		if got, err := f.backend().set(on); got != OwnCopy || err == nil || len(f.writes) != 0 {
			t.Fatalf("set(%v) with a home copy: state %v, error %v, writes %v", on, got, err, f.writes)
		}
	}
}

func TestSetPhoneLinkDoesNotOpenTileAfterCopyChanges(t *testing.T) {
	f := fakeSession{present: true, info: extension{imageExtension, false}}
	b := f.backend()
	set := b.shellSet
	b.shellSet = func(on bool) error {
		err := set(on)
		f.info.path = "/home/test/" + uuid
		return err
	}
	if got, err := b.set(true); got != OwnCopy || err == nil || !reflect.DeepEqual(f.writes, []string{"enable this UUID"}) {
		t.Fatalf("set after copy changed: state %v, error %v, writes %v", got, err, f.writes)
	}
}
