package cloudsync

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/skills"
)

// Token is the GitHub App user token the daemon signs in to the cloud with, and the refresh
// token that renews it. A zero expiry means the token does not expire.
type Token struct {
	AccessToken      string    `json:"access_token"`
	ExpiresAt        time.Time `json:"expires_at,omitzero"`
	RefreshToken     string    `json:"refresh_token,omitempty"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at,omitzero"`
}

// expired reports whether the token is past, or within margin of, its expiry at now.
func (t Token) expired(now time.Time, margin time.Duration) bool {
	return !t.ExpiresAt.IsZero() && !now.Add(margin).Before(t.ExpiresAt)
}

// canRefresh reports whether the refresh token is there and still valid at now.
func (t Token) canRefresh(now time.Time) bool {
	return t.RefreshToken != "" && (t.RefreshExpiresAt.IsZero() || now.Before(t.RefreshExpiresAt))
}

// TokenStore keeps the signed-in Token. Only the daemon reads it; no API returns it.
type TokenStore interface {
	// Load returns the token, and false when there is none.
	Load() (Token, bool, error)
	Save(Token) error
	// Clear removes the token; clearing when there is none is not an error.
	Clear() error
}

// KeychainService and keychainAccount name the one Keychain item that holds the token.
const (
	KeychainService = "Guild cloud"
	keychainAccount = "token"
)

// keychainItems is the part of skills.ServiceKeychain the token store uses.
type keychainItems interface {
	Get(account string) (string, error)
	Set(account, value string) error
	Delete(account string) error
}

// KeychainTokens keeps the token in the macOS login Keychain, as one item (compact JSON) of the
// service "Guild cloud".
func KeychainTokens() TokenStore {
	return keychainTokens{skills.NewKeychainService(KeychainService)}
}

type keychainTokens struct{ items keychainItems }

func (k keychainTokens) Load() (Token, bool, error) {
	raw, err := k.items.Get(keychainAccount)
	if errors.Is(err, skills.ErrNotSet) {
		return Token{}, false, nil
	}
	if err != nil {
		return Token{}, false, err
	}
	var t Token
	if err := json.Unmarshal([]byte(raw), &t); err != nil || t.AccessToken == "" {
		return Token{}, false, fmt.Errorf("the saved cloud sign-in is unreadable; sign in again")
	}
	return t, true, nil
}

func (k keychainTokens) Save(t Token) error {
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return k.items.Set(keychainAccount, string(raw))
}

func (k keychainTokens) Clear() error { return k.items.Delete(keychainAccount) }

// MemTokens is an in-memory TokenStore for tests; it never touches the Keychain.
type MemTokens struct {
	mu  sync.Mutex
	tok *Token
}

func (m *MemTokens) Load() (Token, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tok == nil {
		return Token{}, false, nil
	}
	return *m.tok, true, nil
}

func (m *MemTokens) Save(t Token) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tok = &t
	return nil
}

func (m *MemTokens) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tok = nil
	return nil
}
