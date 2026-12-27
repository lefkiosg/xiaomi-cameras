package vision

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckRuntime(t *testing.T) {
	dir, system := t.TempDir(), t.TempDir()
	const old, current = 14<<16 | 29, 14<<16 | 51
	have := map[string]uint32{}
	check := func() error {
		return checkRuntime(dir, system, func(p string) (uint32, error) {
			if v, ok := have[p]; ok {
				return v, nil
			}
			return 0, os.ErrNotExist
		})
	}
	names := []string{"msvcp140.dll", "vcruntime140.dll", "vcruntime140_1.dll"}
	if !errors.Is(check(), ErrOldRuntime) {
		t.Fatal("accepted a missing runtime")
	}
	for _, n := range names {
		have[filepath.Join(system, n)] = current
	}
	if err := check(); err != nil {
		t.Fatal(err)
	}
	have[filepath.Join(system, names[0])] = old
	if !errors.Is(check(), ErrOldRuntime) {
		t.Fatal("accepted an old runtime")
	}
	// A newer copy next to ONNX Runtime is the one that gets loaded.
	have[filepath.Join(dir, names[0])] = current
	if err := os.WriteFile(filepath.Join(dir, names[0]), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := check(); err != nil {
		t.Fatal(err)
	}
}

func TestFileVersion(t *testing.T) {
	v, err := fileVersion(filepath.Join(os.Getenv("SystemRoot"), "System32", "kernel32.dll"))
	if err != nil || v>>16 < 6 {
		t.Fatal(v, err)
	}
	if _, err = fileVersion(filepath.Join(t.TempDir(), "none.dll")); err == nil {
		t.Fatal("read a missing file")
	}
}
