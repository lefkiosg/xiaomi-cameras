package vision

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrOldRuntime means that ONNX Runtime would crash the whole program: it is
// built for a C++ runtime newer than the one on this computer.
var ErrOldRuntime = errors.New("the search needs a newer Microsoft Visual C++ Redistributable")

// ONNX Runtime 1.32 was built with version 14.44, and Microsoft asks for a
// library at least as new. With one before 14.40 it crashes at the first mutex.
const needsRuntime = 14<<16 | 44

// CheckRuntime tells whether the libraries that ONNX Runtime depends on are
// new enough. Copies in its own folder win over those of Windows, as they do
// when it is loaded.
func CheckRuntime(dir string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	return checkRuntime(dir, system, fileVersion)
}

func checkRuntime(dir, system string, version func(path string) (uint32, error)) error {
	for _, name := range []string{"msvcp140.dll", "vcruntime140.dll", "vcruntime140_1.dll"} {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			path = filepath.Join(system, name)
		}
		if v, err := version(path); err != nil || v < needsRuntime {
			return ErrOldRuntime
		}
	}
	return nil
}

// fileVersion returns the first two parts of a file's version, 16 bits each.
func fileVersion(path string) (uint32, error) {
	n, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil {
		return 0, err
	}
	b := make([]byte, n)
	if err = windows.GetFileVersionInfo(path, 0, n, unsafe.Pointer(&b[0])); err != nil {
		return 0, err
	}
	var info *windows.VS_FIXEDFILEINFO
	size := uint32(unsafe.Sizeof(*info))
	if err = windows.VerQueryValue(unsafe.Pointer(&b[0]), `\`, unsafe.Pointer(&info), &size); err != nil {
		return 0, err
	}
	return info.FileVersionMS, nil
}
