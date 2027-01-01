package phonelink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

const (
	uuid           = "gsconnect@andyholmes.github.io"
	imageExtension = "/usr/share/gnome-shell/extensions/" + uuid
	shell          = "org.gnome.Shell"
	shellPath      = "/org/gnome/Shell"
	shellAPI       = shell + ".Extensions"
	shellSettings  = "org.gnome.shell"
	gsconnect      = shellAPI + ".GSConnect"
	bus            = "org.freedesktop.DBus"
	busPath        = "/org/freedesktop/DBus"

	sessionCommandTimeout = 2 * time.Second
)

func live() backend {
	return backend{
		available: guardedSession,
		extension: readExtension,
		settings:  readSettings,
		sockets:   readSockets,
		shellSet:  setExtension,
		tileSet: func(on bool) error {
			_, err := command(context.Background(), shellSelectionWait, "/usr/bin/gsettings", "set", gsconnect, "enabled", strconv.FormatBool(on))
			return err
		},
	}
}

func guardedSession(ctx context.Context) (bool, error) {
	if os.Geteuid() == 0 || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return false, nil
	}
	// This file is installed by Snow alongside its patched daemon. The
	// unmodified upstream package does not promise to close on opt-out.
	info, err := os.Lstat(imageExtension + "/snow-opt-in.mjs")
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	return nameHasOwner(ctx, shell)
}

func readExtension(ctx context.Context) (extension, error) {
	info, err := call[map[string]dbusReply](ctx, shell, shellPath, shellAPI, "GetExtensionInfo", "s", uuid)
	if err != nil || len(info) == 0 {
		return extension{}, err
	}
	path, err := value[string](info["path"], "s")
	if err != nil || path == "" {
		return extension{}, errors.New("missing extension path in shell reply")
	}
	state, err := value[float64](info["state"], "d")
	return extension{path: path, active: state == 1}, err
}

func setExtension(on bool) error {
	method := "DisableExtension"
	if on {
		method = "EnableExtension"
	}
	ok, err := call[bool](context.Background(), shell, shellPath, shellAPI, method, "s", uuid)
	if err == nil && !ok {
		return fmt.Errorf("shell refused %s", method)
	}
	return err
}

func readSettings(ctx context.Context) (settings, error) {
	out, err := command(ctx, sessionCommandTimeout, "/usr/bin/gsettings", "list-recursively", shellSettings)
	if err != nil {
		return settings{}, err
	}
	values := make(map[string]string)
	for line := range strings.SplitSeq(out, "\n") {
		line, ok := strings.CutPrefix(line, shellSettings+" ")
		if key, val, found := strings.Cut(line, " "); ok && found {
			values[key] = val
		}
	}
	globalOff, err := parseBool(values["disable-user-extensions"])
	if err != nil {
		return settings{}, err
	}
	enabled, err := includesUUID(values["enabled-extensions"])
	if err != nil {
		return settings{}, err
	}
	disabled, err := includesUUID(values["disabled-extensions"])
	if err != nil {
		return settings{}, err
	}
	tile, err := command(ctx, sessionCommandTimeout, "/usr/bin/gsettings", "get", gsconnect, "enabled")
	if err != nil {
		return settings{}, err
	}
	tileOn, err := parseBool(tile)
	return settings{globalOff: globalOff, enabled: enabled, disabled: disabled, tileOn: tileOn}, err
}

func parseBool(s string) (bool, error) {
	switch s {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errors.New("expected a boolean in gsettings output")
	}
}

// gsettings prints an empty string array as "@as []". For nonempty arrays
// match whole quoted GVariant strings, not substrings of another UUID.
var variantString = regexp.MustCompile(`^(?:'([^'\\]|\\.)*'|"([^"\\]|\\.)*")`)

func includesUUID(list string) (bool, error) {
	list = strings.TrimPrefix(list, "@as ")
	if !strings.HasPrefix(list, "[") || !strings.HasSuffix(list, "]") {
		return false, errors.New("expected an extension list in gsettings output")
	}
	list = strings.TrimSpace(list[1 : len(list)-1])
	found := false
	for list != "" {
		item := variantString.FindString(list)
		if item == "" {
			return false, errors.New("expected a string in the extension list")
		}
		found = found || item[1:len(item)-1] == uuid
		list = strings.TrimSpace(list[len(item):])
		if list == "" {
			break
		}
		rest, ok := strings.CutPrefix(list, ",")
		list = strings.TrimSpace(rest)
		if !ok || list == "" {
			return false, errors.New("invalid separator in the extension list")
		}
	}
	return found, nil
}

func readSockets() (sockets, error) {
	ctx := context.Background()
	owned, err := nameHasOwner(ctx, gsconnect)
	if err != nil || !owned {
		return sockets{}, err
	}
	pid, err := call[uint32](ctx, bus, busPath, bus, "GetConnectionUnixProcessID", "s", gsconnect)
	if err != nil {
		// The service can vanish between the two observations on opt-out.
		if stillOwned, checkErr := nameHasOwner(ctx, gsconnect); checkErr == nil && !stillOwned {
			return sockets{}, nil
		}
		return sockets{}, err
	}
	out, err := command(ctx, sessionCommandTimeout, "/usr/bin/ss", "-H", "-l", "-n", "-p", "-t", "-u", "sport >= :1716 and sport <= :1764")
	if err != nil {
		return sockets{}, err
	}
	return parseSockets(out, pid), nil
}

func parseSockets(out string, pid uint32) sockets {
	var result sockets
	owner := ",pid=" + strconv.FormatUint(uint64(pid), 10) + ",fd="
	for line := range strings.SplitSeq(out, "\n") {
		if !strings.Contains(line, owner) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		switch {
		case fields[0] == "tcp" && fields[1] == "LISTEN":
			result.tcp = true
		case fields[0] == "udp" && fields[1] == "UNCONN" && strings.HasSuffix(fields[4], ":1716"):
			result.udp = true
		}
	}
	return result
}

func nameHasOwner(ctx context.Context, name string) (bool, error) {
	return call[bool](ctx, bus, busPath, bus, "NameHasOwner", "s", name)
}

type dbusReply struct {
	Type string
	Data json.RawMessage
}

func call[T any](ctx context.Context, destination, path, iface, method, signature, arg string) (T, error) {
	var zero T
	out, err := command(ctx, sessionCommandTimeout, "/usr/bin/busctl", "--user", "--auto-start=no", "--json=short", "call",
		destination, path, iface, method, signature, arg)
	if err != nil {
		return zero, err
	}
	var reply struct {
		Type string
		Data []json.RawMessage
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil || len(reply.Data) != 1 {
		return zero, fmt.Errorf("invalid reply to %s", method)
	}
	return value[T](dbusReply{Type: reply.Type, Data: reply.Data[0]}, replyType(method))
}

func replyType(method string) string {
	switch method {
	case "GetExtensionInfo":
		return "a{sv}"
	case "GetConnectionUnixProcessID":
		return "u"
	default:
		return "b"
	}
}

func value[T any](reply dbusReply, kind string) (T, error) {
	var result T
	if reply.Type != kind || len(reply.Data) == 0 || string(reply.Data) == "null" {
		return result, fmt.Errorf("expected a value of type %s in session reply", kind)
	}
	err := json.Unmarshal(reply.Data, &result)
	return result, err
}

func command(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	trace := cmdlog.Start(name, args...)
	cmd.Stderr = trace.Stderr(io.Discard)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	trace.End(err)
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}
