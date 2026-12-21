package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// certValidity is how long the self-signed certificate is valid.
const certValidity = 10 * 365 * 24 * time.Hour

// Cert is the remote listener's TLS certificate and the fingerprint phones pin.
type Cert struct {
	TLS tls.Certificate
	// Fingerprint is the lowercase hex SHA-256 of the certificate's DER bytes.
	Fingerprint string
}

// LoadOrCreateCert reads the certificate and key in dir, or makes a self-signed ECDSA P-256 pair
// valid for ten years with names and ips as its subject alternative names and stores it there.
// dir is made 0700 and the files 0600; a pair already there is kept as it is, so the
// fingerprint paired phones pin does not change.
func LoadOrCreateCert(dir string, names []string, ips []net.IP, now time.Time) (Cert, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Cert{}, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return Cert{}, err
	}
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	certPEM, certErr := os.ReadFile(certPath)
	keyPEM, keyErr := os.ReadFile(keyPath)
	if errors.Is(certErr, os.ErrNotExist) && errors.Is(keyErr, os.ErrNotExist) {
		var err error
		if certPEM, keyPEM, err = newCert(names, ips, now); err != nil {
			return Cert{}, err
		}
		if err := writePrivate(keyPath, keyPEM); err != nil {
			return Cert{}, err
		}
		if err := writePrivate(certPath, certPEM); err != nil {
			return Cert{}, err
		}
	} else if certErr != nil || keyErr != nil {
		return Cert{}, fmt.Errorf("reading the remote access certificate: %w", errors.Join(certErr, keyErr))
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return Cert{}, fmt.Errorf("reading the remote access certificate: %w", err)
	}
	return Cert{TLS: pair, Fingerprint: Fingerprint(pair.Certificate[0])}, nil
}

// Fingerprint is the lowercase hex SHA-256 of a DER certificate, the pin phones compare.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func newCert(names []string, ips []net.IP, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Guild remote access"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(certValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     names,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), nil
}

// writePrivate writes a file only its owner can read.
func writePrivate(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600) // WriteFile keeps the mode of a file that was already there
}
