package remote

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"sync"
	"time"
)

// PairingTTL is how long a pairing code can be redeemed.
const PairingTTL = 5 * time.Minute

// MaxPairingAttempts is how many failed redemptions consume a code.
const MaxPairingAttempts = 5

// ErrBadCode means the pairing code is wrong, expired, used or was never made.
var ErrBadCode = errors.New("this pairing code is wrong or has expired; make a new one on your Mac")

// codeBytes is the size of a pairing code: 160 random bits, 32 base32 letters.
const codeBytes = 20

var codeEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// Pairing holds the one live pairing code. A new code replaces the old one; a code is used up by
// a successful redemption or by MaxPairingAttempts failed ones.
type Pairing struct {
	now func() time.Time

	mu       sync.Mutex
	code     string
	expires  time.Time
	attempts int
}

// NewPairing returns a pairing that reads the time from now.
func NewPairing(now func() time.Time) *Pairing {
	return &Pairing{now: now}
}

// New makes a fresh code, replacing any live one, and returns it with its expiry.
func (p *Pairing) New() (string, time.Time) {
	buf := make([]byte, codeBytes)
	_, _ = rand.Read(buf) // crypto/rand.Read never fails
	p.mu.Lock()
	defer p.mu.Unlock()
	p.code = codeEncoding.EncodeToString(buf)
	p.expires = p.now().Add(PairingTTL)
	p.attempts = 0
	return p.code, p.expires
}

// Redeem checks code and then runs verify (the GitHub check), holding the code for the whole
// call so two phones cannot redeem it at once. A wrong code returns ErrBadCode; an error from
// verify is returned as it is. Both count as a failed attempt unless counts says the error does
// not (GitHub could not be asked). The code is used up on success and on the last failed attempt.
func (p *Pairing) Redeem(code string, verify func() error, counts func(error) bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.code == "" || !p.now().Before(p.expires) {
		p.clear()
		return ErrBadCode
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(p.code)) != 1 {
		p.fail()
		return ErrBadCode
	}
	if err := verify(); err != nil {
		if counts(err) {
			p.fail()
		}
		return err
	}
	p.clear()
	return nil
}

func (p *Pairing) fail() {
	p.attempts++
	if p.attempts >= MaxPairingAttempts {
		p.clear()
	}
}

func (p *Pairing) clear() {
	p.code, p.expires, p.attempts = "", time.Time{}, 0
}
