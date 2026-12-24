package firstrun

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const coreSet = `{"version":1,"flatpaks":[{"id":"org.example.Store","name":"Store"},{"id":"org.example.Clock","name":" Clock "}]}`

func TestCoreAppsUseOnlyTheRunningImage(t *testing.T) {
	dir := t.TempDir()
	release := filepath.Join(dir, "os-release")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "snow.core-flatpaks.json"), coreSet)
	write(filepath.Join(dir, "snowfield.core-flatpaks.json"), `{"version":1,"flatpaks":[{"id":"org.example.Other","name":"Other"}]}`)
	for _, tc := range []struct {
		release string
		want    []App
		bad     bool
	}{
		{`IMAGE_ID="snow"`, []App{{ID: "org.example.Store", Name: "Store"}, {ID: "org.example.Clock", Name: "Clock"}}, false},
		{`IMAGE_ID=snowfield`, []App{{ID: "org.example.Other", Name: "Other"}}, false},
		{"IMAGE_ID=floe", nil, false},
		{"ID=snow\n", nil, false},
		{"IMAGE_ID=../snow", nil, true},
	} {
		t.Run(tc.release, func(t *testing.T) {
			write(release, tc.release+"\n")
			apps, err := loadCoreApps(release, dir)
			if !reflect.DeepEqual(apps, tc.want) || (err != nil) != tc.bad {
				t.Fatalf("apps=%v, error=%v, want %v, error=%t", apps, err, tc.want, tc.bad)
			}
		})
	}
	write(release, "IMAGE_ID=snow\n")
	write(filepath.Join(dir, "snow.core-flatpaks.json"), strings.Repeat(" ", MaxAppsFileSize)+coreSet)
	if apps, err := loadCoreApps(release, dir); apps != nil || err == nil {
		t.Fatalf("oversized list accepted: %v, %v", apps, err)
	}
}

func TestCoreAppsRejectInvalidLists(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"bad syntax", `{`},
		{"trailing document", coreSet + ` {}`},
		{"unknown version", strings.Replace(coreSet, `"version":1`, `"version":2`, 1)},
		{"empty list", `{"version":1,"flatpaks":[]}`},
		{"blank name", strings.Replace(coreSet, `"Store"`, `" "`, 1)},
		{"invalid ID", strings.Replace(coreSet, `org.example.Store`, `--app`, 1)},
		{"duplicate ID", strings.Replace(coreSet, `org.example.Clock`, `org.example.Store`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if apps, err := parseCoreApps([]byte(tc.body)); apps != nil || err == nil {
				t.Errorf("invalid list accepted: %v, %v", apps, err)
			}
		})
	}
}

func TestCoreAppsIgnoreUnknownVersionOneFields(t *testing.T) {
	data := `{"version":1,"source":"test","flatpaks":[{"id":"org.example.Store","name":"Store","category":"Tools"}]}`
	apps, err := parseCoreApps([]byte(data))
	want := []App{{ID: "org.example.Store", Name: "Store"}}
	if err != nil || !reflect.DeepEqual(apps, want) {
		t.Fatalf("apps=%v, err=%v, want %v", apps, err, want)
	}
}
