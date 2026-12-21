package remote

import (
	"errors"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/remote/remotetest"
)

var errGitHub = errors.New("github said no")

func pass() error { return nil }

func failGitHub() error { return errGitHub }

func always(error) bool { return true }

func TestPairingCode(t *testing.T) {
	p := NewPairing(remotetest.NewClock().Now)
	code, expires := p.New()
	raw, err := codeEncoding.DecodeString(code)
	if err != nil || len(raw)*8 < 128 {
		t.Fatalf("code %q: %d bits, %v", code, len(raw)*8, err)
	}
	if want := p.now().Add(PairingTTL); !expires.Equal(want) {
		t.Fatalf("expires %v, want %v", expires, want)
	}
	if other, _ := p.New(); other == code {
		t.Fatal("two codes were the same")
	}
}

func TestPairingRedeemOnce(t *testing.T) {
	p := NewPairing(remotetest.NewClock().Now)
	code, _ := p.New()
	if err := p.Redeem(code, pass, always); err != nil {
		t.Fatal(err)
	}
	if err := p.Redeem(code, pass, always); !errors.Is(err, ErrBadCode) {
		t.Fatalf("reused code: %v", err)
	}
}

func TestPairingNewCodeReplacesOld(t *testing.T) {
	p := NewPairing(remotetest.NewClock().Now)
	old, _ := p.New()
	code, _ := p.New()
	if err := p.Redeem(old, pass, always); !errors.Is(err, ErrBadCode) {
		t.Fatalf("replaced code: %v", err)
	}
	if err := p.Redeem(code, pass, always); err != nil {
		t.Fatal(err)
	}
}

func TestPairingExpires(t *testing.T) {
	clock := remotetest.NewClock()
	p := NewPairing(clock.Now)
	code, _ := p.New()
	clock.Add(PairingTTL)
	verified := false
	if err := p.Redeem(code, func() error { verified = true; return nil }, always); !errors.Is(err, ErrBadCode) {
		t.Fatalf("expired code: %v", err)
	}
	if verified {
		t.Fatal("GitHub was asked about an expired code")
	}
	if err := (NewPairing(clock.Now)).Redeem("", pass, always); !errors.Is(err, ErrBadCode) {
		t.Fatalf("no code made: %v", err)
	}
}

func TestPairingFailedAttemptsConsumeCode(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(p *Pairing, code string) error
		want error
	}{
		{"wrong code", func(p *Pairing, code string) error { return p.Redeem(code+"X", pass, always) }, ErrBadCode},
		{"failed GitHub check", func(p *Pairing, code string) error { return p.Redeem(code, failGitHub, always) }, errGitHub},
	} {
		// failures fails n times and then tries the right code with a passing check.
		failures := func(n int) error {
			p := NewPairing(remotetest.NewClock().Now)
			code, _ := p.New()
			for i := 1; i <= n; i++ {
				if err := tc.fail(p, code); !errors.Is(err, tc.want) {
					t.Fatalf("%s, attempt %d: %v", tc.name, i, err)
				}
			}
			return p.Redeem(code, pass, always)
		}
		if err := failures(MaxPairingAttempts - 1); err != nil {
			t.Fatalf("%s: after %d failures: %v", tc.name, MaxPairingAttempts-1, err)
		}
		if err := failures(MaxPairingAttempts); !errors.Is(err, ErrBadCode) {
			t.Fatalf("%s: code still usable after %d failures: %v", tc.name, MaxPairingAttempts, err)
		}
	}
}

func TestPairingUncountedErrorKeepsCode(t *testing.T) {
	p := NewPairing(remotetest.NewClock().Now)
	code, _ := p.New()
	never := func(error) bool { return false }
	for range MaxPairingAttempts + 1 {
		if err := p.Redeem(code, failGitHub, never); !errors.Is(err, errGitHub) {
			t.Fatal(err)
		}
	}
	if err := p.Redeem(code, pass, always); err != nil {
		t.Fatalf("errors that do not count used up the code: %v", err)
	}
}

func TestPairingSeesClockAtRedeem(t *testing.T) {
	clock := remotetest.NewClock()
	p := NewPairing(clock.Now)
	code, _ := p.New()
	clock.Add(PairingTTL - time.Second)
	if err := p.Redeem(code, pass, always); err != nil {
		t.Fatalf("just before expiry: %v", err)
	}
}
