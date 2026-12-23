package cloud

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/cloud/admin"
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

// adminDashboard renders the statistics for the dashboard page: the summary and the users, as
// the two JSON routes answer them.
func (s *Server) adminDashboard(w http.ResponseWriter, r *http.Request) error {
	if err := fromAdminPage(r); err != nil {
		return err
	}
	now := s.now()
	sum, err := s.store.adminSummary(r.Context(), now)
	if err != nil {
		return fmt.Errorf("admin summary: %w", err)
	}
	users, err := s.store.adminUsers(r.Context(), now, maxAdminUsers)
	if err != nil {
		return fmt.Errorf("admin users: %w", err)
	}
	return admin.Dashboard(w, sum, users)
}

// fromAdminPage refuses a request htmx did not send. The header it needs makes a browser ask
// first before sending it from another site, so no other page can post a form to these routes.
func fromAdminPage(r *http.Request) error {
	if r.Header.Get("HX-Request") != "true" {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "this route answers only the admin page")
	}
	return nil
}

// maxSignInPoll is the largest sign-in poll body: a device code is a few dozen bytes.
const maxSignInPoll = 1 << 10

// The poll intervals the page may be told to wait. GitHub asks for 5 seconds; slowDownStep is
// what a slow_down without an interval adds, as the device flow says.
const (
	shortestPoll = 5 * time.Second
	longestPoll  = time.Minute
	slowDownStep = 5 * time.Second
)

// pollEvery keeps a poll interval between shortestPoll and longestPoll.
func pollEvery(d time.Duration) time.Duration { return min(max(d, shortestPoll), longestPoll) }

// nextPoll is how long the page waits before it asks again after p: what GitHub said, else
// longer after a slow_down, else as before.
func nextPoll(p ghauth.DevicePoll, current time.Duration) time.Duration {
	switch {
	case p.Interval > 0:
		return pollEvery(p.Interval)
	case p.Status == ghauth.DeviceSlowDown:
		return pollEvery(current + slowDownStep)
	}
	return current
}

// signInEnds is what the page says when a sign-in cannot go on.
var signInEnds = map[ghauth.DeviceStatus]string{
	ghauth.DeviceExpired: admin.SignInExpired,
	ghauth.DeviceDenied:  admin.SignInDenied,
}

// adminSignIn starts a GitHub device flow for the dashboard, with the service's own OAuth app,
// and answers the code card.
func (s *Server) adminSignIn(w http.ResponseWriter, r *http.Request) error {
	if err := fromAdminPage(r); err != nil {
		return err
	}
	dc, err := s.device.Start(r.Context())
	if err != nil {
		return relayError(err)
	}
	return admin.SignInStarted(w, admin.SignInCode{DeviceCode: dc.DeviceCode, UserCode: dc.UserCode,
		VerificationURI: dc.VerificationURI, Interval: pollEvery(dc.Interval)})
}

// adminSignInPoll asks GitHub once whether the dashboard's device code was entered. Only the
// device code and the page's poll interval are read from the form: the OAuth app is always the
// service's own. The token goes back only in the HX-Trigger header the page reads, never in the
// body.
func (s *Server) adminSignInPoll(w http.ResponseWriter, r *http.Request) error {
	if err := fromAdminPage(r); err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSignInPoll)
	if err := r.ParseForm(); err != nil {
		return bodyError(err, maxSignInPoll, "bad form")
	}
	code := strings.TrimSpace(r.PostForm.Get("device_code"))
	if code == "" {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "no device_code")
	}
	p, err := s.device.Poll(r.Context(), code)
	if err != nil {
		return relayError(err)
	}
	if p.Status == ghauth.DeviceSignedIn {
		return admin.SignedIn(w, p.Token.AccessToken)
	}
	if why, ended := signInEnds[p.Status]; ended {
		return admin.SignInEnded(w, why)
	}
	// A missing or bad interval is the shortest wait, which GitHub slows down if it must.
	seconds, _ := strconv.Atoi(r.PostForm.Get("interval"))
	return admin.SignInPending(w, code, nextPoll(p, pollEvery(time.Duration(seconds)*time.Second)))
}

// relayError answers GitHub's refusal of a sign-in request as a 400 with its reason; GitHub
// unreachable stays a 503.
func relayError(err error) error {
	if errors.Is(err, ghauth.ErrRefused) {
		return badRequest(err)
	}
	return err
}
