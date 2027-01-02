package bootc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/stageexec"
	"github.com/frostyard/chairlift/internal/varlink"
)

func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-script")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStageUpdateDryRunDoesNotConnectOrFallBack(t *testing.T) {
	SetDryRun(true)
	t.Cleanup(func() { SetDryRun(false) })
	ch := make(chan ProgressEvent, 1)
	dial := func(context.Context) (net.Conn, error) {
		t.Fatal("dry run connected")
		return nil, os.ErrNotExist
	}
	result, err := stageUpdate(context.Background(), ch, dial, func() bool {
		t.Fatal("dry run tested for fallback")
		return true
	}, func() error { t.Fatal("dry run used fallback"); return nil })
	if err != nil || len(result.Outcomes) != 0 {
		t.Errorf("dry run = %+v, %v", result, err)
	}
	if event := <-ch; event.Message != "[DRY-RUN] would call org.frostyard.SystemImage.Upgrade" {
		t.Errorf("preview = %+v", event)
	}
	if _, open := <-ch; open {
		t.Error("progress did not close after preview")
	}
}

func TestStageErrorAdapterPreservesProviderTypes(t *testing.T) {
	deadline := adaptStageError(&stageexec.Error{
		Message: "Update staging timed out",
		Err:     context.DeadlineExceeded,
	})
	var bootcErr *Error
	if !errors.As(deadline, &bootcErr) || !errors.Is(deadline, context.DeadlineExceeded) {
		t.Errorf("deadline adapter = %T %v", deadline, deadline)
	}

	missing := adaptStageError(&stageexec.NotFoundError{Message: "pkexec not found"})
	var notFound *NotFoundError
	if !errors.As(missing, &notFound) {
		t.Errorf("missing adapter = %T %v", missing, missing)
	}
}

func TestStageUpdateCallsSystemImageAndReadsProgressUntilFinal(t *testing.T) {
	if imageSocket != "/run/frostyard/org.frostyard.SystemImage" {
		t.Fatalf("system image socket = %q", imageSocket)
	}
	dir, err := os.MkdirTemp("/tmp", "cl-image-") // Unix socket paths must fit in sockaddr_un.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	orig := imageSocket
	imageSocket = path
	t.Cleanup(func() { imageSocket = orig })

	request := make(chan string, 1)
	final := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(final) })
	defer unblock()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		frame, _ := bufio.NewReader(conn).ReadString(0)
		request <- strings.TrimSuffix(frame, "\x00")
		_, _ = io.WriteString(conn, `{"continues":true,"parameters":{"step":"preparing","message":"Preparing to check for a system image update."}}`+"\x00"+
			`{"continues":true,"parameters":{"step":"future-step","message":"Working."}}`+"\x00")
		<-final
		_, _ = io.WriteString(conn, `{"continues":false,"parameters":{"outcomes":["new","unlocked"],"message":"Unlocked."}}`+"\x00")
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch := make(chan ProgressEvent)
	type answer struct {
		result StageResult
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		result, err := StageUpdate(ctx, ch)
		done <- answer{result, err}
	}()
	for _, want := range []string{"Checking for a system image update and downloading it if available. This can take several minutes.", "Working."} {
		select {
		case event := <-ch:
			if event.Type != EventMessage || event.Message != want {
				t.Errorf("progress = %+v, want %q", event, want)
			}
		case <-ctx.Done():
			t.Fatal("did not see progress before the final result")
		}
	}
	select {
	case raw := <-request:
		var got any
		want := map[string]any{"method": "org.frostyard.SystemImage.Upgrade", "more": true,
			"parameters": map[string]any{"allowInteractiveAuthentication": true}}
		if err := json.Unmarshal([]byte(raw), &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("request = %s (%v), want %v", raw, err, want)
		}
	case <-ctx.Done():
		t.Fatal("service did not get a request")
	}
	unblock()
	got := <-done
	want := StageResult{Outcomes: []string{"new", "unlocked"}, Message: "Unlocked."}
	if got.err != nil || !reflect.DeepEqual(got.result, want) {
		t.Errorf("StageUpdate = %+v, %v, want %+v", got.result, got.err, want)
	}
	if _, open := <-ch; open {
		t.Error("progress did not close at the final reply")
	}
}

func TestStageDoesNotFallBackOrRetryAfterARequest(t *testing.T) {
	const progress = `{"continues":true,"parameters":{"step":"preparing","message":"Checking."}}` + "\x00"
	for _, tc := range []struct {
		name, frames, want string
		canceled, unknown  bool
	}{
		{"busy", `{"error":"org.frostyard.SystemImage.Busy"}` + "\x00", "Another run has the system image updater in use", false, false},
		{"failed", progress + `{"error":"org.frostyard.SystemImage.Failed","parameters":{"message":"See the system journal."}}` + "\x00", "See the system journal.", false, false},
		{"denied", `{"error":"org.varlink.service.PermissionDenied"}` + "\x00", "Administrator permission was not given", true, false},
		{"no agent", `{"error":"io.systemd.InteractiveAuthenticationRequired"}` + "\x00", "No administrator password window could open", false, false},
		{"unknown method", `{"error":"org.varlink.service.MethodNotFound"}` + "\x00", "did not confirm completion", false, false},
		{"disconnect before first reply", "", "may still be running", false, true},
		{"lost after progress", progress, "may still be running", false, true},
		{"truncated", progress + `{"parameters":`, "may still be running", false, true},
		{"empty outcomes", `{"parameters":{"outcomes":[],"message":"Done."}}` + "\x00", "unreadable reply", false, true},
		{"unknown terminal outcome", `{"parameters":{"outcomes":["new","unexpected"],"message":"Done."}}` + "\x00", "unreadable reply", false, true},
		{"duplicate field", `{"parameters":{"outcomes":["unlocked"],"message":"Done.","message":"Again."}}` + "\x00", "unreadable reply", false, true},
		{"continued error", `{"continues":true,"error":"org.frostyard.SystemImage.Busy"}` + "\x00", "unreadable reply", false, true},
		{"oversized frame", strings.Repeat(" ", 64<<10) + "\x00", "unreadable reply", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dials := 0
			dial := func(context.Context) (net.Conn, error) {
				dials++
				client, server := net.Pipe()
				go func() {
					defer func() { _ = server.Close() }()
					if _, err := bufio.NewReader(server).ReadString(0); err == nil {
						_, _ = io.WriteString(server, tc.frames)
					}
				}()
				return client, nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result, err := stageUpdate(ctx, make(chan ProgressEvent, 2), dial, func() bool {
				t.Fatal("considered legacy after connecting")
				return true
			}, func() error { t.Fatal("ran legacy after connecting"); return nil })
			var service *StageServiceError
			if unknown := errors.As(err, &service) && service.Unconfirmed; unknown != tc.unknown {
				t.Errorf("unconfirmed reply = %v, want %v", unknown, tc.unknown)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, context.Canceled) != tc.canceled ||
				len(result.Outcomes) != 0 || dials != 1 {
				t.Errorf("stage = %+v, %v, dials %d, want one call and %q", result, err, dials, tc.want)
			}
		})
	}
}

func TestStageOnlyMissingSocketOnLegacyImageMayFallBack(t *testing.T) {
	for _, tc := range []struct {
		name       string
		dialErr    error
		present    string
		stager     bool
		wantLegacy bool
	}{
		{"old image", syscall.ENOENT, "", true, true},
		{"no updater", syscall.ENOENT, "", false, false},
		{"service shipped but stopped", syscall.ENOENT, "/usr/lib/systemd/system/snosi-system-image.socket", true, false},
		{"masked service", syscall.ENOENT, "/etc/systemd/system/snosi-system-image.socket", true, false},
		{"socket entry still there", syscall.ENOENT, imageSocket, true, false},
		{"stale socket", syscall.ECONNREFUSED, imageSocket, true, false},
		{"socket permission", syscall.EACCES, imageSocket, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dial := func(context.Context) (net.Conn, error) { return nil, &net.OpError{Op: "dial", Err: tc.dialErr} }
			ch := make(chan ProgressEvent, 1)
			legacyCalls := 0
			_, err := stageUpdate(context.Background(), ch, dial, func() bool {
				return legacyImage(imageSocket, func(path string) bool { return path != tc.present }, func() bool { return tc.stager })
			}, func() error {
				legacyCalls++
				close(ch)
				return nil
			})
			if tc.wantLegacy {
				if err != nil || legacyCalls != 1 || !strings.Contains((<-ch).Message, "Using the older updater") {
					t.Errorf("legacy calls = %d, error = %v", legacyCalls, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "No update was started.") || legacyCalls != 0 {
				t.Errorf("legacy calls = %d, error = %v", legacyCalls, err)
			}
			if _, open := <-ch; open {
				t.Error("progress channel not closed")
			}
		})
	}
}

func TestStageSendFailureUsesDisplayNameInTheJobAndConsole(t *testing.T) {
	var end error
	cmdlog.SetSink(func(event cmdlog.Event) {
		if event.Kind == cmdlog.KindEnd {
			end = event.Err
		}
	})
	t.Cleanup(func() { cmdlog.SetSink(nil) })

	dial := func(context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		_ = server.Close() // Fail the write, not the read of a reply.
		return client, nil
	}
	_, err := stageUpdate(context.Background(), make(chan ProgressEvent, 2), dial, func() bool {
		t.Fatal("considered legacy after connecting")
		return false
	}, func() error { t.Fatal("ran legacy after connecting"); return nil })
	serviceErr, ok := errors.AsType[*StageServiceError](err)
	if !ok {
		t.Fatalf("expected a stage service error, got %v", err)
	}
	cause, ok := errors.AsType[*varlink.CallError](serviceErr.Err)
	if !ok || cause.Phase != varlink.Send {
		t.Fatalf("did not keep the request send failure: %v", serviceErr.Err)
	}
	const want = "Snow Manager could not send the system image update request. No update was started."
	if got := err.Error(); got != want {
		t.Errorf("job error = %q, want %q", got, want)
	}
	if end != err {
		t.Errorf("console end error = %v, want the job error %v", end, err)
	}
}
