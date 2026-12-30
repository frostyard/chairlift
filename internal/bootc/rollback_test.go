package bootc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

var (
	rollbackTestTarget = "sha256:" + strings.Repeat("a", 64)
	rollbackTestStaged = "sha256:" + strings.Repeat("b", 64)
)

const rollbackChanged = `{"parameters":{"rollbackQueued":true,"changed":true,"discardedStagedUpdate":false}}`

func TestRollBackSendsOneExplicitSelection(t *testing.T) {
	for _, tc := range []struct {
		name, staged, reply string
		want                error
	}{
		{name: "no stage", reply: rollbackChanged + "\x00"},
		{name: "with agreed stage", staged: rollbackTestStaged, reply: rollbackChanged + "\x00"},
		{name: "lost answer", want: ErrRollbackUnknown},
		{name: "truncated answer", reply: rollbackChanged, want: ErrRollbackUnknown},
		{name: "over the message limit", reply: strings.Repeat(" ", 64<<10) + rollbackChanged + "\x00", want: ErrRollbackUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			request := make(chan string, 1)
			calls := 0
			result, err := rollBack(ctx, func(context.Context) (net.Conn, error) {
				calls++
				client, server := net.Pipe()
				go func() {
					defer func() { _ = server.Close() }()
					frame, err := bufio.NewReader(server).ReadString(0)
					if err == nil {
						request <- strings.TrimSuffix(frame, "\x00")
						// The client can close before taking an over-limit frame.
						_, _ = io.WriteString(server, tc.reply)
					}
				}()
				return client, nil
			}, rollbackTestTarget, tc.staged)
			if calls != 1 || !errors.Is(err, tc.want) || result.Changed != (tc.want == nil) {
				t.Fatalf("result = %+v, %v (%d calls), want error %v from one call", result, err, calls, tc.want)
			}
			parameters := map[string]any{"targetDigest": rollbackTestTarget, "allowInteractiveAuthentication": true}
			if tc.staged != "" {
				parameters["expectedStagedDigest"] = tc.staged
			}
			want := map[string]any{"method": "org.frostyard.SystemImage.RollBack", "parameters": parameters}
			select {
			case frame := <-request:
				var got map[string]any
				if err := json.Unmarshal([]byte(frame), &got); err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("request = %s, want %#v", frame, want)
				}
			case <-ctx.Done():
				t.Fatal("no request received")
			}
		})
	}
}

func TestRollBackNeverSendsInvalidDigests(t *testing.T) {
	for _, tc := range []struct{ target, staged string }{
		{target: "", staged: rollbackTestStaged},
		{target: "sha256:a", staged: ""},
		{target: rollbackTestTarget, staged: strings.ToUpper(rollbackTestStaged)},
	} {
		_, err := rollBack(context.Background(), func(context.Context) (net.Conn, error) {
			t.Fatal("dialed with a bad digest")
			return nil, errors.New("unexpected dial")
		}, tc.target, tc.staged)
		if !errors.Is(err, ErrRollbackStateChange) {
			t.Errorf("invalid digest error = %v", err)
		}
	}
}

func TestRollbackReplyRequiresFinalConsistentBooleans(t *testing.T) {
	for _, tc := range []struct {
		name, frame string
		err         error
		changed     bool
	}{
		{name: "selected", frame: rollbackChanged, changed: true},
		{name: "already selected", frame: `{"parameters":{"rollbackQueued":true,"changed":false,"discardedStagedUpdate":false}}`},
		{name: "discard confirmed", frame: `{"parameters":{"rollbackQueued":true,"changed":true,"discardedStagedUpdate":true}}`, changed: true},
		{name: "not queued", frame: `{"parameters":{"rollbackQueued":false,"changed":true,"discardedStagedUpdate":false}}`, err: ErrRollbackUnknown},
		{name: "discard without changing selection", frame: `{"parameters":{"rollbackQueued":true,"changed":false,"discardedStagedUpdate":true}}`, err: ErrRollbackUnknown},
		{name: "missing changed", frame: `{"parameters":{"rollbackQueued":true,"discardedStagedUpdate":false}}`, err: ErrRollbackUnknown},
		{name: "missing discarded", frame: `{"parameters":{"rollbackQueued":true,"changed":true}}`, err: ErrRollbackUnknown},
		{name: "null", frame: `{"parameters":{"rollbackQueued":true,"changed":null,"discardedStagedUpdate":false}}`, err: ErrRollbackUnknown},
		{name: "duplicate", frame: `{"parameters":{"rollbackQueued":false,"rollbackQueued":true,"changed":true,"discardedStagedUpdate":false}}`, err: ErrRollbackUnknown},
		{name: "not final", frame: `{"continues":true,"parameters":{"rollbackQueued":true,"changed":true,"discardedStagedUpdate":false}}`, err: ErrRollbackUnknown},
		{name: "service cannot confirm", frame: `{"error":"org.frostyard.SystemImage.Failed"}`, err: ErrRollbackUnknown},
		{name: "not authorized", frame: `{"error":"org.varlink.service.PermissionDenied","parameters":{}}`, err: ErrRollbackDenied},
		{name: "stage changed during authorization", frame: `{"error":"org.frostyard.SystemImage.StateChanged"}`, err: ErrRollbackStateChange},
		{name: "another change holds the lock", frame: `{"error":"org.frostyard.SystemImage.Busy"}`, err: ErrRollbackBusy},
		{name: "older server", frame: `{"error":"org.varlink.service.MethodNotFound"}`, err: ErrRollbackUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := rollbackReply([]byte(tc.frame), true)
			if !errors.Is(err, tc.err) || res.Changed != tc.changed {
				t.Errorf("got %+v, %v, want changed=%v, error %v", res, err, tc.changed, tc.err)
			}
		})
	}
	if _, err := rollbackReply([]byte(`{"parameters":{"rollbackQueued":true,"changed":true,"discardedStagedUpdate":true}}`), false); !errors.Is(err, ErrRollbackUnknown) {
		t.Errorf("discard without consent = %v, want unknown", err)
	}
}
