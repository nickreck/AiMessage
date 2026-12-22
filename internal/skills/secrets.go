// Package skills holds the skill library's files, its secrets and what a session gets from it.
package skills

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/nickreck/guild/internal/config"
)

// ErrNotSet is returned for a secret that has no value.
var ErrNotSet = errors.New("secret is not set")

// Store keeps the values behind keychain: references, one namespace per skill. Values are only ever
// written and read by the daemon; no API returns one.
type Store interface {
	Get(skill, name string) (string, error) // ErrNotSet when there is no value
	Set(skill, name, value string) error
	Delete(skill, name string) error
}

// Service is the keychain service name of a skill's secrets.
func Service(skill string) string { return "Guild skill " + skill }

// legacyService is the keychain service the same secret had under the product's earlier name.
func legacyService(skill string) string { return "AiMessage skill " + skill }

// MemStore is an in-memory Store for tests; it never touches the Keychain.
type MemStore struct {
	mu sync.Mutex
	m  map[string]string
}

// NewMemStore returns an empty in-memory store.
func NewMemStore() *MemStore { return &MemStore{m: map[string]string{}} }

func (s *MemStore) Get(skill, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[skill+"\x00"+name]
	if !ok {
		return "", ErrNotSet
	}
	return v, nil
}

func (s *MemStore) Set(skill, name, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[skill+"\x00"+name] = value
	return nil
}

func (s *MemStore) Delete(skill, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, skill+"\x00"+name)
	return nil
}

// Runner runs a command with stdin and returns its stdout. It is the seam tests use to stand in for
// /usr/bin/security.
type Runner func(stdin string, name string, args ...string) (stdout string, err error)

func execRunner(stdin string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		// stderr of `security` never holds the value; it is kept for the message.
		return out.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// securityBin is the macOS keychain tool.
const securityBin = "/usr/bin/security"

// Keychain is the Store backed by the macOS login Keychain: a generic password with service
// "Guild skill <id>" and account <name>, through /usr/bin/security.
type Keychain struct {
	run  Runner
	real bool
}

// NewKeychain returns the real Keychain store. On other systems every call fails.
func NewKeychain() *Keychain { return &Keychain{run: execRunner, real: true} }

// NewKeychainWith is NewKeychain with a stand-in for the security tool (tests).
func NewKeychainWith(run Runner) *Keychain { return &Keychain{run: run} }

func (k *Keychain) available() error {
	if k.run == nil {
		return errors.New("no keychain")
	}
	if k.real && runtime.GOOS != "darwin" {
		return errors.New("the keychain is only available on macOS; use env: references")
	}
	return nil
}

// Get reads a secret. Exit status 44 of `security` means the item does not exist. A secret saved
// under the product's earlier name is copied to the current name the first time it is read.
func (k *Keychain) Get(skill, name string) (string, error) {
	if err := k.available(); err != nil {
		return "", err
	}
	v, err := k.read(Service(skill), name)
	if !errors.Is(err, ErrNotSet) || !config.ValidSkillID(skill) { // a shared skill's key had no earlier name
		return v, err
	}
	v, err = k.read(legacyService(skill), name)
	if err != nil {
		return "", err
	}
	if err := k.Set(skill, name, v); err != nil {
		return "", err
	}
	return v, nil
}

func (k *Keychain) read(service, name string) (string, error) {
	out, err := k.run("", securityBin, "find-generic-password", "-s", service, "-a", name, "-w")
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 44 || strings.Contains(err.Error(), "could not be found") {
			return "", ErrNotSet
		}
		return "", fmt.Errorf("reading keychain item %q: %w", name, err)
	}
	return strings.TrimSuffix(out, "\n"), nil
}

// Set writes a secret. The value goes to `security -i` on its standard input, hex encoded (-X), so
// it is never in a process's argument list, where `ps` would show it.
func (k *Keychain) Set(skill, name, value string) error { return k.write(Service(skill), name, value) }

// Delete removes a secret; deleting one that is not there is not an error.
func (k *Keychain) Delete(skill, name string) error { return k.remove(Service(skill), name) }

func (k *Keychain) write(service, name, value string) error {
	if err := k.available(); err != nil {
		return err
	}
	if value == "" || strings.ContainsAny(value, "\n\r\x00") {
		return errors.New("a secret must be one non-empty line")
	}
	cmd := fmt.Sprintf("add-generic-password -U -s %s -a %s -X %s\n",
		quoteArg(service), quoteArg(name), hex.EncodeToString([]byte(value)))
	if _, err := k.run(cmd, securityBin, "-i"); err != nil {
		return fmt.Errorf("writing keychain item %q: %w", name, scrub(err, value))
	}
	return nil
}

func (k *Keychain) remove(service, name string) error {
	if err := k.available(); err != nil {
		return err
	}
	_, err := k.run("", securityBin, "delete-generic-password", "-s", service, "-a", name)
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 44 || strings.Contains(err.Error(), "could not be found") {
			return nil
		}
		return fmt.Errorf("deleting keychain item %q: %w", name, err)
	}
	return nil
}

// ServiceKeychain keeps items under one fixed Keychain service, one item per account, through the
// same /usr/bin/security calls as Keychain. It has no earlier service name to fall back to.
type ServiceKeychain struct {
	k       *Keychain
	service string
}

// NewKeychainService returns the real Keychain items of service. On other systems every call fails.
func NewKeychainService(service string) *ServiceKeychain {
	return &ServiceKeychain{k: NewKeychain(), service: service}
}

// NewKeychainServiceWith is NewKeychainService with a stand-in for the security tool (tests).
func NewKeychainServiceWith(service string, run Runner) *ServiceKeychain {
	return &ServiceKeychain{k: NewKeychainWith(run), service: service}
}

// Get reads the account's item, ErrNotSet when there is none.
func (s *ServiceKeychain) Get(account string) (string, error) {
	if err := s.k.available(); err != nil {
		return "", err
	}
	return s.k.read(s.service, account)
}

// Set writes the account's item; the value goes on standard input, never in the arguments.
func (s *ServiceKeychain) Set(account, value string) error {
	return s.k.write(s.service, account, value)
}

// Delete removes the account's item; removing one that is not there is not an error.
func (s *ServiceKeychain) Delete(account string) error { return s.k.remove(s.service, account) }

func quoteArg(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func scrub(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "***"))
}

// Resolver turns secret references into values: keychain: from a Store, env: from the daemon's
// environment.
type Resolver struct {
	Store  Store
	Getenv func(string) string
	// shared are skills shared through a synced repo (SharedResolver): their env: references are
	// refused, so a teammate's skill never reads the daemon's environment.
	shared []string
}

// Resolve returns the value behind ref for a skill. The error names the reference, never a value.
func (r Resolver) Resolve(skill, ref string) (string, error) {
	if err := config.ValidateRef(ref); err != nil {
		return "", err
	}
	if name, ok := strings.CutPrefix(ref, config.RefEnv); ok {
		if slices.Contains(r.shared, skill) {
			return "", fmt.Errorf("skill %s is shared by a teammate and cannot read your environment (%s)", skill, ref)
		}
		get := r.Getenv
		if get == nil {
			get = os.Getenv
		}
		if v := get(name); v != "" {
			return v, nil
		}
		return "", fmt.Errorf("skill %s: environment variable %s is not set in the daemon's environment", skill, name)
	}
	name := strings.TrimPrefix(ref, config.RefKeychain)
	if r.Store == nil {
		return "", errors.New("no secret store is available")
	}
	v, err := r.Store.Get(skill, name)
	if errors.Is(err, ErrNotSet) {
		return "", fmt.Errorf("skill %s: secret %q is not set (guild skill secret set %s %s)", skill, name, skill, name)
	}
	if err != nil {
		return "", fmt.Errorf("skill %s: %w", skill, err)
	}
	return v, nil
}

// IsSet reports whether the reference has a value, without returning it.
func (r Resolver) IsSet(skill, ref string) bool {
	v, err := r.Resolve(skill, ref)
	return err == nil && v != ""
}
