package phonelink

import "testing"

func TestExtensionListMatchesWholeGVariantStrings(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want, fail  bool
	}{
		{"empty", "@as []", false, false},
		{"present among others", `['other@domain', 'gsconnect@andyholmes.github.io']`, true, false},
		{"not a substring", `['not-gsconnect@andyholmes.github.io']`, false, false},
		{"not inside a double-quoted element", `["'gsconnect@andyholmes.github.io'", 'other,one']`, false, false},
		{"quoted with escapes", `['other\'id', 'gsconnect@andyholmes.github.io']`, true, false},
		{"unreadable", "", false, true},
		{"invalid", `['gsconnect@andyholmes.github.io', false]`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := includesUUID(tc.input)
			if got != tc.want || (err != nil) != tc.fail {
				t.Fatalf("includesUUID(%q) = %v, %v", tc.input, got, err)
			}
		})
	}
}

func TestSocketEvidenceBelongsToTheService(t *testing.T) {
	const in = `udp UNCONN 0 0 *:1716 *:* users:(("gjs",pid=123,fd=70))
 tcp LISTEN 0 10 *:1720 *:* users:(("gjs",pid=123,fd=69))
 tcp LISTEN 0 10 *:1716 *:* users:(("other",pid=1234,fd=4))
 udp UNCONN 0 0 *:1717 *:* users:(("other",pid=1234,fd=5))`
	for _, tc := range []struct {
		name string
		pid  uint32
		want sockets
	}{
		{"service", 123, sockets{true, true}},
		{"different UDP port", 1234, sockets{tcp: true}},
		{"PID prefix", 12, sockets{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseSockets(in, tc.pid); got != tc.want {
				t.Fatalf("parseSockets(%d) = %+v, want %+v", tc.pid, got, tc.want)
			}
		})
	}
}
