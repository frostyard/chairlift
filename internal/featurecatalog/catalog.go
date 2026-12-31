// Package featurecatalog reads the optional display copy shipped by Snosi.
// The catalogue describes features; it does not determine which ones exist.
package featurecatalog

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	catalogPath = "/usr/share/snosi/feature-catalog.json"
	maxBytes    = 256 * 1024 // The base image's catalogue is tens of KiB.
)

// Entry holds written copy for one feature ID. An empty link is not offered.
type Entry struct {
	Name        string   `json:"name"`
	Summary     string   `json:"summary"`
	Description string   `json:"description"`
	Programs    []string `json:"programs,omitempty"`
	Links       Links    `json:"links"`
}

// Links are the kinds in Snosi's schema, not arbitrary labels or commands.
type Links struct {
	Project       string `json:"project"`
	Documentation string `json:"documentation"`
	License       string `json:"license"`
}

// Read loads the running image's optional catalogue. Failures are silent:
// listing and checking features do not depend on this information.
func Read() map[string]Entry { return ReadFile(catalogPath) }

// ReadFile reads the same format at a specific path, for fixture tests.
func ReadFile(path string) map[string]Entry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	return read(f)
}

func read(r io.Reader) map[string]Entry {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil || len(data) > maxBytes || !utf8.Valid(data) {
		return nil
	}
	var catalog struct {
		Version  int                        `json:"schema_version"`
		Features map[string]json.RawMessage `json:"features"`
	}
	if json.Unmarshal(data, &catalog) != nil || catalog.Version != 1 || catalog.Features == nil {
		return nil
	}
	entries := make(map[string]Entry, len(catalog.Features))
	for id, raw := range catalog.Features {
		// Decode the optional list independently. A wrong type here must not
		// send otherwise valid written copy back to the legacy fallback.
		var wire struct {
			Entry
			Programs json.RawMessage `json:"programs"`
		}
		if json.Unmarshal(raw, &wire) != nil ||
			!plainLine(wire.Name) || !plainLine(wire.Summary) || !plainLine(wire.Description) {
			continue // Bad copy on one row must not hide copy on its neighbours.
		}
		entry := wire.Entry
		entry.Programs = programNames(wire.Programs)
		entry.Links.Project = httpsLink(entry.Links.Project)
		entry.Links.Documentation = httpsLink(entry.Links.Documentation)
		entry.Links.License = httpsLink(entry.Links.License)
		entries[id] = entry
	}
	return entries
}

func programNames(raw json.RawMessage) []string {
	var names []string
	if json.Unmarshal(raw, &names) != nil || len(names) == 0 {
		return nil
	}
	for _, name := range names {
		if !plainLine(name) {
			return nil
		}
	}
	return names
}

func plainLine(text string) bool {
	return strings.TrimSpace(text) != "" && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

const dnsLabel = `[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?`

var dnsName = regexp.MustCompile(`(?i)^(?:` + dnsLabel + `\.)+` + dnsLabel + `$`)

// Follow Snosi's public HTTPS URL format. Never turn another scheme, an
// ambiguous authority or a malformed URL into a browser action.
func httpsLink(raw string) string {
	if !strings.HasPrefix(raw, "https://") || strings.IndexFunc(raw, func(r rune) bool {
		return r <= ' ' || r >= 127 || strings.ContainsRune(`<>"\`, r)
	}) >= 0 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || !dnsName.MatchString(u.Hostname()) || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	if port := u.Port(); port != "" {
		// Parse has already checked that the port contains only digits.
		if n := strings.TrimLeft(port, "0"); n == "" || len(n) > 5 || len(n) == 5 && n > "65535" {
			return ""
		}
	}
	if _, err := url.PathUnescape(raw); err != nil { // Also check escapes in the query.
		return ""
	}
	return raw
}
