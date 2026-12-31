// Package sysupdate reads the bootc stager's unprivileged status records.
package sysupdate

import (
	"log"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	// UpdateCheckPath records the outcome of the most recent stager run.
	// World-readable, root-written, cleared by reboot (/run is tmpfs).
	UpdateCheckPath = "/run/snosi/update-check"
	// StagedSemaphorePath is the reboot-pending semaphore: present exactly
	// while a downloaded update awaits the reboot that applies it.
	StagedSemaphorePath = "/run/snosi/update-staged"
	// DeferredPath is the marker Snow's timer dispatcher touches whenever
	// it puts off a scheduled OS update because the connection is metered.
	// It is not a live network reading, and a manual check does not clear it.
	DeferredPath = "/run/snosi-update-unmetered/bootc-update-stage/deferred"
)

// CheckOutcome is the outcome field of an update-check state file.
type CheckOutcome string

const (
	OutcomeCurrent CheckOutcome = "current"
	OutcomeStaged  CheckOutcome = "staged"
	OutcomeFailed  CheckOutcome = "failed"
	// OutcomeHeldRollback is the bootc stager's record that the published
	// digest equals the rollback deployment. Nothing was staged, and the
	// match proves neither direction of version movement nor who started
	// it: it is not "current".
	OutcomeHeldRollback CheckOutcome = "held-rollback"
	// OutcomeUnknown covers an absent file or an unrecognized outcome value.
	OutcomeUnknown CheckOutcome = ""
)

// UpdateCheck is the parsed /run/snosi/update-check state file.
type UpdateCheck struct {
	Outcome         CheckOutcome
	CheckedAt       string
	Image           string
	RunningVersion  string
	RemoteVersion   string
	RollbackVersion string
	StagedLocked    bool
	RollbackQueued  bool
}

// StagedUpdate is the parsed /run/snosi/update-staged semaphore.
type StagedUpdate struct {
	Image    string
	Version  string
	Digest   string
	StagedAt string
}

var versionPattern = regexp.MustCompile(`^[0-9]{14}$`)

// ValidVersion reports whether s is an image timestamp version: exactly
// 14 ASCII digits (UTC YYYYMMDDHHMMSS). Fixed width means
// lexicographic comparison equals numeric comparison.
func ValidVersion(s string) bool {
	return versionPattern.MatchString(s)
}

// VersionTime parses the UTC build time in an image label. A missing or
// invalid label has no build time.
func VersionTime(version string) time.Time {
	if ValidVersion(version) {
		if date, err := time.Parse("20060102150405", version); err == nil {
			return date
		}
	}
	return time.Time{}
}

// parseKeyValues splits newline-separated key=value data. The first
// occurrence of a key wins; blank lines and lines without '=' are ignored.
func parseKeyValues(data []byte) map[string]string {
	fields := make(map[string]string)
	for line := range strings.SplitSeq(string(data), "\n") {
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		if _, seen := fields[key]; !seen {
			fields[key] = value
		}
	}
	return fields
}

// ParseUpdateCheck parses update-check state file contents. Unknown keys and
// unknown outcome values are tolerated: an unrecognized outcome maps to
// OutcomeUnknown rather than an error, so a future stager field cannot break
// the status display.
func ParseUpdateCheck(data []byte) UpdateCheck {
	fields := parseKeyValues(data)
	check := UpdateCheck{
		CheckedAt:       fields["checked_at"],
		Image:           fields["image"],
		RunningVersion:  fields["running_version"],
		RemoteVersion:   fields["remote_version"],
		RollbackVersion: fields["rollback_version"],
		StagedLocked:    fields["staged_locked"] == "true",
		RollbackQueued:  fields["rollback_queued"] == "true" || fields["outcome"] == "rollback-queued",
	}
	switch outcome := CheckOutcome(fields["outcome"]); outcome {
	case OutcomeCurrent, OutcomeStaged, OutcomeFailed, OutcomeHeldRollback:
		check.Outcome = outcome
	default:
		check.Outcome = OutcomeUnknown
	}
	return check
}

// ParseStagedUpdate parses update-staged semaphore contents.
func ParseStagedUpdate(data []byte) StagedUpdate {
	fields := parseKeyValues(data)
	return StagedUpdate{
		Image:    fields["image"],
		Version:  fields["version"],
		Digest:   fields["digest"],
		StagedAt: fields["staged_at"],
	}
}

// DisplayVersion returns the staged version identifier for presentation:
// the 14-digit version when valid, else a shortened digest, else "".
func (s *StagedUpdate) DisplayVersion() string {
	if s == nil {
		return ""
	}
	if ValidVersion(s.Version) {
		return s.Version
	}
	if s.Digest != "" {
		digest := strings.TrimPrefix(s.Digest, "sha256:")
		if len(digest) > 12 {
			digest = digest[:12]
		}
		return digest
	}
	return ""
}

// FreshSince reports whether c is affirmative evidence that a check ran
// after before was read: the record must carry a parseable checked_at and
// differ from the earlier record. A missing, malformed or unchanged record
// proves nothing about the latest attempt, because the stager exits zero
// without writing when another job holds its lock. Timestamps have second
// resolution, so an identical repeat reads as unchanged and stays
// unconfirmed rather than risking a false success.
func (c *UpdateCheck) FreshSince(before *UpdateCheck) bool {
	if c == nil {
		return false
	}
	if _, err := time.Parse(time.RFC3339, c.CheckedAt); err != nil {
		return false
	}
	return before == nil || *before != *c
}

// readUpdateCheckFrom reads and parses an update-check file. An absent file
// is a normal state (no check has run this boot), reported as (nil, nil).
func readUpdateCheckFrom(path string) (*UpdateCheck, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	check := ParseUpdateCheck(data)
	return &check, nil
}

// readStagedUpdateFrom reads and parses an update-staged semaphore. An
// absent file is a normal state (nothing staged), reported as (nil, nil).
func readStagedUpdateFrom(path string) (*StagedUpdate, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	staged := ParseStagedUpdate(data)
	return &staged, nil
}

// ReadUpdateCheck reads the fixed update-check state file.
func ReadUpdateCheck() (*UpdateCheck, error) {
	return readUpdateCheckFrom(UpdateCheckPath)
}

// ReadStagedUpdate reads the fixed update-staged semaphore.
func ReadStagedUpdate() (*StagedUpdate, error) {
	return readStagedUpdateFrom(StagedSemaphorePath)
}

// readDeferredFrom reports whether a readable regular marker is newer than
// the last recorded check. Without a usable check timestamp there is nothing
// to supersede the marker. The check outcome does not affect the comparison.
func readDeferredFrom(path string, check *UpdateCheck) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if check != nil {
		if at, err := time.Parse(time.RFC3339, check.CheckedAt); err == nil && !info.ModTime().After(at) {
			return false
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// Status is the combined unprivileged update state. Either pointer may be
// nil when its file is absent. Deferred reports an eligible timer marker,
// one not superseded by an equally recent or newer check timestamp.
type Status struct {
	Check    *UpdateCheck
	Staged   *StagedUpdate
	Deferred bool
}

// getStatusFrom reads the three fixed state paths. It never fails hard: an
// unreadable state file is logged and treated as absent, so the UI degrades
// to the idle state rather than an error. An unreadable deferral marker
// counts as absent.
func getStatusFrom(checkPath, stagedPath, deferredPath string) Status {
	check, err := readUpdateCheckFrom(checkPath)
	if err != nil {
		log.Printf("sysupdate: reading %s: %v", checkPath, err)
	}
	staged, err := readStagedUpdateFrom(stagedPath)
	if err != nil {
		log.Printf("sysupdate: reading %s: %v", stagedPath, err)
	}
	return Status{Check: check, Staged: staged, Deferred: readDeferredFrom(deferredPath, check)}
}

// GetStatus reads the stager's state files and Snow's deferral marker.
func GetStatus() Status {
	return getStatusFrom(UpdateCheckPath, StagedSemaphorePath, DeferredPath)
}

// IsStaged reports whether an update is downloaded and pending a reboot.
// The semaphore is authoritative; outcome=staged covers the anomalous case
// of a check record without its semaphore.
func (s Status) IsStaged() bool {
	if s.Staged != nil {
		return true
	}
	return s.Check != nil && s.Check.Outcome == OutcomeStaged
}

// Presentation reduces the state files to the scalar inputs of the pure
// subtitle formatter, one row per distinct outcome:
//   - staged semaphore present        -> ("staged", staged version, "")
//   - no semaphore, outcome=staged    -> ("staged", remote_version, "")
//   - outcome=current                 -> ("current", "", checked_at)
//   - outcome=failed                  -> ("failed", "", checked_at)
//   - outcome=held-rollback           -> ("held-rollback", "", checked_at)
//   - files absent or outcome unknown -> ("", "", "")   (idle prompt)
//
// The semaphore wins over every check outcome: it is the OS's reboot-pending
// signal and legitimately outlives later "nothing newer" check runs.
func (s Status) Presentation() (outcome, version, checkedAt string) {
	if s.Staged != nil {
		return string(OutcomeStaged), s.Staged.DisplayVersion(), ""
	}
	if s.Check == nil {
		return "", "", ""
	}
	switch s.Check.Outcome {
	case OutcomeStaged:
		return string(OutcomeStaged), s.Check.RemoteVersion, ""
	case OutcomeCurrent:
		return string(OutcomeCurrent), "", s.Check.CheckedAt
	case OutcomeFailed:
		return string(OutcomeFailed), "", s.Check.CheckedAt
	case OutcomeHeldRollback:
		return string(OutcomeHeldRollback), "", s.Check.CheckedAt
	default:
		return "", "", ""
	}
}
