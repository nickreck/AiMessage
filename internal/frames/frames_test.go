package frames

import (
	"bytes"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	payload := []byte("hello")
	if err := Write(&buf, 'O', payload); err != nil {
		t.Fatal(err)
	}
	typ, got, err := Read(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if typ != 'O' || string(got) != "hello" {
		t.Fatalf("got %c %q", typ, got)
	}
	cols, rows, err := ParseResize(ResizePayload(80, 24))
	if err != nil || cols != 80 || rows != 24 {
		t.Fatalf("resize %d %d %v", cols, rows, err)
	}
	code, err := ParseExit(ExitPayload(-1))
	if err != nil || code != -1 {
		t.Fatalf("exit %d %v", code, err)
	}
}

func TestTooBig(t *testing.T) {
	var buf bytes.Buffer
	err := Write(&buf, 'O', make([]byte, MaxPayload+1))
	if err != ErrTooBig {
		t.Fatalf("got %v", err)
	}
}
