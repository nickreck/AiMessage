package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
)

// The default semantic embedder: nomic-embed-text v1.5 (8-bit quantized ONNX
// export), run by ONNX Runtime, cut to the first 512 dimensions (Matryoshka)
// and re-normalized. Documents and queries take different task prefixes.
const (
	onnxModelName  = "nomic-embed-text-v1.5-q8-512"
	hashModelName  = "hash"
	docPrefix      = "search_document: "
	queryPrefix    = "search_query: "
	maxTokens      = 512
	modelRepoBase  = "https://huggingface.co/nomic-ai/nomic-embed-text-v1.5/resolve/e9b6763023c676ca8431644204f50c2b100d9aab/"
	modelFileName  = "model_quantized.onnx"
	tokenizerName  = "tokenizer.json"
	layerNormEps   = 1e-5
	modelDirEnv    = "AIMESSAGE_ONNX_MODEL_DIR"
	runtimeEnv     = "AIMESSAGE_ONNXRUNTIME"
	modelBaseEnv   = "AIMESSAGE_MODEL_BASE_URL"
	downloadOffEnv = "AIMESSAGE_NO_MODEL_DOWNLOAD"
)

// modelFile is one file of the model with its expected checksum.
type modelFile struct {
	remote string // path under the repository base URL
	name   string // file name in the local model directory
	sha256 string
	size   int64
}

// modelFiles are what the embedder needs. The checksums pin the exact files.
var modelFiles = []modelFile{
	{remote: "tokenizer.json", name: tokenizerName, sha256: "d241a60d5e8f04cc1b2b3e9ef7a4921b27bf526d9f6050ab90f9267a1f9e5c66", size: 711396},
	{remote: "onnx/" + modelFileName, name: modelFileName, sha256: "b4342336debaea79de872370664b0aaeb67dea4605513d00ee236ea871a81f27", size: 137296292},
}

// runtimeCandidates lists where libonnxruntime may live, most specific first.
func runtimeCandidates() []string {
	var out []string
	if p := os.Getenv(runtimeEnv); p != "" {
		out = append(out, p)
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		dir := filepath.Dir(exe)
		out = append(out,
			filepath.Join(dir, "..", "Frameworks", "libonnxruntime.dylib"), // app bundle: Contents/MacOS/../Frameworks
			filepath.Join(dir, "libonnxruntime.dylib"),
		)
	}
	return append(out,
		"/opt/homebrew/lib/libonnxruntime.dylib",
		"/opt/homebrew/opt/onnxruntime/lib/libonnxruntime.dylib",
		"/usr/local/lib/libonnxruntime.dylib",
		"/usr/local/opt/onnxruntime/lib/libonnxruntime.dylib",
	)
}

// findRuntime returns the first existing library path, or "" with the list
// of places that were searched.
func findRuntime() (string, []string) {
	cands := runtimeCandidates()
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, cands
		}
	}
	return "", cands
}

// modelDir is where the model downloads to: next to the memory database.
func (s *Service) modelDir() string {
	if d := os.Getenv(modelDirEnv); d != "" {
		return d
	}
	return filepath.Join(filepath.Dir(s.path), "models", onnxModelName)
}

// modelPresent reports whether every model file exists with the expected size.
// Checksums are verified once, when a file is downloaded.
func modelPresent(dir string) bool {
	for _, f := range modelFiles {
		st, err := os.Stat(filepath.Join(dir, f.name))
		if err != nil || st.IsDir() || (os.Getenv(modelDirEnv) == "" && st.Size() != f.size) {
			return false
		}
	}
	return true
}

// downloadProgress is updated while a model file downloads.
type downloadProgress struct {
	done, total atomic.Int64
}

// downloadModel fetches missing model files into dir, verifying each file's
// sha256 before it is moved into place. Files that fail verification are
// discarded.
func downloadModel(ctx context.Context, dir, base string, files []modelFile, prog *downloadProgress) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var total int64
	for _, f := range files {
		total += f.size
	}
	prog.total.Store(total)
	for _, f := range files {
		dest := filepath.Join(dir, f.name)
		if st, err := os.Stat(dest); err == nil && st.Size() == f.size {
			prog.done.Add(f.size)
			continue
		}
		if err := downloadFile(ctx, strings.TrimSuffix(base, "/")+"/"+f.remote, dest, f, prog); err != nil {
			return fmt.Errorf("download %s: %w", f.name, err)
		}
	}
	return nil
}

func downloadFile(ctx context.Context, url, dest string, f modelFile, prog *downloadProgress) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server answered %s", resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), f.name+".*.part")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h, countWriter{prog}), resp.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		prog.done.Add(-n)
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != f.sha256 {
		prog.done.Add(-n)
		return fmt.Errorf("checksum mismatch: got %s, want %s", got, f.sha256)
	}
	return os.Rename(tmp.Name(), dest)
}

type countWriter struct{ p *downloadProgress }

func (c countWriter) Write(b []byte) (int, error) { c.p.done.Add(int64(len(b))); return len(b), nil }

// onnxEmbedder runs the model.
type onnxEmbedder struct {
	sess *ortSession
	tok  *wordPiece
}

// newONNXEmbedder loads the runtime library, the model, and its tokenizer.
func newONNXEmbedder(lib, dir string) (*onnxEmbedder, error) {
	api, err := loadORT(lib)
	if err != nil {
		return nil, err
	}
	tok, err := loadWordPiece(filepath.Join(dir, tokenizerName))
	if err != nil {
		return nil, err
	}
	sess, err := newOrtSession(api, filepath.Join(dir, modelFileName), min(runtime.NumCPU(), 4))
	if err != nil {
		return nil, err
	}
	return &onnxEmbedder{sess: sess, tok: tok}, nil
}

func (e *onnxEmbedder) close() { e.sess.Close() }

// embed returns the unit-length 512-dimension vector for text.
func (e *onnxEmbedder) embed(text string, query bool) ([]float32, error) {
	prefix := docPrefix
	if query {
		prefix = queryPrefix
	}
	ids := e.tok.encode(prefix+text, maxTokens)
	hid, width, err := e.sess.hidden(ids)
	if err != nil {
		return nil, err
	}
	if width < dim {
		return nil, fmt.Errorf("model output has %d dimensions, need at least %d", width, dim)
	}
	return poolNormalize(hid, len(ids), width), nil
}

// poolNormalize mean-pools token states, applies a parameter-free layer norm
// over the full width (as the model card specifies), keeps the first dim
// values, and scales them to unit length.
func poolNormalize(hidden []float32, tokens, width int) []float32 {
	mean := make([]float64, width)
	for t := 0; t < tokens; t++ {
		row := hidden[t*width : (t+1)*width]
		for i, x := range row {
			mean[i] += float64(x)
		}
	}
	var mu float64
	for i := range mean {
		mean[i] /= float64(tokens)
		mu += mean[i]
	}
	mu /= float64(width)
	var variance float64
	for _, x := range mean {
		variance += (x - mu) * (x - mu)
	}
	inv := 1 / math.Sqrt(variance/float64(width)+layerNormEps)
	out := make([]float32, dim)
	var sum float64
	for i := range out {
		v := (mean[i] - mu) * inv
		out[i] = float32(v)
		sum += v * v
	}
	if sum > 0 {
		n := float32(math.Sqrt(sum))
		for i := range out {
			out[i] /= n
		}
	}
	return out
}

func (p *downloadProgress) describe() string {
	t := p.total.Load()
	if t == 0 {
		return "starting"
	}
	return fmt.Sprintf("%d of %d MB", p.done.Load()>>20, t>>20)
}
