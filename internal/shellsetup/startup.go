package shellsetup

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const maxStartup = 256 << 10

var errChanged = errors.New("the shell file changed; review it before trying again")
var errPath = errors.New("this path isn't an ordinary directory inside your home")

// Pin each directory before descending. Resolve the home itself (Snow's
// /home can be a system symlink), but never follow a user-controlled directory
// symlink under it. A confirmed path outside home is copy-only.
func (s Setup) openDir(path string, create bool) (*os.File, error) {
	return s.openDirChecked(path, create, 0022)
}

// Lodge's read-only probe accepts group-writable directories, but retains the
// ownership check and rejects world-writable directories and directory links
// below home.
func (s Setup) openLodgeDir(path string) (*os.File, error) {
	return s.openDirChecked(path, false, 0002)
}

func (s Setup) openDirChecked(path string, create bool, rejectedMode uint32) (*os.File, error) {
	rel, err := filepath.Rel(s.home, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, errPath
	}
	home, err := filepath.EvalSymlinks(s.home)
	if err != nil {
		return nil, err
	}
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open(home, flags, 0)
	if err != nil {
		return nil, err
	}
	if rel != "." {
		for dir := range strings.SplitSeq(rel, string(os.PathSeparator)) {
			next, openErr := unix.Openat(fd, dir, flags, 0)
			if errors.Is(openErr, fs.ErrNotExist) && create {
				if e := unix.Mkdirat(fd, dir, 0700); e == nil || errors.Is(e, fs.ErrExist) {
					next, openErr = unix.Openat(fd, dir, flags, 0)
				} else {
					openErr = e
				}
			}
			_ = unix.Close(fd)
			if openErr != nil {
				return nil, openErr
			}
			fd = next
		}
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || int(st.Uid) != os.Geteuid() || st.Mode&rejectedMode != 0 {
		_ = unix.Close(fd)
		return nil, errPath
	}
	return os.NewFile(uintptr(fd), path), nil
}

// HasLodgeSetup reads only the existence and type of Lodge's fixed marker,
// never its contents. The directory walk pins each directory without following
// links; the nonblocking, no-follow open rejects unreadable files and links,
// and fstat accepts only an ordinary file without reading its contents.
func (s Setup) HasLodgeSetup() bool {
	if s.home == "" || os.Geteuid() == 0 {
		return false
	}
	path := s.lodgeMarker()
	dir, err := s.openLodgeDir(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	fd, err := unix.Openat(int(dir.Fd()), filepath.Base(path), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(fd) }()
	var st unix.Stat_t
	return unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFREG
}

type fileStamp struct {
	exists     bool
	dev, inode uint64
	mode, gid  uint32
	change     unix.Timespec
	digest     [sha256.Size]byte
}

func (s Setup) readStartup(path string) ([]byte, fileStamp, string) {
	dir, err := s.openDir(filepath.Dir(path), false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fileStamp{}, ""
	}
	if err != nil {
		return nil, fileStamp{}, "This folder can't be safely edited."
	}
	defer func() { _ = dir.Close() }()
	return readAt(int(dir.Fd()), filepath.Base(path))
}

// readCopyOnlyStartup is strictly for status and conflict hints. Pin the
// resolved inode without opening it for I/O, reject non-regular files, then
// read that same file in a bounded pass. No writer ever gets this handle or
// a stamp from this fallback, even when a symlink resolves to a writable file.
func readCopyOnlyStartup(path string) ([]byte, bool) {
	pinned, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	defer func() { _ = unix.Close(pinned) }()
	var st unix.Stat_t
	if err := unix.Fstat(pinned, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size > maxStartup {
		return nil, false
	}
	resolved := "/proc/self/fd/" + strconv.Itoa(pinned)
	fd, err := unix.Open(resolved, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), resolved)
	defer func() { _ = f.Close() }()
	body, ok := readStartupBody(f)
	var after unix.Stat_t
	if !ok || unix.Fstat(fd, &after) != nil || st.Ctim != after.Ctim {
		return nil, false
	}
	return body, true
}

func readStartupBody(f *os.File) ([]byte, bool) {
	body, err := io.ReadAll(io.LimitReader(f, maxStartup+1))
	return body, err == nil && len(body) <= maxStartup && bytes.IndexByte(body, 0) < 0
}

func readAt(dir int, name string) ([]byte, fileStamp, string) {
	var st unix.Stat_t
	err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fileStamp{}, ""
	}
	if err != nil {
		return nil, fileStamp{}, "This shell file can't be read safely."
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return nil, fileStamp{}, "This shell file is a link."
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || int(st.Uid) != os.Geteuid() || st.Nlink != 1 || st.Size > maxStartup || (st.Mode&07022 != 0 || st.Mode&0200 == 0) {
		return nil, fileStamp{}, "This shell file can't be safely replaced."
	}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fileStamp{}, "This shell file can't be read safely."
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	var actual unix.Stat_t
	if err := unix.Fstat(fd, &actual); err != nil || st.Ino != actual.Ino || st.Dev != actual.Dev || st.Ctim != actual.Ctim {
		return nil, fileStamp{}, "This shell file changed while it was being read."
	}
	// Replacing a file with extended attributes (including ACLs) would lose
	// metadata. Leave these and immutable/otherwise unwritable files alone.
	n, attrErr := unix.Flistxattr(fd, nil)
	if n > 0 || attrErr != nil && !errors.Is(attrErr, unix.ENOTSUP) {
		return nil, fileStamp{}, "This shell file has settings that can't be preserved."
	}
	body, ok := readStartupBody(f)
	if !ok {
		return nil, fileStamp{}, "This shell file can't be safely edited."
	}
	if err := unix.Fstat(fd, &actual); err != nil || st.Ctim != actual.Ctim {
		return nil, fileStamp{}, "This shell file changed while it was being read."
	}
	return body, fileStamp{true, st.Dev, st.Ino, st.Mode & 0777, st.Gid, st.Ctim, sha256.Sum256(body)}, ""
}

// hasMarkerLine recognises an active Snow setup line by its suffix, allowing
// indentation and trailing spaces or tabs. Commented-out lines do not load.
func hasMarkerLine(data []byte) bool {
	for row := range bytes.Lines(data) {
		row = bytes.TrimSuffix(row, []byte("\n"))
		row = bytes.TrimSuffix(row, []byte("\r"))
		row = bytes.TrimRight(row, " \t")
		if bytes.HasPrefix(bytes.TrimLeft(row, " \t"), []byte("#")) {
			continue
		}
		if bytes.HasSuffix(row, []byte(marker)) {
			return true
		}
	}
	return false
}

// loaderOffset returns the first exact complete line's byte offset and count.
// No whitespace trimming: a person's changed line is not ours to remove.
func loaderOffset(data []byte, line string) (bool, int) {
	found := false
	off := 0
	for row := range bytes.Lines(data) {
		if bytes.Equal(bytes.TrimSuffix(row, []byte("\n")), []byte(line)) {
			if found {
				return true, -1
			}
			found = true
		}
		if !found {
			off += len(row)
		}
	}
	return found, off
}

func (s Setup) editBlock(sh Shell, body []byte, loader string) string {
	// Do not execute a manager or parse shell programs. Symlinks are handled
	// by readAt; look for common managers' state and explicit file markers.
	for _, p := range []string{
		filepath.Join(s.config, "chezmoi"), filepath.Join(s.data, "chezmoi"),
		filepath.Join(s.config, "yadm"), filepath.Join(s.data, "yadm"),
		filepath.Join(s.config, "home-manager"), filepath.Join(s.config, "dotbot"),
		filepath.Join(s.home, ".rcrc"), filepath.Join(s.home, ".cfg"),
		filepath.Join(s.home, ".chezmoi.toml"), filepath.Join(s.home, ".chezmoi.yaml"),
		filepath.Join(s.home, ".yadm"), filepath.Join(s.home, ".homesick"),
		filepath.Join(s.home, ".homeshick"), filepath.Join(s.home, ".dotfiles"),
		filepath.Join(s.home, ".git"),
	} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			return "These dotfiles may be managed."
		}
	}
	for row := range strings.Lines(strings.ToLower(string(body))) {
		if !strings.HasPrefix(strings.TrimSpace(row), "#") {
			continue
		}
		for _, hint := range []string{"chezmoi", "yadm", "home manager", "home-manager", "homeshick", "dotbot", "managed by", "generated by", "do not edit"} {
			if strings.Contains(row, hint) {
				return "This shell file may be managed."
			}
		}
	}
	if sh == Zsh && s.zdot == s.home {
		// A terminal may set ZDOTDIR from zshenv rather than passing it
		// through the desktop environment. Err toward copying in this case.
		zshenv, _, why := s.readStartup(filepath.Join(s.home, ".zshenv"))
		if why != "" || bytes.Contains(zshenv, []byte("ZDOTDIR")) {
			return "Zsh may use a different startup folder."
		}
	}
	if bytes.Contains(body, []byte("\r")) {
		return "This shell file uses a different line ending."
	}
	valid, offset := loaderOffset(body, loader)
	allowedMarkers := 0
	if valid {
		allowedMarkers = 1
	}
	if offset == -1 || bytes.Count(body, []byte(marker)) > allowedMarkers ||
		!valid && bytes.Contains(body, []byte(assetPath+"/")) {
		return "There is already a different Snow setup line here."
	}
	if !valid && len(body) != 0 && (body[len(body)-1] != '\n' || bytes.HasSuffix(body, []byte("\\\n"))) {
		return "Add the line by hand at the end of this file."
	}
	return ""
}

// ChangeLoader applies precisely the previewed edit. It refuses if the target
// or safety decision has changed. Enabling a link never calls this function.
func (s Setup) ChangeLoader(preview State, add bool) error {
	return s.changeLoader(preview, add, nil)
}

// AddLoaderWithChoices checks the startup-file preview before saving choices,
// and does not add the line if preparing those choices fails.
func (s Setup) AddLoaderWithChoices(preview State, prepare func() error) error {
	return s.changeLoader(preview, true, prepare)
}

func (s Setup) changeLoader(preview State, add bool, prepare func() error) error {
	st := s.Inspect(preview.Shell)
	if add && st.HasLodgeSetup {
		return ErrLodge
	}
	if !st.Available || st.CopyOnly != "" || preview.CopyOnly != "" || !preview.Available ||
		st.Path != preview.Path || st.Line != preview.Line || st.stamp != preview.stamp || st.HasLine != preview.HasLine ||
		st.HasLodgeSetup != preview.HasLodgeSetup {
		return errChanged
	}
	if st.HasLine == add {
		return nil
	}
	dir, err := s.openDir(filepath.Dir(st.Path), add)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	fd, name := int(dir.Fd()), filepath.Base(st.Path)
	// Serialize this app's edits. Editors don't take this lock; the inode,
	// metadata and bytes are checked again before the atomic replacement.
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errChanged
	}
	data, stamp, why := readAt(fd, name)
	if why != "" || stamp != st.stamp {
		return errChanged
	}
	if add {
		if prepare != nil {
			if err := prepare(); err != nil {
				return err
			}
		}
		data = append(data, st.Line...)
		data = append(data, '\n')
	} else {
		ok, start := loaderOffset(data, st.Line)
		if !ok || start < 0 {
			return errChanged
		}
		end := start + len(st.Line)
		if end < len(data) && data[end] == '\n' {
			end++
		}
		data = append(data[:start], data[end:]...)
	}
	return replaceAt(fd, name, data, stamp)
}

func replaceAt(dir int, name string, data []byte, stamp fileStamp) error {
	tmp := ".snow-shell-" + rand.Text()
	fd, err := unix.Openat(dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Unlinkat(dir, tmp, 0) }()
	f := os.NewFile(uintptr(fd), tmp)
	defer func() { _ = f.Close() }()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if stamp.exists {
		if err := unix.Fchown(fd, -1, int(stamp.gid)); err != nil {
			return err
		}
		if err := f.Chmod(os.FileMode(stamp.mode)); err != nil {
			return err
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_, current, why := readAt(dir, name)
	if why != "" || current != stamp {
		return errChanged
	}
	if stamp.exists {
		return unix.Renameat(dir, tmp, dir, name)
	}
	return unix.Renameat2(dir, tmp, dir, name, unix.RENAME_NOREPLACE)
}
