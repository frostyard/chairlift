package whatsnew

import (
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type inventory map[string]string

// PackageChange retains architecture qualifiers and the exact Debian
// version strings. A missing From or To identifies an addition or removal.
type PackageChange struct {
	Name, From, To string
	Key            bool
}

type PackageDiff struct {
	Changes []PackageChange
}

func parsePackages(data []byte) inventory {
	out := make(inventory)
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] == "Listing..." {
			continue
		}
		name, _, found := strings.Cut(fields[0], "/")
		if !found || name == "" || len(fields) < 2 || out[name] != "" {
			return nil // An incomplete inventory would invent removals.
		}
		out[name] = fields[1]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func comparePackages(old, next inventory, globs []string) *PackageDiff {
	if old == nil || next == nil {
		return nil
	}
	var changes []PackageChange
	appendChange := func(name, from, to string) {
		if from != to {
			base, _, _ := strings.Cut(name, ":")
			key := slices.ContainsFunc(globs, func(pattern string) bool { ok, _ := path.Match(pattern, base); return ok })
			changes = append(changes, PackageChange{Name: name, From: from, To: to, Key: key})
		}
	}
	for name, from := range old {
		appendChange(name, from, next[name])
	}
	for name, to := range next {
		if _, found := old[name]; !found {
			appendChange(name, "", to)
		}
	}
	slices.SortFunc(changes, func(a, b PackageChange) int { return strings.Compare(a.Name, b.Name) })
	return &PackageDiff{Changes: changes}
}

const captureLayout = "20060102T150405Z"

var historyPattern = regexp.MustCompile(`^([0-9]{10})\.([0-9]{8}T[0-9]{6}Z)\.(snow|snowfield)\.(trixie|forky)\.([0-9]{14})\.packages\.txt$`)

// RecordedSuite reports a suite only when the local boot history agrees for
// the exact build stamp. The filenames describe observations, not digests.
func RecordedSuite(root fs.FS, version string) string {
	entries, err := fs.ReadDir(root, historyDir)
	if err != nil {
		return ""
	}
	var suite string
	for _, entry := range entries {
		match, _ := historyMatch(entry)
		if match == nil || match[5] != version {
			continue
		}
		if suite != "" && suite != match[4] {
			return ""
		}
		suite = match[4]
	}
	return suite
}

func historyMatch(entry fs.DirEntry) ([]string, time.Time) {
	if entry.Type().IsRegular() {
		if match := historyPattern.FindStringSubmatch(entry.Name()); match != nil {
			if at, err := time.Parse(captureLayout, match[2]); err == nil {
				return match, at
			}
		}
	}
	return nil, time.Time{}
}

// BootChange compares adjacent snapshots in boot order. It is dated by the
// later capture, not by the image's build version or when any note merged.
type BootChange struct {
	Sequence string
	At       time.Time
	Packages *PackageDiff
}

// ReadHistory reads the current window of up to ten snapshots. It never
// bridges a gap, substitutes a history file for the running image, or
// interprets an unavailable snapshot as an empty inventory.
func (r Running) ReadHistory(root fs.FS) []BootChange {
	if !r.Available() {
		return nil
	}
	entries, err := fs.ReadDir(root, historyDir)
	if err != nil {
		return nil
	}
	type snapshot struct {
		name, seq string
		at        time.Time
	}
	var snapshots []snapshot
	for _, entry := range entries {
		if match, at := historyMatch(entry); match != nil {
			snapshots = append(snapshots, snapshot{entry.Name(), match[1], at})
		}
	}
	// ReadDir sorts by filename, whose fixed-width first field is the sequence.
	snapshots = snapshots[max(len(snapshots)-10, 0):]
	var changes []BootChange
	var previous inventory
	var previousSeq uint64
	for _, snap := range snapshots {
		next := parsePackages(read(root, path.Join(historyDir, snap.name)))
		seq, _ := strconv.ParseUint(snap.seq, 10, 64) // Ten validated digits.
		if seq == previousSeq+1 {
			if diff := comparePackages(previous, next, r.file.KeyPackages); diff != nil && len(diff.Changes) > 0 {
				changes = append(changes, BootChange{Sequence: snap.seq, At: snap.at, Packages: diff})
			}
		}
		previous, previousSeq = next, seq
	}
	slices.Reverse(changes) // Later boots first within the same displayed day.
	return changes
}

// Day groups notes and independently dated package comparisons by local
// calendar day. The two timestamps have different meanings.
type Day struct {
	Date  string // YYYY-MM-DD in the supplied location
	Notes []Note
	Boots []BootChange
}

func Days(notes []Note, boots []BootChange, location *time.Location) []Day {
	days := make(map[string]Day)
	for _, note := range notes {
		date := note.MergedAt.In(location).Format(time.DateOnly)
		day := days[date]
		day.Date, day.Notes = date, append(day.Notes, note)
		days[date] = day
	}
	for _, boot := range boots {
		date := boot.At.In(location).Format(time.DateOnly)
		day := days[date]
		day.Date, day.Boots = date, append(day.Boots, boot)
		days[date] = day
	}
	dates := slices.Sorted(maps.Keys(days))
	slices.Reverse(dates)
	out := make([]Day, 0, len(dates))
	for _, date := range dates {
		out = append(out, days[date])
	}
	return out
}
