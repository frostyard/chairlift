// Package whatsnew reads Snosi's local, read-only What's new files. It never
// queries a package database, starts a process or uses the network.
package whatsnew

import (
	"encoding/json"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	imageDir   = "usr/share/frostyard"
	sidecarDir = "run/snosi"
	historyDir = "var/lib/snosi-package-history"
	maxFile    = 4 << 20
)

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-fA-F]{64}$`)

// Note is one plain-text fragment from the image, dated by merge time.
type Note struct {
	ID       string    `json:"id"`
	MergedAt time.Time `json:"merged_at"`
	Suite    string    `json:"suite"`
	Category string    `json:"category"`
	Text     string    `json:"text"`
}

type notesFile struct {
	SchemaVersion int      `json:"schema_version"`
	ImageID       string   `json:"image_id"`
	Suite         string   `json:"suite"`
	KeyPackages   []string `json:"key_packages"`
	Notes         []Note   `json:"notes"`
}

// Running holds the immutable data from the image actually booted. A valid
// empty notes file makes the page available just like a populated one.
type Running struct {
	file     *notesFile
	packages inventory
}

func (r Running) Available() bool { return r.file != nil }

func (r Running) Notes() []Note {
	if r.file == nil {
		return nil
	}
	return r.file.Notes
}

func (r Running) ImageName() string {
	if r.file != nil && r.file.ImageID == "snowfield" {
		return "Snowfield"
	}
	return "Snow"
}

// ReadRunning selects the file using the running os-release, never the
// update channel, latest history snapshot, or a name from the waiting image.
func ReadRunning(root fs.FS) Running {
	var id, suite string
	for line := range strings.SplitSeq(string(read(root, "usr/lib/os-release")), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "IMAGE_ID":
			id = strings.Trim(value, `"'`)
		case "VERSION_CODENAME":
			suite = strings.Trim(value, `"'`)
		}
	}
	if (id != "snow" && id != "snowfield") || !knownSuite(suite) {
		return Running{}
	}
	file := readNotes(root, path.Join(imageDir, id+".whats-new.json"), id, suite)
	if file == nil {
		return Running{}
	}
	return Running{file: file, packages: parsePackages(read(root, path.Join(imageDir, id+".packages.txt")))}
}

// Waiting is data bound to a staged image that will apply at restart. A nil
// Packages means the diff is unavailable, not that no packages will change.
type Waiting struct {
	Notes    []Note
	Packages *PackageDiff
}

// ReadWaiting resolves the stager's link once and only accepts the matching
// digest sidecar. The supplied digest must come from applicable stage status,
// not from the sidecar itself. Its two optional results degrade independently.
func (r Running) ReadWaiting(root fs.FS, digest string) Waiting {
	if !r.Available() || !digestPattern.MatchString(digest) {
		return Waiting{}
	}
	target, err := fs.ReadLink(root, sidecarDir+"/staged-packages")
	if err != nil || target != "staged-packages."+strings.Replace(digest, ":", "-", 1) {
		return Waiting{}
	}
	dir := path.Join(sidecarDir, target)
	identity := strings.TrimSuffix(string(read(root, path.Join(dir, "identity"))), "\n")
	if identity != "digest="+digest {
		return Waiting{}
	}

	var w Waiting
	globs := r.file.KeyPackages
	if staged := readNotes(root, path.Join(dir, "whats-new.json"), r.file.ImageID, ""); staged != nil {
		globs = staged.KeyPackages
		installed := make(map[string]bool, len(r.file.Notes))
		for _, note := range r.file.Notes {
			installed[note.ID] = true
		}
		for _, note := range staged.Notes {
			if !installed[note.ID] {
				w.Notes = append(w.Notes, note)
			}
		}
	}
	w.Packages = comparePackages(r.packages, parsePackages(read(root, path.Join(dir, "packages.txt"))), globs)
	return w
}

func knownSuite(s string) bool { return s == "trixie" || s == "forky" }

func readNotes(root fs.FS, name, imageID, suite string) *notesFile {
	var f notesFile
	if json.Unmarshal(read(root, name), &f) != nil || f.SchemaVersion != 1 || f.ImageID != imageID ||
		!knownSuite(f.Suite) || (suite != "" && f.Suite != suite) || f.Notes == nil {
		return nil
	}
	seen := make(map[string]bool, len(f.Notes))
	valid := f.Notes[:0]
	for _, note := range f.Notes {
		if strings.TrimSpace(note.ID) == "" || strings.TrimSpace(note.Text) == "" || note.MergedAt.IsZero() ||
			(note.Suite != "both" && note.Suite != f.Suite) || seen[note.ID] {
			continue
		}
		seen[note.ID] = true
		valid = append(valid, note)
	}
	f.Notes = valid
	slices.SortStableFunc(f.Notes, func(a, b Note) int { return b.MergedAt.Compare(a.MergedAt) })
	return &f
}

// read bounds local inputs and treats optional, malformed or unavailable
// data as missing. Paths come only from the fixed Snosi contract.
func read(root fs.FS, name string) []byte {
	f, err := root.Open(name)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(data) > maxFile {
		return nil
	}
	return data
}
