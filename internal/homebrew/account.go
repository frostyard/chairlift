package homebrew

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// access(2)'s mode bits: brew must create files in its locks directory.
const (
	accessExecute = 0x1
	accessWrite   = 0x2
)

// OtherAccountCached reports whether the installed Homebrew belongs to
// another account and this one cannot write to it, checking at most once. It
// runs `brew --prefix`, so call it on a worker. When it cannot tell it
// reports false, and brew's own errors show.
var OtherAccountCached = sync.OnceValue(func() bool {
	prefix, err := brewPrefix()
	if err != nil {
		log.Printf("Homebrew prefix: %v", err)
		return false
	}
	return otherAccount(prefix, os.Geteuid())
})

// otherAccount reports whether uid cannot write to the locks directory of
// the Homebrew at prefix because another account owns it. brew takes a lock
// there (HOMEBREW_LOCKS) for reads too, as in `brew info`, so without it
// almost no command works. A Homebrew that several accounts may write to, by
// its group or an ACL, is not another account's here; nor is one that uid
// owns but made read-only.
func otherAccount(prefix string, uid int) bool {
	if prefix == "" {
		return false
	}
	// brew makes missing directories itself: what counts is the nearest one
	// that exists.
	denied := false
	for _, dir := range []string{"var/homebrew/locks", "var/homebrew", "var", "."} {
		path := filepath.Join(prefix, dir)
		if !denied {
			err := syscall.Access(path, accessWrite|accessExecute)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if !errors.Is(err, syscall.EACCES) {
				return false
			}
			denied = true
		}
		// A directory inside one that this account may not enter hides its
		// owner; the one above it tells.
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		return ok && int(st.Uid) != uid
	}
	return false
}
