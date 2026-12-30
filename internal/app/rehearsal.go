package app

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

const cacheHomeKey = "XDG_CACHE_HOME"

// rehearsalCache keeps MyGo's embedded-font files and other GUI caches
// out of the user's normal cache. Leave HOME and the config, data and state
// directories alone so the window can still read the user's settings.
func rehearsalCache() (launch *rehearsalLaunch, cleanup func() error, err error) {
	dir, err := os.MkdirTemp("", "chairlift-rehearsal-*")
	if err != nil {
		return nil, nil, fmt.Errorf("create temporary rehearsal cache: %w", err)
	}
	old, set := os.LookupEnv(cacheHomeKey)
	if err := os.Setenv(cacheHomeKey, dir); err != nil {
		return nil, nil, errors.Join(err, os.RemoveAll(dir))
	}
	// MyGo opens crash.log at startup, but does not create an overridden
	// logs directory. With no directory there, crashes just go to stderr.
	mygo.App.SetPath(mygo.PathLogs, filepath.Join(dir, "no-logs"))
	return &rehearsalLaunch{cacheHome: old, cacheSet: set}, func() error {
		mygo.App.SetPath(mygo.PathLogs, "")
		var err error
		if set {
			err = os.Setenv(cacheHomeKey, old)
		} else {
			err = os.Unsetenv(cacheHomeKey)
		}
		return errors.Join(err, os.RemoveAll(dir))
	}, nil
}

func cleanRehearsalCache(cleanup func() error) {
	if err := cleanup(); err != nil {
		log.Printf("app: could not clean the temporary rehearsal cache: %v", err)
	}
}
