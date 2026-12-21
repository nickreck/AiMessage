package daemon

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/remote"
	"github.com/nickreck/guild/internal/store"
)

// RemoteSettingsRequest changes remote access; fields left out keep their value.
type RemoteSettingsRequest struct {
	Enabled *bool `json:"enabled,omitempty"`
	// Port is remote_port, 0 to 65535 (0 picks a free port).
	Port *int `json:"port,omitempty"`
	// GitHubLogins replace remote_github_logins; empty means the Mac's own gh account.
	GitHubLogins *[]string `json:"github_logins,omitempty"`
}

// RemotePairing is a fresh pairing code with everything a phone needs to reach and trust this Mac.
type RemotePairing struct {
	Code        string    `json:"code"`
	ExpiresAt   time.Time `json:"expires_at"`
	Fingerprint string    `json:"fingerprint"`
	Port        int       `json:"port"`
	Hosts       []string  `json:"hosts"`
	// URL is all of it as guild://pair?v=1&code=…&fp=…&port=…&h=host1,host2, for a QR code.
	URL string `json:"url"`
}

// RemotePairRequest redeems a pairing code; the phone's GitHub token is in X-GitHub-Token.
type RemotePairRequest struct {
	Code       string `json:"code"`
	DeviceName string `json:"device_name"`
}

// RemotePairReply is the new device. Token is the device token, sent this once only.
type RemotePairReply struct {
	DeviceID    string `json:"device_id"`
	Token       string `json:"token"`
	GitHubLogin string `json:"github_login"`
}

// RemoteDeviceList is the paired devices that are not revoked, newest first.
type RemoteDeviceList struct {
	Devices []store.RemoteDevice `json:"devices"`
}

// maxDeviceName is the longest device name kept, in characters.
const maxDeviceName = 64

// remoteDevicesEvent tells the app the list of paired devices changed.
const remoteDevicesEvent = "remote_devices"

func (s *Server) getRemote(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ra := s.remoteState()
	ra.mu.Lock()
	defer ra.mu.Unlock()
	writeJSON(w, http.StatusOK, ra.statusLocked(cfg))
}

// setRemote changes the remote settings and starts or stops the listener to match. Turning it on
// with no allowed accounts needs the Mac's gh login; without one nothing is saved. A port that
// cannot be listened on is saved and reported in listen_error.
func (s *Server) setRemote(w http.ResponseWriter, r *http.Request) {
	var req RemoteSettingsRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ra := s.remoteState()
	ra.mu.Lock()
	defer ra.mu.Unlock()
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Enabled != nil {
		cfg.RemoteEnabled = *req.Enabled
	}
	if req.Port != nil {
		cfg.RemotePort = *req.Port
	}
	if req.GitHubLogins != nil {
		cfg.RemoteGitHubLogins = cleanLogins(*req.GitHubLogins)
	}
	if err := config.Validate(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var allowed []string
	if cfg.RemoteEnabled {
		if allowed, err = ra.allowedLogins(cfg); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.applyRemoteLocked(cfg, allowed)
	writeJSON(w, http.StatusOK, ra.statusLocked(cfg))
}

// remotePairingCode makes a new pairing code, replacing any live one. 409 unless remote access is
// listening.
func (s *Server) remotePairingCode(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ra := s.remoteState()
	ra.mu.Lock()
	st := ra.statusLocked(cfg)
	ra.mu.Unlock()
	if !st.Listening {
		writeErr(w, http.StatusConflict, "Turn on remote access first.")
		return
	}
	code, expires := ra.pairing.New()
	writeJSON(w, http.StatusOK, RemotePairing{
		Code: code, ExpiresAt: expires, Fingerprint: st.Fingerprint, Port: st.Port, Hosts: st.Hosts,
		URL: pairingURL(code, st.Fingerprint, st.Port, st.Hosts),
	})
}

// pairingURL is the guild://pair link a phone scans.
func pairingURL(code, fingerprint string, port int, hosts []string) string {
	escaped := make([]string, len(hosts))
	for i, h := range hosts {
		escaped[i] = url.QueryEscape(h)
	}
	return "guild://pair?v=1&code=" + url.QueryEscape(code) + "&fp=" + fingerprint +
		"&port=" + strconv.Itoa(port) + "&h=" + strings.Join(escaped, ",")
}

// remotePair redeems a pairing code from a phone signed in with GitHub, over the remote listener
// only. A wrong, expired or used code is 403; a GitHub sign-in that does not pass is 401 and, like
// a wrong code, counts as one of the code's attempts; GitHub not answering is 503 and does not.
func (s *Server) remotePair(w http.ResponseWriter, r *http.Request) {
	if !fromRemote(r.Context()) {
		writeErr(w, http.StatusNotFound, "pairing is only for phones, over remote access")
		return
	}
	var req RemotePairRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ghToken := r.Header.Get("X-GitHub-Token")
	ra := s.remoteState()
	var login string
	err := ra.pairing.Redeem(req.Code, func() error {
		var err error
		login, err = ra.checker.Check(r.Context(), ghToken)
		return err
	}, func(err error) bool { return errors.Is(err, remote.ErrGitHubRejected) })
	if errors.Is(err, remote.ErrBadCode) {
		writeJSON(w, http.StatusForbidden, RemoteAuthError{Error: err.Error(), Part: remotePartCode})
		return
	}
	if !writeGitHubErr(w, err) {
		return
	}
	token := remote.NewDeviceToken()
	dev, err := s.store.AddRemoteDevice(deviceName(req.DeviceName), login, remote.HashToken(token), ra.now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.bus.Publish(events.Event{Type: remoteDevicesEvent})
	writeJSON(w, http.StatusOK, RemotePairReply{DeviceID: dev.ID, Token: token, GitHubLogin: dev.GitHubLogin})
}

// deviceName is the name a phone gave, trimmed and cut to maxDeviceName characters, or "Phone".
func deviceName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "Phone"
	}
	if utf8.RuneCountInString(name) > maxDeviceName {
		name = string([]rune(name)[:maxDeviceName])
	}
	return name
}

func (s *Server) remoteDevices(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.RemoteDevices()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, RemoteDeviceList{Devices: list})
}

// revokeRemoteDevice revokes a device and ends its requests in flight, events streams included.
func (s *Server) revokeRemoteDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ra := s.remoteState()
	if err := s.store.RevokeRemoteDevice(id, ra.now()); errors.Is(err, store.ErrNoDevice) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ra.endDevice(id)
	s.bus.Publish(events.Event{Type: remoteDevicesEvent})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
