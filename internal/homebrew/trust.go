package homebrew

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// UntrustedTap describes an untrusted tap and the packages installed from it.
// Package names are fully qualified (user/tap/name), ready for `brew trust`.
type UntrustedTap struct {
	Name     string
	Formulae []string
	Casks    []string
}

// parseUntrustedTapNames extracts names of untrusted taps from
// `brew tap-info --installed --json` output. The "trusted" key was added in
// Homebrew 6; older brew versions omit it entirely (and have no `brew
// trust` command). Trust checks don't apply to those versions, so don't
// treat a missing field as false.
func parseUntrustedTapNames(data []byte) ([]string, error) {
	var taps []struct {
		Name    string `json:"name"`
		Trusted *bool  `json:"trusted"`
	}
	if err := json.Unmarshal(data, &taps); err != nil {
		return nil, &Error{Message: fmt.Sprintf("failed to parse tap-info JSON: %v", err)}
	}
	var names []string
	for _, t := range taps {
		if t.Trusted != nil && !*t.Trusted {
			names = append(names, t.Name)
		}
	}
	return names, nil
}

// installedFormulaeByTap maps tap name -> qualified installed formula names
// by reading Cellar keg INSTALL_RECEIPT.json files. This is the only
// reliable source: brew itself refuses to load (and therefore list)
// formulae from untrusted taps.
func installedFormulaeByTap(cellarDir string) map[string][]string {
	byTap := make(map[string][]string)
	kegs, err := os.ReadDir(cellarDir)
	if err != nil {
		return byTap
	}
	for _, keg := range kegs {
		if !keg.IsDir() {
			continue
		}
		versions, err := os.ReadDir(filepath.Join(cellarDir, keg.Name()))
		if err != nil {
			continue
		}
		for _, v := range versions {
			receiptPath := filepath.Join(cellarDir, keg.Name(), v.Name(), "INSTALL_RECEIPT.json")
			data, err := os.ReadFile(receiptPath)
			if err != nil {
				continue
			}
			var receipt struct {
				Source struct {
					Tap string `json:"tap"`
				} `json:"source"`
			}
			if err := json.Unmarshal(data, &receipt); err != nil || receipt.Source.Tap == "" {
				continue
			}
			byTap[receipt.Source.Tap] = append(byTap[receipt.Source.Tap], receipt.Source.Tap+"/"+keg.Name())
			break // one receipt per keg is enough
		}
	}
	return byTap
}

// installedCasksByTap maps tap name -> qualified installed cask tokens by
// reading each cask's install receipt at
// <prefix>/Caskroom/<token>/.metadata/INSTALL_RECEIPT.json (written by
// Homebrew's Cask::Tab.create) and taking its source.tap field, the
// authoritative origin recorded at install time. This mirrors
// installedFormulaeByTap: brew itself refuses to load (and therefore list)
// casks from untrusted taps. Versioned .metadata/*/*/Casks/<token>.json
// metadata is not used: a cask installed from a tap is saved as a .rb
// Caskfile, so that JSON never exists for exactly the untrusted-tap casks the
// remediation UI exists for. Tokens without a readable receipt or with an
// empty source.tap are skipped.
func installedCasksByTap(caskroomDir string) map[string][]string {
	byTap := make(map[string][]string)
	entries, err := os.ReadDir(caskroomDir)
	if err != nil {
		return byTap
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		token := entry.Name()
		data, err := os.ReadFile(filepath.Join(caskroomDir, token, ".metadata", "INSTALL_RECEIPT.json"))
		if err != nil {
			continue
		}
		var receipt struct {
			Source struct {
				Tap string `json:"tap"`
			} `json:"source"`
		}
		if err := json.Unmarshal(data, &receipt); err != nil || receipt.Source.Tap == "" {
			continue
		}
		byTap[receipt.Source.Tap] = append(byTap[receipt.Source.Tap], receipt.Source.Tap+"/"+token)
	}
	return byTap
}

// brewPrefix returns Homebrew's installation prefix.
func brewPrefix() (string, error) {
	output, err := runBrewCommand("--prefix")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

// trustedPackages reads the explicit formula and cask entries from Homebrew.
func trustedPackages() (formulae, casks []string, err error) {
	output, err := runBrewCommand("trust", "--json=v1")
	if err != nil {
		return nil, nil, fmt.Errorf("list Homebrew package trust: %w", err)
	}
	var entries struct {
		Formulae []string `json:"formulae"`
		Casks    []string `json:"casks"`
	}
	if err := json.Unmarshal([]byte(output), &entries); err != nil {
		return nil, nil, fmt.Errorf("parse Homebrew package trust: %w", err)
	}
	// Homebrew prints both arrays, even when empty. A missing or null array
	// (or a null/empty entry) isn't evidence that nothing was trusted.
	if entries.Formulae == nil || entries.Casks == nil ||
		slices.Contains(entries.Formulae, "") || slices.Contains(entries.Casks, "") {
		return nil, nil, &Error{Message: "invalid Homebrew package trust listing: expected arrays of formula and cask names"}
	}
	return entries.Formulae, entries.Casks, nil
}

// ListUntrustedTaps returns untrusted taps that have at least one installed
// package still to trust, with qualified package names ready for `brew trust`.
// If the trust listing is unavailable, receipts alone cannot tell which
// packages are already trusted, so the check returns an error instead.
func ListUntrustedTaps() ([]UntrustedTap, error) {
	output, err := runBrewCommand("tap-info", "--installed", "--json")
	if err != nil {
		return nil, err
	}
	names, err := parseUntrustedTapNames([]byte(output))
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, nil
	}

	prefix, err := brewPrefix()
	if err != nil {
		return nil, err
	}
	formulaeByTap := installedFormulaeByTap(filepath.Join(prefix, "Cellar"))
	casksByTap := installedCasksByTap(filepath.Join(prefix, "Caskroom"))
	trustedFormulae, trustedCasks, err := trustedPackages()
	if err != nil {
		return nil, err
	}

	var result []UntrustedTap
	for _, name := range names {
		// Homebrew stores trust entries in lowercase and separates them by kind.
		formulae := slices.DeleteFunc(formulaeByTap[name], func(pkg string) bool {
			return slices.Contains(trustedFormulae, strings.ToLower(pkg))
		})
		casks := slices.DeleteFunc(casksByTap[name], func(pkg string) bool {
			return slices.Contains(trustedCasks, strings.ToLower(pkg))
		})
		if len(formulae) == 0 && len(casks) == 0 {
			continue // no installed packages left to trust
		}
		tap := UntrustedTap{Name: name, Formulae: formulae, Casks: casks}
		sort.Strings(tap.Formulae)
		sort.Strings(tap.Casks)
		result = append(result, tap)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

// UntrustedTapError indicates a brew command failed because packages come
// from untrusted taps (Homebrew 6 tap trust). Views should point users at
// the Untrusted Taps UI instead of dumping raw brew output.
type UntrustedTapError struct {
	Message string
}

func (e *UntrustedTapError) Error() string {
	return e.Message
}

// isUntrustedTapMessage reports whether brew output complains about
// untrusted taps.
func isUntrustedTapMessage(s string) bool {
	if s == "" {
		return false
	}
	return strings.Contains(s, "untrusted tap") || strings.Contains(s, "taps are not trusted")
}

// TrustPackages trusts every installed package from the given tap using
// `brew trust`. Trust is per-user (~/.homebrew/trust.json); no root needed.
func TrustPackages(tap UntrustedTap) error {
	if len(tap.Formulae) > 0 {
		args := append([]string{"trust", "--formula"}, tap.Formulae...)
		if _, err := runBrewCommand(args...); err != nil {
			return err
		}
	}
	if len(tap.Casks) > 0 {
		args := append([]string{"trust", "--cask"}, tap.Casks...)
		if _, err := runBrewCommand(args...); err != nil {
			return err
		}
	}
	return nil
}
