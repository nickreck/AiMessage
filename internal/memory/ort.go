package memory

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// A minimal binding to the ONNX Runtime C API, loaded with dlopen so the main
// binary stays CGO_ENABLED=0. Only the dozen calls needed to run one encoder
// model are bound. They are found by index in the OrtApi function table (the
// table layout is part of ONNX Runtime's stable ABI), as documented in
// onnxruntime_c_api.h.
const (
	ortAPIVersion   = 17 // the oldest table layout that has everything below
	ortElemInt64    = 7  // ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64
	ortArenaAlloc   = 1  // OrtArenaAllocator
	ortMemDefault   = 0  // OrtMemTypeDefault
	ortLevelWarning = 2
	ortOptimizeAll  = 99 // ORT_ENABLE_ALL
)

// Positions in OrtApi (CreateStatus, GetErrorCode and GetErrorMessage come
// first, then every ORT_API2_STATUS / ORT_CLASS_RELEASE entry in order).
const (
	apiGetErrorMessage       = 2
	apiCreateEnv             = 3
	apiCreateSession         = 7
	apiRun                   = 9
	apiCreateSessionOptions  = 10
	apiSetGraphOptimization  = 23
	apiSetIntraOpThreads     = 24
	apiCreateTensorWithData  = 49
	apiGetTensorMutableData  = 51
	apiCreateCPUMemoryInfo   = 69
	apiGetTensorTypeAndShape = 65
	apiGetDimensionsCount    = 61
	apiGetDimensions         = 62
	apiReleaseEnv            = 92
	apiReleaseStatus         = 93
	apiReleaseMemoryInfo     = 94
	apiReleaseSession        = 95
	apiReleaseValue          = 96
	apiReleaseTensorShape    = 99
	apiReleaseSessionOptions = 100
)

type ortAPI struct {
	getErrorMessage func(status uintptr) string
	releaseStatus   func(status uintptr)

	createEnv            func(level int32, logid string, out *uintptr) uintptr
	createSessionOptions func(out *uintptr) uintptr
	setGraphOptimization func(opts uintptr, level int32) uintptr
	setIntraOpThreads    func(opts uintptr, n int32) uintptr
	createSession        func(env uintptr, path string, opts uintptr, out *uintptr) uintptr
	createCPUMemoryInfo  func(alloc, mem int32, out *uintptr) uintptr
	createTensor         func(info uintptr, data unsafe.Pointer, bytes uintptr, shape *int64, rank uintptr, typ int32, out *uintptr) uintptr
	run                  func(session, opts uintptr, inNames **byte, in *uintptr, nIn uintptr, outNames **byte, nOut uintptr, out *uintptr) uintptr
	getTensorData        func(v uintptr, out *unsafe.Pointer) uintptr
	getTensorShape       func(v uintptr, out *uintptr) uintptr
	getDimsCount         func(info uintptr, out *uintptr) uintptr
	getDims              func(info uintptr, dims *int64, n uintptr) uintptr
	releaseEnv           func(uintptr)
	releaseMemoryInfo    func(uintptr)
	releaseSession       func(uintptr)
	releaseValue         func(uintptr)
	releaseShape         func(uintptr)
	releaseOptions       func(uintptr)
}

// loadORT opens the shared library and binds the C API.
func loadORT(path string) (api *ortAPI, err error) {
	defer func() {
		if r := recover(); r != nil {
			api, err = nil, fmt.Errorf("onnxruntime binding failed: %v", r)
		}
	}()
	lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("cannot load %s: %w", path, err)
	}
	var getBase func() unsafe.Pointer
	purego.RegisterLibFunc(&getBase, lib, "OrtGetApiBase")
	base := getBase()
	if base == nil {
		return nil, errors.New("OrtGetApiBase returned nil")
	}
	// OrtApiBase { const OrtApi* (*GetApi)(uint32_t); const char* (*GetVersionString)(void); }
	getAPIFn := *(*uintptr)(base)
	var getAPI func(version uint32) unsafe.Pointer
	purego.RegisterFunc(&getAPI, getAPIFn)
	table := getAPI(ortAPIVersion)
	if table == nil {
		return nil, fmt.Errorf("%s is too old: it does not provide ONNX Runtime API %d", path, ortAPIVersion)
	}
	fn := func(i int) uintptr { return *(*uintptr)(unsafe.Add(table, i*int(unsafe.Sizeof(uintptr(0))))) }
	a := &ortAPI{}
	purego.RegisterFunc(&a.getErrorMessage, fn(apiGetErrorMessage))
	purego.RegisterFunc(&a.releaseStatus, fn(apiReleaseStatus))
	purego.RegisterFunc(&a.createEnv, fn(apiCreateEnv))
	purego.RegisterFunc(&a.createSessionOptions, fn(apiCreateSessionOptions))
	purego.RegisterFunc(&a.setGraphOptimization, fn(apiSetGraphOptimization))
	purego.RegisterFunc(&a.setIntraOpThreads, fn(apiSetIntraOpThreads))
	purego.RegisterFunc(&a.createSession, fn(apiCreateSession))
	purego.RegisterFunc(&a.createCPUMemoryInfo, fn(apiCreateCPUMemoryInfo))
	purego.RegisterFunc(&a.createTensor, fn(apiCreateTensorWithData))
	purego.RegisterFunc(&a.run, fn(apiRun))
	purego.RegisterFunc(&a.getTensorData, fn(apiGetTensorMutableData))
	purego.RegisterFunc(&a.getTensorShape, fn(apiGetTensorTypeAndShape))
	purego.RegisterFunc(&a.getDimsCount, fn(apiGetDimensionsCount))
	purego.RegisterFunc(&a.getDims, fn(apiGetDimensions))
	purego.RegisterFunc(&a.releaseEnv, fn(apiReleaseEnv))
	purego.RegisterFunc(&a.releaseMemoryInfo, fn(apiReleaseMemoryInfo))
	purego.RegisterFunc(&a.releaseSession, fn(apiReleaseSession))
	purego.RegisterFunc(&a.releaseValue, fn(apiReleaseValue))
	purego.RegisterFunc(&a.releaseShape, fn(apiReleaseTensorShape))
	purego.RegisterFunc(&a.releaseOptions, fn(apiReleaseSessionOptions))
	return a, nil
}

// check turns an OrtStatus* into an error and frees it.
func (a *ortAPI) check(what string, status uintptr) error {
	if status == 0 {
		return nil
	}
	msg := a.getErrorMessage(status)
	a.releaseStatus(status)
	return fmt.Errorf("onnxruntime %s: %s", what, msg)
}

// ortSession is one loaded encoder model.
type ortSession struct {
	api     *ortAPI
	env     uintptr
	session uintptr
	memInfo uintptr
	// C strings for the model's input and output names; they live as long as
	// the session.
	inNames  []*byte
	outNames []*byte
	closed   bool
	mu       sync.RWMutex
}

var errOrtClosed = errors.New("onnx session is closed")

// newOrtSession creates a CPU session for the model file with the three BERT
// inputs the nomic model takes and a single hidden-state output.
func newOrtSession(api *ortAPI, model string, threads int) (*ortSession, error) {
	s := &ortSession{api: api}
	if err := api.check("CreateEnv", api.createEnv(ortLevelWarning, "aimessage", &s.env)); err != nil {
		return nil, err
	}
	var opts uintptr
	if err := api.check("CreateSessionOptions", api.createSessionOptions(&opts)); err != nil {
		s.Close()
		return nil, err
	}
	defer api.releaseOptions(opts)
	if err := api.check("SetIntraOpNumThreads", api.setIntraOpThreads(opts, int32(threads))); err != nil {
		s.Close()
		return nil, err
	}
	if err := api.check("SetSessionGraphOptimizationLevel", api.setGraphOptimization(opts, ortOptimizeAll)); err != nil {
		s.Close()
		return nil, err
	}
	if err := api.check("CreateSession", api.createSession(s.env, model, opts, &s.session)); err != nil {
		s.Close()
		return nil, err
	}
	if err := api.check("CreateCpuMemoryInfo", api.createCPUMemoryInfo(ortArenaAlloc, ortMemDefault, &s.memInfo)); err != nil {
		s.Close()
		return nil, err
	}
	for _, n := range []string{"input_ids", "attention_mask", "token_type_ids"} {
		p, _ := syscall.BytePtrFromString(n)
		s.inNames = append(s.inNames, p)
	}
	p, _ := syscall.BytePtrFromString("last_hidden_state")
	s.outNames = []*byte{p}
	return s, nil
}

// hidden runs the model on one sequence and returns the token states as a
// flat [len(ids) * width] slice with the width of the last dimension.
func (s *ortSession) hidden(ids []int64) ([]float32, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, 0, errOrtClosed
	}
	n := len(ids)
	mask := make([]int64, n)
	types := make([]int64, n)
	for i := range mask {
		mask[i] = 1
	}
	shape := [2]int64{1, int64(n)}
	var in [3]uintptr
	defer func() {
		for _, v := range in {
			if v != 0 {
				s.api.releaseValue(v)
			}
		}
	}()
	for i, data := range [][]int64{ids, mask, types} {
		st := s.api.createTensor(s.memInfo, unsafe.Pointer(&data[0]), uintptr(n*8), &shape[0], 2, ortElemInt64, &in[i])
		if err := s.api.check("CreateTensorWithDataAsOrtValue", st); err != nil {
			return nil, 0, err
		}
	}
	var out uintptr
	st := s.api.run(s.session, 0, &s.inNames[0], &in[0], 3, &s.outNames[0], 1, &out)
	runtime.KeepAlive(ids)
	runtime.KeepAlive(mask)
	runtime.KeepAlive(types)
	if err := s.api.check("Run", st); err != nil {
		return nil, 0, err
	}
	defer s.api.releaseValue(out)

	var info uintptr
	if err := s.api.check("GetTensorTypeAndShape", s.api.getTensorShape(out, &info)); err != nil {
		return nil, 0, err
	}
	defer s.api.releaseShape(info)
	var rank uintptr
	if err := s.api.check("GetDimensionsCount", s.api.getDimsCount(info, &rank)); err != nil {
		return nil, 0, err
	}
	if rank != 3 {
		return nil, 0, fmt.Errorf("onnxruntime: unexpected output rank %d", rank)
	}
	var dims [3]int64
	if err := s.api.check("GetDimensions", s.api.getDims(info, &dims[0], rank)); err != nil {
		return nil, 0, err
	}
	if dims[0] != 1 || dims[1] != int64(n) || dims[2] <= 0 {
		return nil, 0, fmt.Errorf("onnxruntime: unexpected output shape %v", dims)
	}
	var data unsafe.Pointer
	if err := s.api.check("GetTensorMutableData", s.api.getTensorData(out, &data)); err != nil {
		return nil, 0, err
	}
	width := int(dims[2])
	// Copy out of runtime-owned memory before the value is released.
	res := make([]float32, n*width)
	copy(res, unsafe.Slice((*float32)(data), n*width))
	return res, width, nil
}

// Close releases the session. It is safe to call twice.
func (s *ortSession) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.memInfo != 0 {
		s.api.releaseMemoryInfo(s.memInfo)
	}
	if s.session != 0 {
		s.api.releaseSession(s.session)
	}
	if s.env != 0 {
		s.api.releaseEnv(s.env)
	}
}
