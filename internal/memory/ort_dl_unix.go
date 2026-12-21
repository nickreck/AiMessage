//go:build !windows

package memory

import "github.com/ebitengine/purego"

// openLibrary loads a shared library with dlopen.
func openLibrary(path string) (uintptr, error) {
	return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
}
