package engine

import (
	"bytes"
	"testing"
)

func TestTrimRingStartsOnLineBoundary(t *testing.T) {
	line := append(bytes.Repeat([]byte("x"), 99), '\n')
	ring := bytes.Repeat(line, (ringCap/len(line))+50)
	got := trimRing(ring)
	if len(got) > ringCap {
		t.Fatalf("trimmed ring is %d bytes, over the cap %d", len(got), ringCap)
	}
	if !bytes.HasPrefix(got, line) {
		t.Fatalf("trimmed ring does not start at a line start: %q", got[:20])
	}
}

func TestAttachDetachesSlowSubscriberInsteadOfDroppingOutput(t *testing.T) {
	p := &Proc{subs: map[chan []byte]struct{}{}}
	p.ring = []byte("old")
	snap, ch, unsub := p.Attach()
	defer unsub()
	if string(snap) != "old" {
		t.Fatalf("snapshot = %q", snap)
	}
	// Nobody reads ch; overflow its buffer.
	for i := 0; i < cap(ch)+1; i++ {
		p.publish([]byte("x"))
	}
	n := 0
	for range ch {
		n++
	}
	if n != cap(ch) {
		t.Fatalf("read %d chunks before close, want %d", n, cap(ch))
	}
}
