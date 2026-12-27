package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var shFileOperation = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// recycle moves a file to the recycle bin. Tests replace it.
var recycle = func(path string) error {
	if !filepath.IsAbs(path) { // Windows would delete it for good
		return errors.New("not a full path")
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // the list of files ends with an empty one
	op := struct {         // SHFILEOPSTRUCTW
		hwnd    uintptr
		do      uint32
		from    *uint16
		to      *uint16
		flags   uint16
		aborted int32
		names   uintptr
		title   *uint16
	}{do: 3 /* FO_DELETE */, from: &from[0],
		// FOF_ALLOWUNDO, FOF_NOCONFIRMATION, FOF_SILENT, FOF_NOERRORUI
		flags: 0x40 | 0x10 | 0x4 | 0x400}
	if code, _, _ := shFileOperation.Call(uintptr(unsafe.Pointer(&op))); code != 0 {
		return fmt.Errorf("Windows could not delete the file (code %#x)", code)
	}
	if op.aborted != 0 {
		return errors.New("Windows did not delete the file")
	}
	return nil
}

// reveal opens the folder of a file with the file selected.
func reveal(path string) error {
	cmd := exec.Command("explorer.exe")
	// Explorer wants the quotes around the path only.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return cmd.Start()
}
