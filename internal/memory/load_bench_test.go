//go:build integration

package memory

import (
	"os"
	"testing"
	"time"
)

// TestONNXColdStart logs how long a short-lived process pays to load the
// runtime, model and tokenizer, and embed once.
func TestONNXColdStart(t *testing.T) {
	lib := os.Getenv(runtimeEnv)
	dir := modelDirForTests()
	if lib == "" || dir == "" {
		t.Skip("onnx runtime or model not present")
	}
	start := time.Now()
	e, err := newONNXEmbedder(lib, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.close()
	loaded := time.Since(start)
	if _, err := e.embed("how do we deploy the billing service", true); err != nil {
		t.Fatal(err)
	}
	t.Logf("load %v, first embed done at %v", loaded, time.Since(start))
}
