package cmdlog

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

type recorder struct {
	mu     sync.Mutex
	events []Event
}

func (r *recorder) sink(e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recorder) lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		if e.Kind == KindLine {
			out = append(out, e.Text)
		}
	}
	return out
}

func TestWithoutSinkEverythingIsANoOp(t *testing.T) {
	SetSink(nil)
	r := Start("brew", "list")
	if r != nil {
		t.Fatalf("Start without a sink = %v, want nil", r)
	}
	var buf bytes.Buffer
	if w := r.Stdout(&buf); w != &buf {
		t.Fatalf("nil Run Stdout did not return the writer itself")
	}
	r.Line("ignored")
	r.End(nil)
	DryRun("brew", "upgrade")
	if c := Call("org.frostyard.Updex.UpdateFeatures"); c != nil {
		t.Fatalf("Call without a sink = %v, want nil", c)
	}
	if l := Launch("org.gnome.Software"); l != nil {
		t.Fatalf("Launch without a sink = %v, want nil", l)
	}
}

func TestRunReportsStartLinesAndEnd(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })

	r := Start("flatpak", "update", "org.example.App")
	var out, errBuf bytes.Buffer
	stdout := r.Stdout(&out)
	stderr := r.Stderr(&errBuf)
	_, _ = stdout.Write([]byte("Updating org.example.App\nDown"))
	_, _ = stdout.Write([]byte("loading 3 MB\r\n\n   \n"))
	_, _ = stderr.Write([]byte("warning: partial"))
	failure := errors.New("exit 1")
	r.End(failure)
	r.End(nil) // the second End is ignored

	if out.String() != "Updating org.example.App\nDownloading 3 MB\r\n\n   \n" {
		t.Errorf("stdout was not passed through unchanged: %q", out.String())
	}
	if errBuf.String() != "warning: partial" {
		t.Errorf("stderr was not passed through unchanged: %q", errBuf.String())
	}
	want := []string{"Updating org.example.App", "Downloading 3 MB", "warning: partial"}
	if got := rec.lines(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines = %q, want %q", got, want)
	}
	first, last := rec.events[0], rec.events[len(rec.events)-1]
	if first.Kind != KindStart || strings.Join(first.Argv, " ") != "flatpak update org.example.App" {
		t.Errorf("first event = %+v, want the start with the argv", first)
	}
	if last.Kind != KindEnd || !errors.Is(last.Err, failure) {
		t.Errorf("last event = %+v, want the end with the error", last)
	}
	ends := 0
	for _, e := range rec.events {
		if e.ID != first.ID {
			t.Errorf("event %+v has another command's ID", e)
		}
		if e.Kind == KindEnd {
			ends++
		}
	}
	if ends != 1 {
		t.Errorf("got %d end events, want 1", ends)
	}
}

func TestLongLinesAreClipped(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })

	r := Start("brew", "info")
	w := r.Stdout(nil)
	_, _ = w.Write([]byte(strings.Repeat("é", MaxLine))) // 2 bytes a rune, no newline
	r.End(nil)
	for _, line := range rec.lines() {
		if len(line) > MaxLine {
			t.Errorf("line of %d bytes exceeds MaxLine", len(line))
		}
		if !strings.HasSuffix(line, "…") && len(line) == MaxLine {
			t.Errorf("clipped line does not end with an ellipsis")
		}
	}
	if len(rec.lines()) == 0 {
		t.Fatal("no line reported")
	}
}

func TestDryRunReportsTheCommand(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })

	DryRun("pkexec", "/usr/bin/chairlift-updex-helper", "enable-feature", "demo")
	if len(rec.events) != 1 || rec.events[0].Kind != KindDryRun {
		t.Fatalf("events = %+v, want one dry-run event", rec.events)
	}
	if got := strings.Join(rec.events[0].Argv, " "); got != "pkexec /usr/bin/chairlift-updex-helper enable-feature demo" {
		t.Errorf("argv = %q", got)
	}
}

// TestLaunchReportsAnInProcessLaunch: a desktop launch is no command, so
// its start carries the desktop file ID alone and both events are marked
// Launch, while Start's events are not.
func TestLaunchReportsAnInProcessLaunch(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })

	failure := errors.New("not found")
	Launch("org.gnome.Software").End(failure)
	Start("flatpak", "list").End(nil)
	if len(rec.events) != 4 {
		t.Fatalf("events = %+v, want two starts and two ends", rec.events)
	}
	start, end := rec.events[0], rec.events[1]
	if start.Kind != KindStart || !start.Launch || strings.Join(start.Argv, "|") != "org.gnome.Software" {
		t.Errorf("launch start = %+v, want the desktop file ID marked Launch", start)
	}
	if end.Kind != KindEnd || !end.Launch || end.ID != start.ID || !errors.Is(end.Err, failure) {
		t.Errorf("launch end = %+v, want its error marked Launch", end)
	}
	for _, e := range rec.events[2:] {
		if e.Launch {
			t.Errorf("a command's event is marked Launch: %+v", e)
		}
	}
}

// TestCallReportsAServiceCall: a call to a system service is no command, so
// its events carry the method alone and are marked Call, in dry run too.
func TestCallReportsAServiceCall(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })

	const method = "org.frostyard.Updex.UpdateFeatures"
	failure := errors.New("refused")
	Call(method).End(failure)
	DryRunCall(method)
	Start("flatpak", "list").End(nil)
	if len(rec.events) != 5 {
		t.Fatalf("events = %+v, want a start and an end, a dry run, a start and an end", rec.events)
	}
	start, end, dry := rec.events[0], rec.events[1], rec.events[2]
	if start.Kind != KindStart || !start.Call || start.Launch || strings.Join(start.Argv, "|") != method {
		t.Errorf("call start = %+v, want the method marked Call", start)
	}
	if end.Kind != KindEnd || !end.Call || end.ID != start.ID || !errors.Is(end.Err, failure) {
		t.Errorf("call end = %+v, want its error marked Call", end)
	}
	if dry.Kind != KindDryRun || !dry.Call || strings.Join(dry.Argv, "|") != method {
		t.Errorf("dry run = %+v, want the method marked Call", dry)
	}
	for _, e := range rec.events[3:] {
		if e.Call {
			t.Errorf("a command's event is marked Call: %+v", e)
		}
	}
}

// TestWriteCountsAndEndFlushOrder: a successful Write returns the full
// number of bytes it was given (bytes, not runes: the stderr payload is
// multi-byte; not the pending buffer or the leftover after delimiters: each
// payload carries a complete line and an unterminated tail) and no error,
// only complete lines arrive before End, and End then flushes the stdout
// tail before the stderr tail and emits exactly one end for the run.
func TestWriteCountsAndEndFlushOrder(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })

	r := Start("test", "counts")
	var out, errBuf bytes.Buffer
	stdout := r.Stdout(&out)
	stderr := r.Stderr(&errBuf)

	// stderr is written first, so the stdout-before-stderr tail flush at
	// End cannot be an accident of the write order.
	stderrPayload := []byte("err first\r\nerr tail é") // 22 bytes, 21 runes
	if n, err := stderr.Write(stderrPayload); n != len(stderrPayload) || err != nil {
		t.Fatalf("stderr Write = (%d, %v), want (%d, nil)", n, err, len(stderrPayload))
	}
	stdoutPayload := []byte("out first\nout tail")
	if n, err := stdout.Write(stdoutPayload); n != len(stdoutPayload) || err != nil {
		t.Fatalf("stdout Write = (%d, %v), want (%d, nil)", n, err, len(stdoutPayload))
	}
	if out.String() != string(stdoutPayload) || errBuf.String() != string(stderrPayload) {
		t.Errorf("downstreams = (%q, %q), want the payloads unchanged", out.String(), errBuf.String())
	}
	// Before End only the two complete lines have arrived, stderr first,
	// each with the run's ID; both tails are still pending.
	rec.mu.Lock()
	got := rec.events
	if len(got) != 3 || got[0].Kind != KindStart ||
		got[1].Kind != KindLine || got[1].Stream != Stderr || got[1].Text != "err first" ||
		got[2].Kind != KindLine || got[2].Stream != Stdout || got[2].Text != "out first" {
		rec.mu.Unlock()
		t.Fatalf("events before End = %+v, want start, then %q and %q lines",
			got, "err first", "out first")
	}
	for _, e := range got {
		if e.ID != r.id {
			t.Errorf("event %+v has another command's ID", e)
		}
	}
	rec.mu.Unlock()

	r.End(nil)
	r.End(nil) // the second End is ignored

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.events) != 6 {
		t.Fatalf("events = %+v, want start, two lines, stdout tail, stderr tail, one end", rec.events)
	}
	want := []struct {
		kind   Kind
		stream Stream
		text   string
	}{
		{KindStart, Stdout, ""},
		{KindLine, Stderr, "err first"},
		{KindLine, Stdout, "out first"},
		{KindLine, Stdout, "out tail"},
		{KindLine, Stderr, "err tail é"},
		{KindEnd, Stdout, ""},
	}
	for i, e := range rec.events {
		if e.ID != r.id {
			t.Errorf("event %d has ID %d, want the run's ID %d", i, e.ID, r.id)
		}
		if e.Kind != want[i].kind {
			t.Fatalf("event %d kind = %d, want %d: %+v", i, e.Kind, want[i].kind, rec.events)
		}
		switch e.Kind {
		case KindLine:
			if e.Stream != want[i].stream || e.Text != want[i].text {
				t.Errorf("event %d = (stream %d, %q), want (stream %d, %q)",
					i, e.Stream, e.Text, want[i].stream, want[i].text)
			}
		case KindEnd:
			if e.Err != nil {
				t.Errorf("end Err = %v, want nil", e.Err)
			}
		}
	}
}

// TestLineWriterEmitsOnlyPastMaxLine pins the strict threshold: a buffer of
// MaxLine bytes is a line exactly as written, and MaxLine+1 bytes are reported
// clipped before End, with no partial line then repeated by the flush.
func TestLineWriterEmitsOnlyPastMaxLine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		size  int
		early bool
	}{
		{"one under MaxLine", MaxLine - 1, false},
		{"exactly MaxLine", MaxLine, false},
		{"one past MaxLine", MaxLine + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			SetSink(rec.sink)
			t.Cleanup(func() { SetSink(nil) })
			r := Start("test")
			w := r.Stdout(nil)
			text := strings.Repeat("a", tc.size)
			if _, err := w.Write([]byte(text)); err != nil {
				t.Fatal(err)
			}
			if got := rec.lines(); tc.early != (len(got) == 1) {
				t.Fatalf("after Write, lines = %q, want early=%v", got, tc.early)
			}
			r.End(nil)
			want := text
			if tc.early {
				want = strings.Repeat("a", MaxLine-len("…")) + "…"
			}
			if got := rec.lines(); len(got) != 1 || got[0] != want {
				t.Fatalf("lines = %q, want exactly %q", got, want)
			}
		})
	}
}

// TestLineWriterClipsOnARuneBoundary makes the clip's cut land inside a
// multi-byte rune: the reported line stays valid UTF-8 and ends with the
// ellipsis.
func TestLineWriterClipsOnARuneBoundary(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })
	r := Start("test")
	w := r.Stdout(nil)
	text := strings.Repeat("a", MaxLine-4) + "é" + "aaa" // one rune straddles the cut
	if _, err := w.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	r.End(nil)
	got := rec.lines()
	if len(got) != 1 {
		t.Fatalf("lines = %q, want one", got)
	}
	if !utf8.ValidString(got[0]) || !strings.HasSuffix(got[0], "…") || len(got[0]) > MaxLine {
		t.Fatalf("clipped line is not valid UTF-8 ending in an ellipsis within MaxLine: %q (%d bytes)", got[0], len(got[0]))
	}
	if want := strings.Repeat("a", MaxLine-4) + "…"; got[0] != want {
		t.Fatalf("clipped line = %q, want the rune boundary %q", got[0], want)
	}
}

// TestLineWriterDrainsBeforeFreshInput: an oversized write reports its line,
// and the next write starts a new line rather than continuing the old one.
func TestLineWriterDrainsBeforeFreshInput(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })
	r := Start("test")
	w := r.Stdout(nil)
	if _, err := w.Write([]byte(strings.Repeat("a", MaxLine+1))); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("tail\n")); err != nil {
		t.Fatal(err)
	}
	r.End(nil)
	got := rec.lines()
	if len(got) != 2 || got[0] != strings.Repeat("a", MaxLine-len("…"))+"…" || got[1] != "tail" {
		t.Fatalf("lines = %q, want the clipped line then %q", got, "tail")
	}
}

// TestLineWriterResetsAfterAnOversizedLine: the flush at End has nothing left
// from the line Write already reported, so it is neither repeated nor cut.
func TestLineWriterResetsAfterAnOversizedLine(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })
	r := Start("test")
	if _, err := r.Stdout(nil).Write([]byte(strings.Repeat("a", MaxLine+1))); err != nil {
		t.Fatal(err)
	}
	r.End(nil)
	if got := rec.lines(); len(got) != 1 {
		t.Fatalf("lines = %q, want the one line Write reported", got)
	}
}

// TestLineWritersKeepTheirStream: the delimiters \r, \n and \r\n end a line,
// and each writer's lines carry its own stream and the run's ID.
func TestLineWritersKeepTheirStream(t *testing.T) {
	rec := &recorder{}
	SetSink(rec.sink)
	t.Cleanup(func() { SetSink(nil) })
	r := Start("test")
	if _, err := r.Stdout(nil).Write([]byte("out-a\rout-b\nout-c\r\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stderr(nil).Write([]byte("err")); err != nil {
		t.Fatal(err)
	}
	r.End(nil)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var out, errOut []string
	for _, e := range rec.events {
		if e.Kind != KindLine {
			continue
		}
		if e.ID != r.id {
			t.Errorf("line %q has another command's ID %d, want %d", e.Text, e.ID, r.id)
		}
		switch e.Stream {
		case Stdout:
			out = append(out, e.Text)
		case Stderr:
			errOut = append(errOut, e.Text)
		}
	}
	if strings.Join(out, "|") != "out-a|out-b|out-c" {
		t.Errorf("stdout lines = %q", out)
	}
	if strings.Join(errOut, "|") != "err" {
		t.Errorf("stderr lines = %q", errOut)
	}
}
