package whatsnew

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const testDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func fixture(t *testing.T) (fstest.MapFS, string) {
	t.Helper()
	file := func(name string) *fstest.MapFile {
		data, err := os.ReadFile(path.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return &fstest.MapFile{Data: data}
	}
	dir := "staged-packages." + strings.Replace(testDigest, ":", "-", 1)
	target := path.Join(sidecarDir, dir)
	return fstest.MapFS{
		"usr/lib/os-release":              {Data: []byte("IMAGE_ID=snow\nVERSION_CODENAME=trixie\n")},
		imageDir + "/snow.whats-new.json": file("running.json"),
		imageDir + "/snow.packages.txt":   file("running.packages.txt"),
		sidecarDir + "/staged-packages":   {Mode: fs.ModeSymlink, Data: []byte(dir)},
		target + "/identity":              {Data: []byte("digest=" + testDigest + "\n")},
		target + "/whats-new.json":        file("waiting.json"),
		target + "/packages.txt":          file("waiting.packages.txt"),
	}, target
}

func TestRunningNotesVisibilityAndProduct(t *testing.T) {
	for _, state := range []string{"valid", "empty", "missing", "future schema", "bad json", "wrong suite", "unsupported image", "snowfield"} {
		t.Run(state, func(t *testing.T) {
			root, _ := fixture(t)
			name := imageDir + "/snow.whats-new.json"
			want, count := true, 2
			switch state {
			case "empty":
				root[name].Data = []byte(`{"schema_version":1,"image_id":"snow","suite":"trixie","notes":[]}`)
				count = 0
			case "missing":
				delete(root, name)
				want = false
			case "future schema":
				root[name].Data = bytes.Replace(root[name].Data, []byte(`"schema_version": 1`), []byte(`"schema_version": 2`), 1)
				want = false
			case "bad json":
				root[name].Data = append(root[name].Data, 'x')
				want = false
			case "wrong suite":
				root["usr/lib/os-release"].Data = []byte("IMAGE_ID=snow\nVERSION_CODENAME=forky\n")
				want = false
			case "unsupported image":
				root["usr/lib/os-release"].Data = []byte("IMAGE_ID=../snow\nVERSION_CODENAME=forky\n")
				want = false
			case "snowfield":
				root["usr/lib/os-release"].Data = []byte("IMAGE_ID=\"snowfield\"\nVERSION_CODENAME=forky\n")
				blob := bytes.ReplaceAll(root[name].Data, []byte(`"snow"`), []byte(`"snowfield"`))
				root[imageDir+"/snowfield.whats-new.json"] = &fstest.MapFile{Data: bytes.ReplaceAll(blob, []byte(`"trixie"`), []byte(`"forky"`))}
			}
			got := ReadRunning(root)
			if got.Available() != want || (want && len(got.Notes()) != count) || (!want && len(got.Notes()) != 0) {
				t.Fatalf("%s: running available=%v, notes=%+v", state, got.Available(), got.Notes())
			}
			if state == "snowfield" && got.ImageName() != "Snowfield" {
				t.Fatalf("image name: %s", got.ImageName())
			}
		})
	}
}

func TestWaitingNotesAndPackageDiff(t *testing.T) {
	root, dir := fixture(t)
	// A suite switch is not a reason to drop notes from a matching digest.
	staged := root[dir+"/whats-new.json"]
	staged.Data = bytes.Replace(staged.Data, []byte(`"suite": "trixie"`), []byte(`"suite": "forky"`), 1)
	got := ReadRunning(root).ReadWaiting(root, testDigest)
	if len(got.Notes) != 9 || got.Notes[0].ID != "both:abcd1234:1" || got.Notes[8].Category != "Security" {
		t.Fatalf("stage note difference: %+v", got.Notes)
	}
	want := []PackageChange{
		{"firmware-amd-graphics", "20261019-1~bpo13+1", "20261124-1~bpo13+1", true},
		{"firmware-atheros", "20261019-1~bpo13+1", "20261124-1~bpo13+1", false},
		{"frostyard-chairlift", "0.18.0", "0.21.0", true},
		{"frostyard-updex", "2.4.2", "2.7.0", true},
		{"libfoo:amd64", "1.1", "1.0", false},
		{"libfoo:i386", "1.0", "", false},
		{"libwidget", "", "2:1.0+deb13u2", false},
	}
	if got.Packages == nil || !reflect.DeepEqual(got.Packages.Changes, want) {
		t.Fatalf("stage package difference: %+v, want %+v", got.Packages, want)
	}
}

func TestWaitingRejectsUnboundSidecar(t *testing.T) {
	for _, state := range []string{"no digest", "different digest", "no symlink", "wrong target", "wrong identity", "extra identity line"} {
		t.Run(state, func(t *testing.T) {
			root, dir := fixture(t)
			digest := testDigest
			switch state {
			case "no digest":
				digest = ""
			case "different digest":
				digest = "sha256:" + strings.Repeat("f", 64)
			case "no symlink":
				delete(root, sidecarDir+"/staged-packages")
			case "wrong target":
				root[sidecarDir+"/staged-packages"].Data = []byte("../" + dir)
			case "wrong identity":
				root[dir+"/identity"].Data = []byte("version=20261229000000\n")
			case "extra identity line":
				root[dir+"/identity"].Data = append(root[dir+"/identity"].Data, []byte("other=x\n")...)
			}
			got := ReadRunning(root).ReadWaiting(root, digest)
			if len(got.Notes) != 0 || got.Packages != nil {
				t.Fatalf("accepted stale waiting data: %+v", got)
			}
		})
	}
}

func TestOptionalWaitingFilesDegradeIndependently(t *testing.T) {
	root, dir := fixture(t)
	running := ReadRunning(root)
	delete(root, dir+"/whats-new.json")
	if got := running.ReadWaiting(root, testDigest); len(got.Notes) != 0 || got.Packages == nil {
		t.Fatalf("old stager without notes lost package changes: %+v", got)
	}
	root, dir = fixture(t)
	root[dir+"/packages.txt"].Data = []byte("broken inventory\n")
	if got := running.ReadWaiting(root, testDigest); len(got.Notes) != 9 || got.Packages != nil {
		t.Fatalf("broken inventory affected notes or passed validation: %+v", got)
	}
}

func TestHistoryUsesBootOrderIncludingRollbackAndSuiteSwitch(t *testing.T) {
	root, dir := fixture(t)
	running := ReadRunning(root)
	put := func(name string, file *fstest.MapFile) { root[path.Join(historyDir, name+".packages.txt")] = file }
	old, next := root[imageDir+"/snow.packages.txt"], root[dir+"/packages.txt"]
	put("0000000041.20261228T111000Z.snow.trixie.20261224100000", old)
	put("0000000042.20261229T160000Z.snow.forky.20261228000000", next)
	put("0000000043.20261229T010000Z.snow.trixie.20261224100000", old)  // rollback and clock set back
	put("0000000045.20261230T010000Z.snow.trixie.20261230100000", next) // missing sequence; no comparison
	put("0000000046.20261231T110000Z.snow.trixie.20261231000000", &fstest.MapFile{Data: []byte("unreadable inventory")})
	put("0000000047.20261231T120000Z.snow.trixie.20261231000000", old) // no comparison across bad inventory either
	put("z-invalid-name", next)
	got := running.ReadHistory(root)
	if len(got) != 2 || got[0].Sequence != "0000000043" || got[1].Sequence != "0000000042" ||
		got[0].Packages.Changes[2].To != "0.18.0" || got[1].Packages.Changes[2].To != "0.21.0" {
		t.Fatalf("history = %+v", got)
	}
	days := Days(running.Notes(), got, time.FixedZone("Pacific", -8*60*60))
	if len(days) != 3 || days[0].Date != "2026-12-29" || days[0].Boots[0].Sequence != "0000000042" ||
		days[1].Date != "2026-12-28" || days[1].Boots[0].Sequence != "0000000043" ||
		days[2].Date != "2026-12-24" || len(days[2].Notes) != 2 {
		t.Fatalf("local days = %+v", days)
	}
	if staged := running.ReadWaiting(root, testDigest); staged.Packages == nil || len(staged.Packages.Changes) != 7 {
		t.Fatalf("waiting did not use running inventory: %+v", staged)
	}
}
