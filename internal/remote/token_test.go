package remote

import (
	"encoding/base64"
	"testing"
)

func TestDeviceToken(t *testing.T) {
	a, b := NewDeviceToken(), NewDeviceToken()
	raw, err := base64.RawURLEncoding.DecodeString(a)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %q: %d bytes, %v", a, len(raw), err)
	}
	if a == b {
		t.Fatal("two tokens were the same")
	}
	if h := HashToken(a); len(h) != 64 || h == a || h != HashToken(a) || h == HashToken(b) {
		t.Fatalf("hash %q", h)
	}
}
