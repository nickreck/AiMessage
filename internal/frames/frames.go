// Package frames is the terminal attach byte protocol.
//
// A frame is a type byte, a big-endian uint32 length, and that many payload
// bytes. Daemon to client: 'Z' size the snapshot was drawn at (as 'R'), 'S' snapshot, 'O' output, 'X' exit (int32 code).
// Client to daemon: 'I' input, 'R' resize (two big-endian uint16: cols, rows).
package frames

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxPayload is the largest accepted frame body (1 MiB).
const MaxPayload = 1 << 20

// OutChunk is the size used when splitting PTY output.
const OutChunk = 32 << 10

var (
	// ErrTooBig is returned when a frame exceeds MaxPayload.
	ErrTooBig = errors.New("frame exceeds 1MiB")
	// ErrShort is returned when a resize payload is the wrong size.
	ErrShort = errors.New("short resize frame")
)

// Write sends one frame.
func Write(w io.Writer, typ byte, payload []byte) error {
	if len(payload) > MaxPayload {
		return ErrTooBig
	}
	var hdr [5]byte
	hdr[0] = typ
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

// Read returns the next frame.
func Read(r io.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > MaxPayload {
		return 0, nil, ErrTooBig
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	return hdr[0], buf, nil
}

// ResizePayload encodes a terminal size.
func ResizePayload(cols, rows int) []byte {
	var b [4]byte
	binary.BigEndian.PutUint16(b[0:], uint16(cols))
	binary.BigEndian.PutUint16(b[2:], uint16(rows))
	return b[:]
}

// ParseResize decodes a resize payload.
func ParseResize(p []byte) (cols, rows int, err error) {
	if len(p) != 4 {
		return 0, 0, fmt.Errorf("%w: %d bytes", ErrShort, len(p))
	}
	return int(binary.BigEndian.Uint16(p[0:2])), int(binary.BigEndian.Uint16(p[2:4])), nil
}

// ExitPayload encodes a process exit code.
func ExitPayload(code int) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(int32(code)))
	return b[:]
}

// ParseExit decodes an exit frame.
func ParseExit(p []byte) (int, error) {
	if len(p) != 4 {
		return 0, ErrShort
	}
	return int(int32(binary.BigEndian.Uint32(p))), nil
}
