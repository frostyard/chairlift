package pageview

import (
	"slices"
	"strconv"
	"strings"
)

// OSDetails is the operating system column of the Overview's System details.
type OSDetails struct {
	Name, Base string
	Links      []HelpResource
	More       []OSReleaseEntry
}

// OSReleaseDetails separates the descriptive summary and common links from
// the technical metadata. It never supplies a URL that the image didn't set.
func OSReleaseDetails(entries []OSReleaseEntry) OSDetails {
	fields := make(map[string]string, len(entries))
	for _, entry := range entries {
		fields[entry.Key] = entry.Value
	}
	details := OSDetails{Name: fields["PRETTY_NAME"]}
	switch fields["ID"] {
	case "snow", "snowfield", "floe", "sundog", "base":
		if fields["NAME"] != "" {
			details.Name = fields["NAME"]
		}
		// Snosi carries Debian's release fields. A different Debian-derived
		// system can instead use its own VERSION_ID and VERSION_CODENAME.
		if slices.Contains(strings.Fields(fields["ID_LIKE"]), "debian") {
			details.Base = "Based on Debian"
			// Older testing images may only supply the codename, with 1.0 as
			// the sysext compatibility fallback rather than a Debian release.
			if v, err := strconv.Atoi(fields["VERSION_ID"]); err == nil && v > 0 {
				details.Base += " " + fields["VERSION_ID"]
			}
			if codename := fields["VERSION_CODENAME"]; codename != "" {
				details.Base += " (" + codename + ")"
			}
		}
	}
	if details.Name == "" {
		details.Name = fields["NAME"]
	}

	links := [...]struct{ key, label string }{
		{"HOME_URL", "Website"},
		{"DOCUMENTATION_URL", "Documentation"},
		{"SUPPORT_URL", "Get help"},
		{"BUG_REPORT_URL", "Report a bug"},
	}
	for _, link := range links {
		if value := fields[link.key]; strings.TrimSpace(value) != "" {
			details.Links = append(details.Links, HelpResource{Title: link.label, URL: value})
		}
		delete(fields, link.key)
	}
	for _, entry := range entries {
		if _, keep := fields[entry.Key]; !keep || strings.TrimSpace(entry.Value) == "" {
			continue
		}
		switch entry.Key {
		case "NAME", "PRETTY_NAME":
			if entry.Value == details.Name {
				continue
			}
		}
		details.More = append(details.More, entry)
	}
	return details
}
