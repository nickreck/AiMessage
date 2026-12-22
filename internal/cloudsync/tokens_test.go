package cloudsync

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/skills"
)

// memItems stands in for the Keychain items of one service.
type memItems map[string]string

func (m memItems) Get(account string) (string, error) {
	v, ok := m[account]
	if !ok {
		return "", skills.ErrNotSet
	}
	return v, nil
}

func (m memItems) Set(account, value string) error {
	m[account] = value
	return nil
}

func (m memItems) Delete(account string) error {
	delete(m, account)
	return nil
}

func TestKeychainTokensKeepOneItem(t *testing.T) {
	items := memItems{}
	k := keychainTokens{items}
	if _, ok, err := k.Load(); ok || err != nil {
		t.Fatalf("no token yet: %v %v", ok, err)
	}
	want := Token{AccessToken: "ghu_a", ExpiresAt: time.Unix(1_800_000_000, 0).UTC(), RefreshToken: "ghr_b", RefreshExpiresAt: time.Unix(1_900_000_000, 0).UTC()}
	if err := k.Save(want); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || strings.Contains(items[keychainAccount], "\n") {
		t.Fatalf("items %v, want one single-line item", items)
	}
	got, ok, err := k.Load()
	if err != nil || !ok || got != want {
		t.Fatalf("loaded %+v %v %v, want %+v", got, ok, err, want)
	}
	if err := k.Clear(); err != nil || len(items) != 0 {
		t.Fatalf("clear: %v, items %v", err, items)
	}
	items[keychainAccount] = "not json"
	if _, _, err := k.Load(); err == nil || !strings.Contains(err.Error(), "sign in again") {
		t.Errorf("an unreadable item: %v", err)
	}
}

func TestTokenExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	if (Token{AccessToken: "a"}).expired(now, time.Minute) {
		t.Error("a token with no expiry expired")
	}
	tok := Token{AccessToken: "a", ExpiresAt: now.Add(30 * time.Second)}
	if !tok.expired(now, time.Minute) || tok.expired(now, 10*time.Second) {
		t.Error("the margin is not applied")
	}
	if (Token{RefreshToken: "r", RefreshExpiresAt: now}).canRefresh(now) || !(Token{RefreshToken: "r"}).canRefresh(now) || (Token{}).canRefresh(now) {
		t.Error("canRefresh")
	}
}
