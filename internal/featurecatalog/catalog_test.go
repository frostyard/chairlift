package featurecatalog

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogueFallback(t *testing.T) {
	for _, tc := range []struct{ name, json string }{
		{"empty", ""},
		{"invalid JSON", `{"schema_version":1`},
		{"trailing data", `{"schema_version":1,"features":{}} null`},
		{"old schema", `{"features":{}}`},
		{"future schema", `{"schema_version":2,"features":{}}`},
		{"wrong type", `{"schema_version":"1","features":{}}`},
		{"no features object", `{"schema_version":1,"features":null}`},
		{"oversize", `{"schema_version":1,"features":{}}` + strings.Repeat(" ", maxBytes)},
		{"invalid UTF-8", `{"schema_version":1,"features":{},"unknown":"` + "\xff" + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := read(strings.NewReader(tc.json)); got != nil {
				t.Errorf("got %#v; want no catalogue", got)
			}
		})
	}
	if got := read(io.MultiReader(strings.NewReader("{"), failingReader{})); got != nil {
		t.Errorf("read error yielded %#v", got)
	}
	path := filepath.Join(t.TempDir(), "missing.json")
	if got := ReadFile(path); got != nil {
		t.Errorf("missing file yielded %#v", got)
	}
	if got := ReadFile(filepath.Dir(path)); got != nil {
		t.Errorf("reading a directory yielded %#v", got)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestCatalogueReadsWrittenFieldsAndSkipsBadEntries(t *testing.T) {
	const data = `{
		"schema_version": 1,
		"features": {
			"debdev": {
				"name": "Debian build tools",
				"summary": "Build a Debian or Ubuntu root filesystem",
				"description": "Make a clean build environment.",
				"links": {
					"project": "https://www.debian.org/",
					"documentation": "file:///tmp/guide",
					"license": "https://example.org/license",
					"other": "https://example.org/private"
				},
				"versions": ["not a display field"]
			},
			"bad-type": {"name": false, "summary": "One line", "description": "Longer"},
			"blank": {"name": "Tool", "summary": "  ", "description": "Longer"},
			"multiline": {"name": "Tool", "summary": "Two\nlines", "description": "Longer"},
			"incomplete": {"name": "Tool", "summary": "One line"},
			"null": null
		}
	}`
	path := filepath.Join(t.TempDir(), "feature-catalog.json")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog := ReadFile(path)
	want := Entry{
		Name: "Debian build tools", Summary: "Build a Debian or Ubuntu root filesystem", Description: "Make a clean build environment.",
		Links: Links{Project: "https://www.debian.org/", License: "https://example.org/license"},
	}
	if got := catalog["debdev"]; got != want || len(catalog) != 1 {
		t.Fatalf("catalogue = %#v; want only debdev: %#v", catalog, want)
	}
}

func TestCatalogueLinksFollowSnosiHTTPSFormat(t *testing.T) {
	for _, raw := range []string{
		"file:///tmp/guide", "javascript:alert(1)", "/local", "http://example.org",
		"https://user@example.org", "https://user:pw@example.org", "https://?foo=bar",
		"https://example.org:", "https://example.org:0", "https://example.org:65536",
		"https://invalid_.org/", "https://example.org\\fake", "https://myexample.org/?q=%Q2",
		"https://example.org/white space", "https://example.org/tést",
	} {
		t.Run(raw, func(t *testing.T) {
			if got := httpsLink(raw); got != "" {
				t.Errorf("accepted %q", got)
			}
		})
	}
	for _, raw := range []string{"https://example.org", "https://Example.org:8443/guide?q=a%20b#notes"} {
		t.Run(raw, func(t *testing.T) {
			if got := httpsLink(raw); got != raw {
				t.Errorf("got %q; want %q unchanged", got, raw)
			}
		})
	}
}
