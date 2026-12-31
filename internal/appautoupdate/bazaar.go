package appautoupdate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// Use GLib's parser, as Snow does: ordinary INI parsers do not necessarily
// agree on duplicate groups and keys, whitespace or valid boolean values.
type keyFileAPI struct {
	newFile      func() uintptr
	unref        func(uintptr)
	load         func(uintptr, string, uintptr, uint32, **glibError) int32
	boolean      func(uintptr, string, string, **glibError) int32
	keyFileQuark func() uint32
	freeError    func(*glibError)
}

type glibError struct {
	domain uint32
	code   int32
}

var bindKeyFile = sync.OnceValues(func() (keyFileAPI, error) {
	var api keyFileAPI
	lib, err := purego.Dlopen("libglib-2.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return api, err
	}
	for _, sym := range []struct {
		name string
		out  any
	}{
		{"g_key_file_new", &api.newFile}, {"g_key_file_unref", &api.unref},
		{"g_key_file_load_from_data", &api.load}, {"g_key_file_get_boolean", &api.boolean},
		{"g_key_file_error_quark", &api.keyFileQuark}, {"g_error_free", &api.freeError},
	} {
		addr, err := purego.Dlsym(lib, sym.name)
		if err != nil {
			_ = purego.Dlclose(lib)
			return keyFileAPI{}, err
		}
		purego.RegisterFunc(sym.out, addr)
	}
	return api, nil
})

func readManual(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("expected a regular file for Bazaar’s keyfile")
	}
	const maxKeyFile = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxKeyFile+1))
	if err != nil {
		return false, err
	}
	if len(data) > maxKeyFile {
		return false, errors.New("keyfile for Bazaar is too large")
	}
	api, err := bindKeyFile()
	if err != nil {
		return false, err
	}
	keyFile := api.newFile()
	defer api.unref(keyFile)
	var problem *glibError
	if api.load(keyFile, string(data), uintptr(len(data)), 0, &problem) == 0 {
		if problem != nil {
			defer api.freeError(problem)
			return false, fmt.Errorf("could not parse Bazaar's keyfile (GLib error %d)", problem.code)
		}
		return false, errors.New("could not parse Bazaar's keyfile")
	}
	value := api.boolean(keyFile, "io/github/kolunmi/Bazaar", "auto-update", &problem)
	if problem == nil {
		return value == 0, nil
	}
	defer api.freeError(problem)
	const keyNotFound, groupNotFound = 3, 4 // GKeyFileError in gkeyfile.h
	if problem.domain == api.keyFileQuark() && (problem.code == keyNotFound || problem.code == groupNotFound) {
		return false, nil
	}
	return false, fmt.Errorf("could not read Bazaar's auto-update key (GLib error %d)", problem.code)
}
