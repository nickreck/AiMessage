package cloud

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/cloud/ghauth"
	"github.com/nickreck/guild/internal/cloud/wire"
)

func (s *Server) adminSummary(w http.ResponseWriter, r *http.Request) error {
	sum, err := s.store.adminSummary(r.Context(), s.now())
	if err != nil {
		return fmt.Errorf("admin summary: %w", err)
	}
	writeJSON(w, http.StatusOK, sum)
	return nil
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) error {
	users, err := s.store.adminUsers(r.Context(), s.now(), maxAdminUsers)
	if err != nil {
		return fmt.Errorf("admin users: %w", err)
	}
	writeJSON(w, http.StatusOK, users)
	return nil
}

// maxSignInPoll is the largest sign-in poll body: a device code is a few dozen bytes.
const maxSignInPoll = 1 << 10

// signInStates is the wire name of each device flow status.
var signInStates = map[ghauth.DeviceStatus]string{
	ghauth.DevicePending:  wire.SignInPending,
	ghauth.DeviceSlowDown: wire.SignInSlowDown,
	ghauth.DeviceSignedIn: wire.SignInDone,
	ghauth.DeviceExpired:  wire.SignInExpired,
	ghauth.DeviceDenied:   wire.SignInDenied,
}

// adminSignIn starts a GitHub device flow for the dashboard, with the service's own OAuth app.
func (s *Server) adminSignIn(w http.ResponseWriter, r *http.Request) error {
	dc, err := s.device.Start(r.Context())
	if err != nil {
		return relayError(err)
	}
	writeJSON(w, http.StatusOK, wire.AdminSignIn{DeviceCode: dc.DeviceCode, UserCode: dc.UserCode,
		VerificationURI: dc.VerificationURI, ExpiresIn: wholeSeconds(dc.ExpiresIn), Interval: wholeSeconds(dc.Interval)})
	return nil
}

// adminSignInPoll asks GitHub once whether the dashboard's device code was entered. Only the
// device code is read from the body: the OAuth app is always the service's own.
func (s *Server) adminSignInPoll(w http.ResponseWriter, r *http.Request) error {
	var in wire.AdminSignInPoll
	if err := readBody(w, r, &in, bodyRules{max: maxSignInPoll}); err != nil {
		return err
	}
	if strings.TrimSpace(in.DeviceCode) == "" {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "no device_code")
	}
	p, err := s.device.Poll(r.Context(), in.DeviceCode)
	if err != nil {
		return relayError(err)
	}
	writeJSON(w, http.StatusOK, wire.AdminSignInState{Status: signInStates[p.Status],
		AccessToken: p.Token.AccessToken, Interval: wholeSeconds(p.Interval)})
	return nil
}

// relayError answers GitHub's refusal of a sign-in request as a 400 with its reason; GitHub
// unreachable stays a 503.
func relayError(err error) error {
	if errors.Is(err, ghauth.ErrRefused) {
		return badRequest(err)
	}
	return err
}

func wholeSeconds(d time.Duration) int64 { return int64(d / time.Second) }
