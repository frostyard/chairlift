package problems

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// CoredumpArgs are the arguments of the user crash query: the short JSON
// list of the coredumps of the last 90 days. systemd-coredump makes each
// coredump entry readable by the user it belongs to; ChairLift still keeps
// only the entries of its own UID.
var CoredumpArgs = []string{"--json=short", "--no-pager", "--since=-90d"}

// CoredumpEntry is 1 entry of the coredumpctl list.
type CoredumpEntry struct {
	Time   time.Time
	PID    int
	UID    int
	Signal int
	Exe    string
}

// coredumpJSON is 1 object of `coredumpctl --json=short`: time is in
// microseconds since the epoch; sig and exe are absent when unknown.
type coredumpJSON struct {
	Time *int64  `json:"time"`
	PID  *int    `json:"pid"`
	UID  *int    `json:"uid"`
	Sig  *int    `json:"sig"`
	Exe  *string `json:"exe"`
}

// ParseCoredumps parses coredumpctl's JSON output: 1 JSON array of objects,
// or 1 object for each line. An object without a time or a uid is skipped.
// Empty output is an empty list.
func ParseCoredumps(data []byte) ([]CoredumpEntry, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var objects []coredumpJSON
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &objects); err != nil {
			return nil, fmt.Errorf("coredumpctl: %w", err)
		}
	} else {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		for dec.More() {
			var obj coredumpJSON
			if err := dec.Decode(&obj); err != nil {
				return nil, fmt.Errorf("coredumpctl: %w", err)
			}
			objects = append(objects, obj)
		}
	}
	entries := make([]CoredumpEntry, 0, len(objects))
	for _, obj := range objects {
		if obj.Time == nil || obj.UID == nil {
			continue
		}
		entry := CoredumpEntry{Time: time.UnixMicro(*obj.Time).UTC(), UID: *obj.UID}
		if obj.PID != nil {
			entry.PID = *obj.PID
		}
		if obj.Sig != nil {
			entry.Signal = *obj.Sig
		}
		if obj.Exe != nil {
			entry.Exe = *obj.Exe
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// RunCoredumpctl runs `bin CoredumpArgs...` and returns its standard
// output. A missing coredumpctl and "No coredumps found" (exit 1) give no
// output and no error. Output that reaches 4 MiB is an error: ChairLift
// stops reading at the cap and kills coredumpctl.
func RunCoredumpctl(ctx context.Context, bin string) ([]byte, error) {
	return runCoredumpctl(ctx, execStream, bin)
}

func runCoredumpctl(ctx context.Context, run streamFunc, bin string) ([]byte, error) {
	res := runCapped(ctx, run, bin, CoredumpArgs, maxCommandOutput)
	if errors.Is(res.err, exec.ErrNotFound) {
		return nil, nil
	}
	if res.truncated {
		return nil, fmt.Errorf("coredumpctl: output reached the cap of %d bytes", maxCommandOutput)
	}
	if res.err != nil {
		var exitErr *exec.ExitError
		if errors.As(res.err, &exitErr) && exitErr.ExitCode() == 1 && strings.Contains(res.stderr, "No coredumps found") {
			return nil, nil
		}
		return nil, fmt.Errorf("coredumpctl: %w: %s", res.err, strings.TrimSpace(res.stderr))
	}
	return res.out, nil
}

// cappedBuffer keeps at most max bytes and records that more came; it
// keeps a command's standard error. It does not embed bytes.Buffer: io.Copy
// would use the promoted ReadFrom and pass the cap.
type cappedBuffer struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.max - b.buf.Len()
	if len(p) > room {
		b.over = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *cappedBuffer) String() string { return b.buf.String() }

// signalNames maps the signal numbers of Linux to the v1 signal enum.
var signalNames = map[int]string{
	4:  "SIGILL",
	5:  "SIGTRAP",
	6:  "SIGABRT",
	7:  "SIGBUS",
	8:  "SIGFPE",
	11: "SIGSEGV",
	31: "SIGSYS",
}

// SignalName maps a signal number to the v1 signal enum; any other number
// is "other".
func SignalName(n int) string {
	if name, ok := signalNames[n]; ok {
		return name
	}
	return "other"
}

// ReportableExe returns the v1 exe value of an executable path: its
// basename, when the path is under /usr/ and the basename matches the v1
// exe pattern. Else it returns false: the crash is shown but is not
// reportable, because a path outside /usr can name the user's own files.
func ReportableExe(exePath string) (string, bool) {
	if !strings.HasPrefix(exePath, "/usr/") || path.Clean(exePath) != exePath {
		return "", false
	}
	base := path.Base(exePath)
	if !exeRe.MatchString(base) {
		return "", false
	}
	return base, true
}

// crashGroup collects the coredump entries of 1 executable path and signal.
type crashGroup struct {
	exe    string
	signal string
	times  []time.Time
}

// CrashItems groups the entries of uid into items, newest first, at most
// MaxItems. Known paths outside /usr group by basename and signal; other
// paths keep the full-path grouping used for reportable crashes.
func CrashItems(entries []CoredumpEntry, uid int, env Envelope) []Item {
	return crashItems(entries, uid, env, true)
}

func crashItems(entries []CoredumpEntry, uid int, env Envelope, groupLocal bool) []Item {
	type pathSignal struct {
		exe, signal string
		localSignal int
	}
	byPath := map[pathSignal]*crashGroup{}
	for _, e := range entries {
		if e.UID != uid {
			continue
		}
		key := pathSignal{exe: e.Exe, signal: SignalName(e.Signal)}
		if groupLocal && localCrashPath(e.Exe) {
			key.localSignal = e.Signal
		}
		g := byPath[key]
		if g == nil {
			g = &crashGroup{exe: e.Exe, signal: key.signal}
			byPath[key] = g
		}
		g.times = append(g.times, e.Time)
	}
	items := make([]Item, 0, len(byPath))
	local := map[string][]Item{}
	for key, g := range byPath {
		it := crashItem(g, env)
		if !groupLocal || !localCrashPath(g.exe) {
			items = append(items, it)
			continue
		}
		// A v1 "other" dismissal used to apply to all such signals at
		// this path. Honor it, but don't write it for new dismissals.
		if g.signal == "other" {
			it.legacyCrashID = it.ID
			it.ID = hashID("crash-", "local-path-signal", g.exe, strconv.Itoa(key.localSignal))
		}
		it.Local.CrashFolders = []string{cutText(path.Dir(g.exe), maxUnitLen)}
		it.localSignal = localSignalText(key.localSignal)
		it.Fields[1].Display = it.localSignal
		id := hashID("crash-", "local-program-signal", path.Base(g.exe), strconv.Itoa(key.localSignal))
		local[id] = append(local[id], it)
	}
	for id, members := range local {
		// Keep the membership order stable for comparisons on reload.
		sortItems(members)
		items = append(items, localCrashItem(id, members))
	}
	sortItems(items)
	if len(items) > MaxItems {
		items = items[:MaxItems]
	}
	return items
}

// Group only identifiable, clean absolute paths. No filesystem lookups:
// the executable may no longer exist.
func localCrashPath(exe string) bool {
	return path.IsAbs(exe) && path.Clean(exe) == exe && exe != "/" && exe != "/usr" && !strings.HasPrefix(exe, "/usr/")
}

func localSignalText(n int) string {
	if n == 0 {
		return "Unknown signal"
	}
	if name := unix.SignalName(unix.Signal(n)); name != "" {
		return name
	}
	return fmt.Sprintf("Signal %d", n)
}

// crashItem builds the item of 1 crash group.
func crashItem(g *crashGroup, env Envelope) Item {
	first, last := g.times[0], g.times[0]
	for _, t := range g.times {
		if t.Before(first) {
			first = t
		}
		if t.After(last) {
			last = t
		}
	}
	exeField := Field{Name: "exe", Display: cutDisplay(path.Base(g.exe))}
	if g.exe == "" {
		exeField.Display = ""
	}
	if exe, ok := ReportableExe(g.exe); ok {
		exeField.Value, exeField.Valid = exe, true
	} else {
		exeField.Reason = "not a program under /usr"
	}
	item := Item{
		ID:        hashID("crash-", g.exe, g.signal),
		Origin:    OriginUserCrash,
		Kind:      KindCrash,
		KnownKind: true,
		Fields: []Field{
			exeField,
			{Name: "signal", Display: g.signal, Value: g.signal, Valid: true},
		},
		FirstSeen: first,
		LastSeen:  last,
		Count:     len(g.times),
		Envelope:  env,
		Local:     Local{ExePath: cutText(g.exe, maxUnitLen)},
		times:     g.times,
	}
	item.Week = isoWeek(last)
	item.WeekValid = weekRe.MatchString(item.Week)
	item.Reportable = item.DetailValid() && item.WeekValid && env.Valid
	return item
}
