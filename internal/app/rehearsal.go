package app

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// rehearsalCache keeps MyGo's embedded-font files and other GUI caches
// out of the user's normal cache. Leave HOME and the config, data and state
// directories alone so the window can still read the user's settings.
func rehearsalCache() (cleanup func() error, err error) {
	dir, err := os.MkdirTemp("", "chairlift-rehearsal-*")
	if err != nil {
		return nil, fmt.Errorf("create temporary rehearsal cache: %w", err)
	}
	old, set := os.LookupEnv("XDG_CACHE_HOME")
	if err := os.Setenv("XDG_CACHE_HOME", dir); err != nil {
		return nil, errors.Join(err, os.RemoveAll(dir))
	}
	// MyGo opens crash.log at startup, but does not create an overridden
	// logs directory. With no directory there, crashes just go to stderr.
	mygo.App.SetPath(mygo.PathLogs, filepath.Join(dir, "no-logs"))
	return func() error {
		mygo.App.SetPath(mygo.PathLogs, "")
		var err error
		if set {
			err = os.Setenv("XDG_CACHE_HOME", old)
		} else {
			err = os.Unsetenv("XDG_CACHE_HOME")
		}
		return errors.Join(err, os.RemoveAll(dir))
	}, nil
}

func cleanRehearsalCache(cleanup func() error) {
	if err := cleanup(); err != nil {
		log.Printf("app: could not clean the temporary rehearsal cache: %v", err)
	}
}
