// Package varlink implements the local, one-call-per-connection transport for
// ChairLift's system services. The caller owns method and result semantics.
package varlink

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
)

const maxStreamFrame = 64 << 10 // including the NUL, per the SystemImage spec

// DialFunc connects to a local service.
type DialFunc func(context.Context) (net.Conn, error)

func DialSocket(path string) DialFunc {
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}
}

// Phase identifies where a call ended without a final reply. Encode, Dial
// and Send mean that the service did not receive a complete request frame.
type Phase string

const (
	Encode Phase = "encode request"
	Dial   Phase = "connect"
	Send   Phase = "send request"
	Read   Phase = "read reply"
	Decode Phase = "decode reply"
)

type CallError struct {
	Phase Phase
	Err   error
}

func (e *CallError) Error() string { return fmt.Sprintf("%s: %v", e.Phase, e.Err) }
func (e *CallError) Unwrap() error { return e.Err }

// Exchange writes one NUL-terminated call and returns the raw final reply.
// A progress handler requests streaming and is called for each continued
// reply. There is no read deadline: the service can be quiet while working.
func Exchange(ctx context.Context, dial DialFunc, method string, parameters map[string]any, progress func(Reply) error) ([]byte, error) {
	return exchange(ctx, dial, method, parameters, progress, false)
}

// ExchangeSingle reads one final reply under the SystemImage message limit.
// Extension SDK calls use Exchange, which has no such limit on single replies.
func ExchangeSingle(ctx context.Context, dial DialFunc, method string, parameters map[string]any) ([]byte, error) {
	return exchange(ctx, dial, method, parameters, nil, true)
}

func exchange(ctx context.Context, dial DialFunc, method string, parameters map[string]any, progress func(Reply) error, bounded bool) ([]byte, error) {
	parameters["allowInteractiveAuthentication"] = true
	call := struct {
		Method     string         `json:"method"`
		Parameters map[string]any `json:"parameters"`
		More       bool           `json:"more,omitempty"`
	}{method, parameters, progress != nil}
	request, err := json.Marshal(call)
	if err != nil {
		return nil, &CallError{Encode, err}
	}
	conn, err := dial(ctx)
	if err != nil {
		return nil, &CallError{Dial, err}
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	frame := append(request, 0)
	if n, err := conn.Write(frame); n != len(frame) {
		if err == nil {
			err = io.ErrShortWrite
		}
		return nil, &CallError{Send, err}
	} else if err != nil {
		return nil, &CallError{Read, err} // the full request may have reached the service
	}
	if progress == nil && !bounded {
		message, err := bufio.NewReader(conn).ReadBytes(0)
		if err != nil {
			return nil, &CallError{Read, err}
		}
		return message[:len(message)-1], nil
	}

	reader := bufio.NewReaderSize(conn, maxStreamFrame)
	for {
		message, err := reader.ReadSlice(0)
		if errors.Is(err, bufio.ErrBufferFull) {
			return nil, &CallError{Decode, errors.New("reply exceeds 64 KiB")}
		}
		if err != nil {
			return nil, &CallError{Read, err}
		}
		message = message[:len(message)-1]
		if progress == nil {
			return message, nil
		}
		reply, err := ParseReply(message)
		if err != nil {
			return nil, &CallError{Decode, err}
		}
		if !reply.Continues {
			return message, nil
		}
		if err := progress(reply); err != nil {
			return nil, &CallError{Decode, err}
		}
	}
}

// Reply is the envelope common to both system services.
type Reply struct {
	Error      string
	Continues  bool
	Parameters map[string]any
}

// ParseReply decodes an envelope without accepting ambiguous duplicate fields.
func ParseReply(message []byte) (Reply, error) {
	var object map[string]any
	if err := json.Unmarshal(message, &object); err != nil {
		return Reply{}, err
	}
	if object == nil {
		return Reply{}, errors.New("the reply is null")
	}
	if err := uniqueFields(json.NewDecoder(bytes.NewReader(message))); err != nil {
		return Reply{}, err
	}
	var reply Reply
	if value, ok := object["error"]; ok {
		if reply.Error, _ = value.(string); reply.Error == "" {
			return Reply{}, errors.New("error is not a name")
		}
	}
	if value, ok := object["continues"]; ok {
		if reply.Continues, ok = value.(bool); !ok {
			return Reply{}, errors.New("continues is not a boolean")
		}
	}
	if value, ok := object["parameters"]; ok {
		if reply.Parameters, ok = value.(map[string]any); !ok {
			return Reply{}, errors.New("parameters is not an object")
		}
	}
	return reply, nil
}

// uniqueFields reads one JSON value and fails if an object in it has a field
// twice. json.Unmarshal silently keeps the last one.
func uniqueFields(d *json.Decoder) error {
	start, err := d.Token()
	if _, nested := start.(json.Delim); err != nil || !nested {
		return err
	}
	seen := map[json.Token]bool{}
	for d.More() {
		if start == json.Delim('{') {
			name, err := d.Token()
			if err != nil {
				return err
			}
			if seen[name] {
				return fmt.Errorf("field %v is there twice", name)
			}
			seen[name] = true
		}
		if err := uniqueFields(d); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}
