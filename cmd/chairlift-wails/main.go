//go:build linux && cgo && wails_candidate

// The private Wails candidate serves the embedded ChairLift mode probe.
package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/frostui/suite/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed _web/dist
var webBundle embed.FS

const suiteModule int = "github.com/frostyard/frostui/suite"

func main() {
	args := os.Args[1:]
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		fmt.Println("Usage: chairlift-wails-candidate [--first-run] [--dry-run]")
		return
	}
	if err := run(launchmode.ParseArgs(args)); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(options launchmode.Options) error {
	assets, err := fs.Sub(webBundle, "_web/dist")
	if err != nil {
		return err
	}
	webPin, err := fs.ReadFile(assets, "suite-version.txt")
	if err != nil {
		return err
	}
	goPin, err := suiteVersion()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(webPin)) != strings.TrimPrefix(goPin, "v") {
		return fmt.Errorf("FrostUI suite pins differ: Go %s, web %s", goPin, webPin)
	}
	mode, title := "main", "ChairLift"
	if options.FirstRun {
		mode, title = "first-run", "ChairLift First Run"
	}
	query := url.Values{"mode": {mode}, "go": {goPin}}
	host, err := desktop.New(desktop.Options{
		ID: options.ID(), Name: title,
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Roles:  []desktop.Role{{Name: mode, Title: title, Path: "/?" + query.Encode(), Width: 640, Height: 420}},
	})
	if err != nil {
		return err
	}
	if _, err := host.Open(mode, "", nil); err != nil {
		return err
	}
	log.Printf("candidate mode=%s app_id=%s dry_run=%t suite_go=%s suite_web=%s", mode, options.ID(), options.DryRun, goPin, webPin)
	return host.App().Run()
}

func suiteVersion() (string, error) {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == suiteModule && dep.Replace == nil && dep.Version != "" {
				return dep.Version, nil
			}
		}
	}
	return "", errors.New("FrostUI suite version missing from the candidate's build information")
}
