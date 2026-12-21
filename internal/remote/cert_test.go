package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLoadOrCreateCert(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "remote")
	now := time.Unix(1_700_000_000, 0)
	ips := []net.IP{net.ParseIP("192.168.1.5"), net.ParseIP("100.64.0.7")}
	c, err := LoadOrCreateCert(dir, []string{"mac", "mac.local"}, ips, now)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "cert.pem"): 0o600, filepath.Join(dir, "key.pem"): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
	}
	leaf, err := x509.ParseCertificate(c.TLS.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(c.TLS.Certificate[0])
	if c.Fingerprint != hex.EncodeToString(sum[:]) || len(c.Fingerprint) != 64 {
		t.Fatalf("fingerprint %q", c.Fingerprint)
	}
	if !slices.Equal(leaf.DNSNames, []string{"mac", "mac.local"}) || len(leaf.IPAddresses) != 2 || !leaf.IPAddresses[1].Equal(ips[1]) {
		t.Fatalf("SANs %v %v", leaf.DNSNames, leaf.IPAddresses)
	}
	if pub, ok := leaf.PublicKey.(*ecdsa.PublicKey); !ok || pub.Curve != elliptic.P256() {
		t.Fatalf("key %T, want ECDSA P-256", leaf.PublicKey)
	}
	if years := leaf.NotAfter.Sub(now).Hours() / 24 / 365; years < 9.9 || years > 10.1 {
		t.Fatalf("valid for %.1f years", years)
	}

	again, err := LoadOrCreateCert(dir, []string{"other"}, nil, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if again.Fingerprint != c.Fingerprint {
		t.Fatal("the certificate was made again: paired phones would lose their pin")
	}
}

func TestLoadOrCreateCertTightensDirMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "remote")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateCert(dir, nil, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %o", info.Mode().Perm())
	}
}

func TestLoadOrCreateCertBrokenFiles(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(dir string) error
	}{
		{"key missing", func(dir string) error { return os.Remove(filepath.Join(dir, "key.pem")) }},
		{"cert garbled", func(dir string) error { return os.WriteFile(filepath.Join(dir, "cert.pem"), []byte("nope"), 0o600) }},
	} {
		dir := filepath.Join(t.TempDir(), "remote")
		if _, err := LoadOrCreateCert(dir, nil, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := tc.damage(dir); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateCert(dir, nil, nil, time.Now()); err == nil {
			t.Errorf("%s: no error; a half-broken pair must not be replaced silently", tc.name)
		}
	}
}

func TestAddressesHosts(t *testing.T) {
	a := Addresses{Names: []string{"mac", "mac.local"}, IPs: []net.IP{net.ParseIP("192.168.1.5"), net.ParseIP("fd7a:115c:a1e0::1")}}
	if got := a.Hosts(); !slices.Equal(got, []string{"mac.local", "192.168.1.5", "fd7a:115c:a1e0::1"}) {
		t.Fatalf("hosts %v", got)
	}
}

func TestUsableIP(t *testing.T) {
	for ip, want := range map[string]bool{
		"192.168.1.5": true, "100.101.102.103": true, "fd7a:115c:a1e0::1": true,
		"127.0.0.1": false, "::1": false, "fe80::1": false, "169.254.1.1": false, "0.0.0.0": false, "224.0.0.1": false,
	} {
		if got := usable(net.ParseIP(ip)); got != want {
			t.Errorf("%s: usable %v, want %v", ip, got, want)
		}
	}
}

func TestLocalAddresses(t *testing.T) {
	a := LocalAddresses()
	for _, ip := range a.IPs {
		if !usable(ip) {
			t.Errorf("unusable address %s listed", ip)
		}
	}
	if len(a.Names) == 2 && a.Names[1] != a.Names[0]+".local" {
		t.Errorf("names %v", a.Names)
	}
}
