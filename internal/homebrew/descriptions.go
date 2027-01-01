package homebrew

import (
	"fmt"
	"strings"
)

// SearchDescriptionLimit caps the names in one optional lookup for search
// results. Results beyond the cap keep their install command.
const SearchDescriptionLimit = 20

// Descriptions returns the descriptions Homebrew reports for names in one
// package namespace. A name without a returned description is absent from the
// map, so its caller can keep the usual fallback text.
func Descriptions(names []string, kind PackageKind) (map[string]string, error) {
	return descriptionsWith(runBrewCommand, names, kind)
}

func descriptionsWith(run func(...string) (string, error), names []string, kind PackageKind) (map[string]string, error) {
	descriptions := make(map[string]string)
	if len(names) == 0 {
		return descriptions, nil
	}
	if len(names) > SearchDescriptionLimit {
		names = names[:SearchDescriptionLimit]
	}

	flag := "--formula"
	if kind == Cask {
		flag = "--cask"
	} else if kind != Formula {
		return nil, fmt.Errorf("unknown Homebrew package kind %q", kind)
	}
	args := make([]string, 0, len(names)+2)
	args = append(args, "desc", flag)
	args = append(args, names...)
	output, err := run(args...)
	if err != nil {
		return nil, err
	}
	parseDescriptions(output, names, kind, descriptions)
	return descriptions, nil
}

func parseDescriptions(output string, names []string, kind PackageKind, descriptions map[string]string) {
	for _, line := range strings.Split(output, "\n") {
		reported, text, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		reported = strings.TrimSpace(reported)
		for _, name := range names {
			if !sameDescriptionName(reported, name, kind) {
				continue
			}
			text = strings.TrimSpace(text)
			if kind == Cask && strings.HasPrefix(text, "(") {
				// A cask prints its display name before the description:
				// "token: (Display Name) description".
				_, rest, found := strings.Cut(text, ") ")
				if !found {
					text = ""
				} else {
					text = strings.TrimSpace(rest)
				}
			}
			if text != "" {
				descriptions[name] = text
			}
			break
		}
	}
}

func sameDescriptionName(reported, requested string, kind PackageKind) bool {
	if reported == requested {
		return true
	}
	prefix := "homebrew/core/"
	if kind == Cask {
		prefix = "homebrew/cask/"
	}
	return strings.TrimPrefix(reported, prefix) == strings.TrimPrefix(requested, prefix)
}
