package sysupdate

import (
	"strings"
	"testing"
)

const emptySnapshot = `read_at=2026-12-30T11:42:10+00:00
booted_version=20261229092300
booted_digest=
previous=none
previous_version=
previous_digest=
staged=none
staged_version=
staged_digest=
staged_locked=false
rollback_queued=false
`

func TestParseDeploymentsDistinguishesAbsenceFromUnknown(t *testing.T) {
	for _, tc := range []struct {
		name, record string
		ok, present  bool
	}{
		{name: "no previous", record: emptySnapshot, ok: true},
		{name: "extension", record: emptySnapshot + "extra=a=b\n", ok: true},
		{name: "a previous entry lacks a version", record: strings.Replace(emptySnapshot, "previous=none", "previous=present", 1), ok: true, present: true},
		{name: "no record"},
		{name: "missing previous", record: strings.Replace(emptySnapshot, "previous=none\n", "", 1)},
		{name: "duplicate", record: emptySnapshot + "previous=present\n"},
		{name: "none with a version", record: strings.Replace(emptySnapshot, "previous_version=", "previous_version=20261228092300", 1)},
		{name: "queued without previous", record: strings.Replace(emptySnapshot, "rollback_queued=false", "rollback_queued=true", 1)},
		{name: "invalid observation time", record: strings.Replace(emptySnapshot, "2026-12-30T11:42:10+00:00", "recent", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseDeployments([]byte(tc.record))
			if ok != tc.ok || got.Previous.Present != tc.present {
				t.Errorf("ParseDeployments = %+v, %v; want present=%v, ok=%v", got, ok, tc.present, tc.ok)
			}
		})
	}
}
