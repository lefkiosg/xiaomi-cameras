package app

import (
	"math"
	"runtime"

	"golang.org/x/sys/windows"
)

// diskFree returns the space left on the disk of an existing folder.
func diskFree(dir string) uint64 {
	p, err := windows.UTF16PtrFromString(dir)
	var free uint64
	if err != nil || windows.GetDiskFreeSpaceEx(p, &free, nil, nil) != nil {
		return math.MaxInt64 // unknown: writing will tell
	}
	return free
}

var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// keepAwake stops the PC from going to sleep by itself until the returned
// function is called, on the same goroutine.
func keepAwake() func() {
	const continuous, systemRequired = 0x80000000, 1
	runtime.LockOSThread() // Windows ties the request to the thread
	_, _, _ = setThreadExecutionState.Call(continuous | systemRequired)
	return func() {
		_, _, _ = setThreadExecutionState.Call(continuous)
		runtime.UnlockOSThread()
	}
}
