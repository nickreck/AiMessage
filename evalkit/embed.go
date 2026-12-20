// Package evalkit carries the evalkit Python source inside the Guild binary.
//
// This file is the only Guild-facing part of evalkit and is deleted when
// evalkit moves to its own repository. Guild unpacks Source to a directory
// named after Version and runs `python3 -m evalkit` with PYTHONPATH set to it.
package evalkit

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
)

// Source holds src/evalkit: the Python package and its JSON schemas. The
// patterns name files rather than the directory so that __init__.py and
// __main__.py are included and __pycache__ is not.
//
//go:embed src/evalkit/*.py src/evalkit/graders/*.py src/evalkit/schemas/*.json
var Source embed.FS

// Version is the first 16 hex characters of a SHA-256 over the embedded
// files' paths and contents: it changes whenever any embedded file changes.
var Version = sourceVersion(Source)

func sourceVersion(fsys fs.FS) string {
	h := sha256.New()
	// WalkDir visits entries in lexical order, so the hash is stable.
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		h.Write([]byte(path))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
		return nil
	})
	if err != nil {
		// The embedded tree is fixed at build time; failing to read it is a
		// broken binary.
		panic("evalkit: reading embedded source: " + err.Error())
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
