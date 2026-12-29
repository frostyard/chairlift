package sessioninhibit

import (
	"reflect"
	"slices"
	"testing"
	"unsafe"

	"github.com/frostyard/chairlift/internal/launchmode"
)

func TestGNOMELogoutCookieLifetime(t *testing.T) {
	for _, scenario := range []string{"success", "no-manager", "lost-release-reply"} {
		t.Run(scenario, func(t *testing.T) {
			const conn, result, child, cookie = 10, 11, 12, uint32(3456)
			var events []string
			var args []any
			g := gioBus{
				connect: func(address string, flags int32, _ uintptr, cancellable uintptr, _ uintptr) uintptr {
					if address != "session-bus" || flags != 9 || cancellable == 0 {
						t.Fatalf("unexpected connection: address=%q flags=%d cancellable=%d", address, flags, cancellable)
					}
					return conn
				},
				newCancel: func() uintptr { return 1 },
				cancel:    func(uintptr) {},
				unref: func(id uintptr) {
					if id == conn {
						events = append(events, "unref connection")
					}
				},
				close: func(id, _, _ uintptr) int32 {
					if id != conn {
						t.Errorf("closed %d, not the owning connection", id)
					}
					events = append(events, "close")
					return 1
				},
				str: func(s string) uintptr { args = append(args, s); return uintptr(len(args)) },
				u32: func(v uint32) uintptr { args = append(args, v); return uintptr(len(args)) },
				tuple: func(params *uintptr, n uintptr) uintptr {
					for i, v := range unsafe.Slice(params, n) {
						if v != uintptr(i+1) {
							t.Fatalf("tuple arguments out of order: %d at %d", v, i)
						}
					}
					return n
				},
				child:    func(uintptr, uintptr) uintptr { return child },
				getU32:   func(uintptr) uint32 { return cookie },
				unrefVar: func(uintptr) {},
				call: func(id uintptr, dest, path, iface, method string, params uintptr, reply string, flags, timeout int32, _, _ uintptr) uintptr {
					if id != conn || dest != "org.gnome.SessionManager" || path != "/org/gnome/SessionManager" || iface != dest || flags != 1 || timeout <= 0 {
						t.Fatalf("bad call to %s %s %s: conn=%d flags=%d timeout=%d", dest, path, iface, id, flags, timeout)
					}
					events = append(events, method)
					switch method {
					case "Inhibit":
						if params != 4 || reply != "(u)" || !reflect.DeepEqual(args, []any{launchmode.AppID, uint32(0), "Installing apps", uint32(1)}) {
							t.Fatalf("bad Inhibit args %v or reply %q", args, reply)
						}
						args = nil
						if scenario == "no-manager" {
							return 0
						}
					case "Uninhibit":
						if params != 1 || reply != "()" || !reflect.DeepEqual(args, []any{cookie}) {
							t.Fatalf("bad Uninhibit args %v or reply %q", args, reply)
						}
						if scenario == "lost-release-reply" {
							return 0
						}
					default:
						t.Fatalf("unexpected method %s", method)
					}
					return result
				},
			}
			release := g.hold("session-bus", "Installing apps")
			want := []string{"Inhibit", "close", "unref connection"}
			if scenario == "no-manager" {
				if release != nil {
					t.Fatal("returned a release function without an inhibitor")
				}
			} else {
				if release == nil || !slices.Equal(events, []string{"Inhibit"}) {
					t.Fatalf("did not retain the inhibitor: %v", events)
				}
				release()
				release()
				want = []string{"Inhibit", "Uninhibit", "close", "unref connection"}
			}
			if !slices.Equal(events, want) {
				t.Fatalf("events = %v; want %v", events, want)
			}
		})
	}
}

func TestNoSessionBusIsNoOp(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	if Hold("Installing apps") != nil {
		t.Fatal("held an inhibitor without a session bus")
	}
}
