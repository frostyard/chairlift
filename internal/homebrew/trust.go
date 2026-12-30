package homebrew

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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

type tapTrustInfo struct {
	Name         string          `json:"name"`
	Trusted      *bool           `json:"trusted"`
	Remote       json.RawMessage `json:"remote,omitempty"`
	CustomRemote *bool           `json:"custom_remote"`
}

// parseUntrustedTaps keeps the current remote and Homebrew's classification
// of it alongside each untrusted tap. Homebrew versions before 6 omit the
// trusted field; a missing field does not mean the tap is untrusted.
func parseUntrustedTaps(data []byte) ([]tapTrustInfo, error) {
	var taps []tapTrustInfo
	if err := json.Unmarshal(data, &taps); err != nil {
		return nil, &Error{Message: fmt.Sprintf("failed to parse tap-info JSON: %v", err)}
	}
	return slices.DeleteFunc(taps, func(t tapTrustInfo) bool {
		return t.Trusted == nil || *t.Trusted
	}), nil
}

var (
	githubRemotePrefix = regexp.MustCompile(`^(?:[a-z][a-z0-9+.-]*://(?:[^@/]+@)?github\.com/|(?:[^@/]+@)?github\.com:)`)
	remoteHost         = regexp.MustCompile(`^(?:[a-z][a-z0-9+.-]*://)?(?:[^@/]+@)?([^/:]+)`)
	scpRemote          = regexp.MustCompile(`^[^/:]+:.`)
)

// trustRemoteKey follows Homebrew 6.0.22 Tap.normalize_remote (tap.rb) for
// address comparisons. Don't interpret a bare owner/repo as an address: it
// could be an old name-based trust entry rather than trust for this remote.
func trustRemoteKey(remote string) string {
	remote = strings.ToLower(strings.TrimSpace(remote))
	if strings.HasPrefix(remote, "/") || strings.HasPrefix(remote, ".") || strings.HasPrefix(remote, "~") {
		return remote // local paths, not hosts
	}
	if _, _, hasScheme := strings.Cut(remote, "://"); hasScheme {
		u, err := url.Parse(remote)
		if err != nil || u.Scheme == "" || (u.Hostname() == "" && (u.Scheme != "file" || u.Path == "")) {
			return ""
		}
	} else if !scpRemote.MatchString(remote) {
		return ""
	}

	if prefix := githubRemotePrefix.FindString(remote); prefix != "" {
		remote = "https://github.com/" + strings.TrimPrefix(remote, prefix)
	}
	// Homebrew strips these suffixes only on hosts where they don't change
	// repository identity. In particular, don't do this on self-hosted Git.
	if match := remoteHost.FindStringSubmatch(remote); len(match) > 1 {
		switch match[1] {
		case "codeberg.org", "github.com", "gitlab.com":
			remote = strings.TrimSuffix(strings.TrimRight(remote, "/"), ".git")
		}
	}
	return remote
}

func (t tapTrustInfo) withoutTrusted(packages, entries []string) []string {
	if t.CustomRemote == nil {
		return packages
	}
	// Tap#reference uses the tap name when there is no Git remote. Only an
	// explicit null with Homebrew's custom classification proves this case.
	localTap := *t.CustomRemote && string(t.Remote) == "null"
	var remote string
	if !localTap {
		var address string
		if err := json.Unmarshal(t.Remote, &address); err != nil {
			return packages
		}
		remote = trustRemoteKey(address)
		if remote == "" {
			return packages // no usable evidence of which address is current
		}
	}
	return slices.DeleteFunc(packages, func(pkg string) bool {
		if localTap || !*t.CustomRemote {
			return slices.Contains(entries, strings.ToLower(pkg))
		}
		// For custom remotes, require address-scoped trust even if Homebrew
		// still accepts a stale qualified-name entry in Trust.trusted?.
		item := strings.ToLower(strings.TrimPrefix(pkg, t.Name+"/"))
		for _, entry := range entries {
			if address, ok := strings.CutSuffix(entry, "/"+item); ok && trustRemoteKey(address) == remote {
				return true
			}
		}
		return false
	})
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
	taps, err := parseUntrustedTaps([]byte(output))
	if err != nil {
		return nil, err
	}
	if len(taps) == 0 {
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
	for _, tap := range taps {
		formulae := tap.withoutTrusted(formulaeByTap[tap.Name], trustedFormulae)
		casks := tap.withoutTrusted(casksByTap[tap.Name], trustedCasks)
		if len(formulae) == 0 && len(casks) == 0 {
			continue // no installed packages left to trust
		}
		sort.Strings(formulae)
		sort.Strings(casks)
		result = append(result, UntrustedTap{Name: tap.Name, Formulae: formulae, Casks: casks})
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
