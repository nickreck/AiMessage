package remote

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// NewDeviceToken returns a fresh device token: 32 random bytes, base64url without padding. It is
// given to the phone once; only its HashToken is stored.
func NewDeviceToken() string {
	buf := make([]byte, 32)
	_, _ = rand.Read(buf) // crypto/rand.Read never fails
	return base64.RawURLEncoding.EncodeToString(buf)
}

// HashToken is the hex SHA-256 of a device token, the form it is stored and looked up in.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
