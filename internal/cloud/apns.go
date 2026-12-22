package cloud

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// apnsTokenLife is how long one provider token is used. Apple refuses a token older than an
// hour, and one replaced more often than every 20 minutes.
const apnsTokenLife = 50 * time.Minute

// apnsHosts are Apple's push servers, by the environment a device token belongs to.
var apnsHosts = map[string]string{
	wire.PushProduction: "https://api.push.apple.com",
	wire.PushSandbox:    "https://api.sandbox.push.apple.com",
}

// APNsConfig is how the service signs in to Apple's push service and which app it pushes to.
type APNsConfig struct {
	// Key is the .p8 file Apple issued: a PEM PKCS #8 P-256 private key.
	Key []byte
	// KeyID is the key's id in the Apple developer account.
	KeyID string
	// TeamID is the Apple developer team the key belongs to.
	TeamID string
	// Topic is the bundle id of the app the notifications are for.
	Topic string
	// Now reads the time; nil means time.Now.
	Now func() time.Time
	// Client sends the requests; nil means one that speaks HTTP/2, as Apple requires.
	Client *http.Client
	// Hosts maps each environment to its push server; nil means Apple's.
	Hosts map[string]string
}

// APNs sends push notifications through Apple's push service over HTTP/2, signing in with a
// provider token made from the key. It is safe for concurrent use.
type APNs struct {
	key           *ecdsa.PrivateKey
	keyID, teamID string
	topic         string
	now           func() time.Time
	client        *http.Client
	hosts         map[string]string

	mu     sync.Mutex
	token  string
	issued time.Time
}

// NewAPNs checks the configuration and parses its key.
func NewAPNs(c APNsConfig) (*APNs, error) {
	if c.KeyID == "" || c.TeamID == "" || c.Topic == "" {
		return nil, errors.New("apns: the key id, team id and topic are required")
	}
	key, err := parseAPNsKey(c.Key)
	if err != nil {
		return nil, err
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: pushSendTimeout, Transport: http.DefaultTransport.(*http.Transport).Clone()}
	}
	if c.Hosts == nil {
		c.Hosts = apnsHosts
	}
	return &APNs{key: key, keyID: c.KeyID, teamID: c.TeamID, topic: c.Topic, now: c.Now, client: c.Client, hosts: c.Hosts}, nil
}

// parseAPNsKey reads a .p8 key. Its errors never quote the key.
func parseAPNsKey(p8 []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(p8)
	if block == nil {
		return nil, errors.New("apns: the key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("apns: the key is not PKCS #8: %w", err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("apns: the key is not a P-256 key")
	}
	return key, nil
}

// apnsPayload is the JSON Apple delivers to the app: the alert, a thread per repo, and the item
// the app opens when the notification is tapped.
type apnsPayload struct {
	APS struct {
		Alert struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		} `json:"alert"`
		ThreadID string `json:"thread-id"`
		Sound    string `json:"sound"`
	} `json:"aps"`
	Repo string `json:"repo"`
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func payloadOf(n Notification) apnsPayload {
	var p apnsPayload
	p.APS.Alert.Title, p.APS.Alert.Body = n.Title, n.Body
	p.APS.ThreadID, p.APS.Sound = n.Repo, "default"
	p.Repo, p.Kind, p.ID = n.Repo, n.Kind, n.ID
	return p
}

// Push sends one notification. A token Apple no longer accepts gives ErrDeviceGone.
func (a *APNs) Push(ctx context.Context, n Notification) error {
	host, ok := a.hosts[n.Environment]
	if !ok {
		return fmt.Errorf("apns: unknown environment %q", n.Environment)
	}
	body, err := json.Marshal(payloadOf(n))
	if err != nil {
		return fmt.Errorf("apns: encoding the payload: %w", err)
	}
	token, err := a.providerToken()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/3/device/"+n.Token, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("apns: %w", err)
	}
	req.Header.Set("Authorization", "bearer "+token)
	req.Header.Set("apns-topic", a.topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // its message would quote the device token
		}
		return fmt.Errorf("apns: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	return answerError(resp)
}

// answerError reads why Apple refused a notification.
func answerError(resp *http.Response) error {
	var answer struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&answer); err != nil {
		answer.Reason = "no readable reason"
	}
	err := fmt.Errorf("apns: %s: %s", resp.Status, answer.Reason)
	if resp.StatusCode == http.StatusGone || answer.Reason == "BadDeviceToken" || answer.Reason == "Unregistered" {
		return fmt.Errorf("%w (%w)", ErrDeviceGone, err)
	}
	return err
}

// providerToken returns the token the requests sign in with, made anew once it is
// apnsTokenLife old.
func (a *APNs) providerToken() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.token != "" && now.Sub(a.issued) < apnsTokenLife {
		return a.token, nil
	}
	token, err := signProviderToken(a.key, a.keyID, a.teamID, now)
	if err != nil {
		return "", err
	}
	a.token, a.issued = token, now
	return token, nil
}

// signProviderToken makes an ES256 JSON web token that says the team issued it at the time.
func signProviderToken(key *ecdsa.PrivateKey, keyID, teamID string, at time.Time) (string, error) {
	header, err := json.Marshal(struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}{"ES256", keyID})
	if err != nil {
		return "", fmt.Errorf("apns: encoding the token header: %w", err)
	}
	claims, err := json.Marshal(struct {
		Iss string `json:"iss"`
		Iat int64  `json:"iat"`
	}{teamID, at.Unix()})
	if err != nil {
		return "", fmt.Errorf("apns: encoding the token claims: %w", err)
	}
	enc := base64.RawURLEncoding
	signed := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", fmt.Errorf("apns: signing the token: %w", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signed + "." + enc.EncodeToString(sig), nil
}
