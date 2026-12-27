// Package vision turns pictures and short descriptions into vectors that can be
// compared, entirely on this computer. It uses the SigLIP model through ONNX
// Runtime, which is loaded from a file at run time.
package vision

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Positions in the OrtApi function table of onnxruntime_c_api.h. The table only
// ever grows at its end, so they hold for every version from ortVersion on.
const (
	ortVersion = 17

	fnGetErrorMessage   = 2
	fnCreateEnv         = 3
	fnDisableTelemetry  = 6
	fnCreateSession     = 7
	fnRun               = 9
	fnCreateOptions     = 10
	fnSetIntraOpThreads = 24
	fnCreateTensor      = 49
	fnTensorData        = 51
	fnCreateCPUMemory   = 69
	fnReleaseStatus     = 93
	fnReleaseSession    = 95
	fnReleaseValue      = 96
	fnReleaseOptions    = 100

	typeFloat = 1
	typeInt64 = 7
)

type ort struct {
	table *[128]uintptr
	env   uintptr
	mem   uintptr
}

// loadORT loads onnxruntime.dll. It stays loaded until the program ends.
func loadORT(path string) (*ort, error) {
	if err := CheckRuntime(filepath.Dir(path)); err != nil {
		return nil, err
	}
	// Only the DLL's own folder and System32 may supply what it depends on.
	h, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, fmt.Errorf("could not load ONNX Runtime (it needs the Microsoft Visual C++ Redistributable): %w", err)
	}
	base, err := windows.GetProcAddress(h, "OrtGetApiBase")
	if err != nil {
		return nil, err
	}
	r, _, _ := syscall.SyscallN(base) // struct { GetApi; GetVersionString }
	if r == 0 {
		return nil, errors.New("ONNX Runtime did not start")
	}
	getAPI := **(**uintptr)(unsafe.Pointer(&r))
	table, _, _ := syscall.SyscallN(getAPI, ortVersion)
	if table == 0 {
		return nil, errors.New("this version of ONNX Runtime is too old")
	}
	o := &ort{table: *(**[128]uintptr)(unsafe.Pointer(&table))}
	name := []byte("xiaomi-cameras\x00")
	if err = o.call(fnCreateEnv, 3, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&o.env))); err != nil {
		return nil, err
	}
	if err = o.call(fnDisableTelemetry, o.env); err != nil {
		return nil, err
	}
	return o, o.call(fnCreateCPUMemory, 1, 0, uintptr(unsafe.Pointer(&o.mem)))
}

// call runs an API function that returns an OrtStatus.
//
//go:uintptrescapes
func (o *ort) call(fn int, args ...uintptr) error {
	st, _, _ := syscall.SyscallN(o.table[fn], args...)
	if st == 0 {
		return nil
	}
	msg, _, _ := syscall.SyscallN(o.table[fnGetErrorMessage], st)
	err := errors.New("ONNX Runtime: " + windows.BytePtrToString(*(**byte)(unsafe.Pointer(&msg))))
	o.release(fnReleaseStatus, st)
	return err
}

func (o *ort) release(fn int, h uintptr) {
	if h != 0 {
		_, _, _ = syscall.SyscallN(o.table[fn], h)
	}
}

// session is a loaded model with one input and one wanted output.
type session struct {
	o       *ort
	h       uintptr
	in, out *byte
}

func (o *ort) open(model, input, output string, threads int) (*session, error) {
	path, err := windows.UTF16PtrFromString(model)
	if err != nil {
		return nil, err
	}
	s := &session{o: o}
	if s.in, err = windows.BytePtrFromString(input); err != nil {
		return nil, err
	}
	if s.out, err = windows.BytePtrFromString(output); err != nil {
		return nil, err
	}
	var opts uintptr
	if err = o.call(fnCreateOptions, uintptr(unsafe.Pointer(&opts))); err != nil {
		return nil, err
	}
	defer o.release(fnReleaseOptions, opts)
	if err = o.call(fnSetIntraOpThreads, opts, uintptr(threads)); err != nil {
		return nil, err
	}
	return s, o.call(fnCreateSession, o.env, uintptr(unsafe.Pointer(path)), opts, uintptr(unsafe.Pointer(&s.h)))
}

func (s *session) close() {
	s.o.release(fnReleaseSession, s.h)
	s.h = 0
}

// run feeds one tensor to the model and copies n values of its output.
func run[T float32 | int64](s *session, data []T, shape []int64, n int) ([]float32, error) {
	kind := uintptr(typeFloat)
	if _, ok := any(data).([]int64); ok {
		kind = typeInt64
	}
	var in, out, p uintptr
	var pin runtime.Pinner // the tensor refers to data until it is released
	defer pin.Unpin()
	pin.Pin(&data[0])
	if err := s.o.call(fnCreateTensor, s.o.mem, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data))*unsafe.Sizeof(data[0]),
		uintptr(unsafe.Pointer(&shape[0])), uintptr(len(shape)), kind, uintptr(unsafe.Pointer(&in))); err != nil {
		return nil, err
	}
	defer s.o.release(fnReleaseValue, in)
	if err := s.o.call(fnRun, s.h, 0, uintptr(unsafe.Pointer(&s.in)), uintptr(unsafe.Pointer(&in)), 1,
		uintptr(unsafe.Pointer(&s.out)), 1, uintptr(unsafe.Pointer(&out))); err != nil {
		return nil, err
	}
	defer s.o.release(fnReleaseValue, out)
	if err := s.o.call(fnTensorData, out, uintptr(unsafe.Pointer(&p))); err != nil {
		return nil, err
	}
	return append([]float32(nil), unsafe.Slice(*(**float32)(unsafe.Pointer(&p)), n)...), nil
}
