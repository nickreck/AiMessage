//go:build windows

package memory

import "errors"

// openLibrary is not implemented on Windows yet: the ONNX Runtime C API takes
// wide-character model paths there, which the binding does not handle. Memory
// falls back to hash embeddings, as it does on a Mac without the runtime.
func openLibrary(path string) (uintptr, error) {
	return 0, errors.New("ONNX Runtime is not supported on Windows yet")
}
