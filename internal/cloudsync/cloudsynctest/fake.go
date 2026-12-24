package cloudsynctest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/cloudapi/ghauth"
	"github.com/nickreck/guild/cloudapi/wire"
)

// fakeCloud is the Guild cloud service in memory: the routes, answers and refusals of the
// contract in cloudapi/conformance, with tokens checked at GitHub through ghauth as the service
// checks them. It sends no push notifications, and presence and replies never expire, since no
// test lives that long. Everything a test writes stays until the test ends.
type fakeCloud struct {
	gh     *ghauth.Checker
	now    func() time.Time
	ping   time.Duration
	mux    *http.ServeMux
	ending chan struct{} // closed by endFeeds
	end    sync.Once

	mu        sync.Mutex
	changed   chan struct{} // closed, and replaced, by every change a feed may stream
	machines  map[string]*wire.Machine
	owners    map[string]int64 // machine id → the GitHub account it is bound to
	repos     map[string]*fakeRepo
	commands  map[string]*fakeCommand // by id, across repos
	sent      map[idemKey]string      // → command id
	replies   map[replyKey]wire.StoredReply
	phones    map[phoneKey]bool
	estimates fakeEstimates
	lastID    int
}

// fakeRepo is what the fake keeps of one repo. The record (command) written with seq (change) n
// is named at log[n-1] (commandLog[n-1]); an entry is stale once a later write replaced it.
type fakeRepo struct {
	records    map[recordKey]wire.Record
	log        []recordKey
	commandLog []string
	// pending is the ids of each machine's pending commands, oldest first.
	pending  map[string][]string
	presence map[presenceKey][]wire.Viewer
	// presenceVersion counts the changes to presence, so a feed builds a snapshot only after one.
	presenceVersion int64
}

type (
	recordKey struct{ kind, id string }
	idemKey   struct {
		repo   string
		sender int64
		key    string
	}
	replyKey struct {
		owner     int64
		commandID string
	}
	phoneKey struct {
		owner        int64
		repo, device string
	}
	presenceKey struct{ login, machineID, device string }
)

// fakeCommand is a command and what the fake keeps about it beyond the wire.
type fakeCommand struct {
	wire.Command
	repo, target string
	sender       int64
	change       int64
}

func newFakeCloud(githubAPI string, ping time.Duration, now func() time.Time) *fakeCloud {
	f := &fakeCloud{
		gh: ghauth.NewChecker(githubAPI, now), now: now, ping: ping, mux: http.NewServeMux(), ending: make(chan struct{}),
		changed: make(chan struct{}), machines: map[string]*wire.Machine{}, owners: map[string]int64{},
		repos: map[string]*fakeRepo{}, commands: map[string]*fakeCommand{}, sent: map[idemKey]string{},
		replies: map[replyKey]wire.StoredReply{}, phones: map[phoneKey]bool{}, estimates: newFakeEstimates(),
	}
	f.mux.HandleFunc("GET /v1/me", f.signedIn(f.me))
	f.mux.HandleFunc("POST /v1/machines", f.signedIn(f.bindMachine))
	f.mux.HandleFunc("GET /v1/machines", f.signedIn(f.listMachines))
	f.mux.HandleFunc("PUT /v1/repos/{o}/{r}/records/{kind}/{id...}", f.inRepo(needPush, f.putRecord))
	f.mux.HandleFunc("GET /v1/repos/{o}/{r}/records", f.inRepo(needPull, f.records))
	f.mux.HandleFunc("GET /v1/repos/{o}/{r}/feed", f.inRepo(needPull, f.feed))
	f.mux.HandleFunc("PUT /v1/repos/{o}/{r}/presence", f.inRepo(needPull, f.putPresence))
	f.mux.HandleFunc("POST /v1/repos/{o}/{r}/commands", f.inRepo(needPush, f.sendCommand))
	f.mux.HandleFunc("GET /v1/repos/{o}/{r}/commands/{cid}", f.inRepo(needPull, f.getCommand))
	f.mux.HandleFunc("POST /v1/repos/{o}/{r}/commands/{cid}/result", f.inRepo(needPush, f.commandResult))
	f.mux.HandleFunc("PUT /v1/repos/{o}/{r}/push/{device}", f.inRepo(needPull, f.putPhone))
	f.mux.HandleFunc("DELETE /v1/repos/{o}/{r}/push/{device}", f.inRepo(needPull, f.deletePhone))
	f.mux.HandleFunc("PUT /v1/me/records/reply/{id}", f.signedIn(f.putReply))
	f.mux.HandleFunc("GET /v1/me/records/reply/{id}", f.signedIn(f.reply))
	f.mux.HandleFunc("PUT /v1/telemetry", f.signedIn(f.putTelemetry))
	f.mux.HandleFunc("PUT /v1/estimates/records", f.signedIn(f.putEstimates))
	f.mux.HandleFunc("GET /v1/estimates/model", f.signedIn(f.estimateModel))
	return f
}

func (f *fakeCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) { f.mux.ServeHTTP(w, r) }

// endFeeds ends every open feed and every feed opened later.
func (f *fakeCloud) endFeeds() { f.end.Do(func() { close(f.ending) }) }

// stamp is the time now as the service answers it: UTC, with no monotonic reading.
func (f *fakeCloud) stamp() time.Time { return f.now().UTC().Round(0) }

// changedLocked wakes every feed. The caller holds mu.
func (f *fakeCloud) changedLocked() {
	close(f.changed)
	f.changed = make(chan struct{})
}

// repoLocked is the repo's state, made on first use. The caller holds mu.
func (f *fakeCloud) repoLocked(slug string) *fakeRepo {
	r := f.repos[slug]
	if r == nil {
		r = &fakeRepo{records: map[recordKey]wire.Record{}, pending: map[string][]string{}, presence: map[presenceKey][]wire.Viewer{}}
		f.repos[slug] = r
	}
	return r
}

// apiError is a refusal answered with its status and wire code.
type apiError struct {
	status int
	code   string
	msg    string
}

func (e *apiError) Error() string { return e.msg }

func refuse(status int, code, format string, args ...any) error {
	return &apiError{status: status, code: code, msg: fmt.Sprintf(format, args...)}
}

func badRequest(err error) error {
	return refuse(http.StatusBadRequest, wire.CodeBadRequest, "%v", err)
}

// writeError answers err as the service does: a refusal with its own status, GitHub's rejection
// as 401, GitHub out of reach as 503, and anything else as a 500.
func writeError(w http.ResponseWriter, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, ghauth.ErrRejected):
		ae = &apiError{http.StatusUnauthorized, wire.CodeGitHub, err.Error()}
	case errors.Is(err, ghauth.ErrUnreachable), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		ae = &apiError{http.StatusServiceUnavailable, wire.CodeGitHubUnreachable, ghauth.ErrUnreachable.Error()}
	default:
		ae = &apiError{http.StatusInternalServerError, wire.CodeInternal, err.Error()}
	}
	writeJSON(w, ae.status, wire.Error{Error: ae.msg, Code: ae.code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("fake cloud answer not written; ignored, since the client went away", "err", err)
	}
}

// readBody decodes one JSON value of at most wire.MaxBody bytes into v, refusing unknown fields
// when strict.
func readBody(w http.ResponseWriter, r *http.Request, v any, strict bool) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, wire.MaxBody))
	if strict {
		dec.DisallowUnknownFields()
	}
	err := dec.Decode(v)
	if err == nil {
		if err = dec.Decode(new(json.RawMessage)); err == io.EOF {
			err = nil
		} else if err == nil {
			err = errors.New("more than one JSON value")
		}
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return refuse(http.StatusRequestEntityTooLarge, wire.CodeTooLarge, "the request is over %d bytes", wire.MaxBody)
	case err != nil:
		return refuse(http.StatusBadRequest, wire.CodeBadRequest, "bad JSON: %v", err)
	}
	return nil
}

// caller is a signed-in GitHub account and its token.
type caller struct {
	ghauth.User
	token string
}

// need is the repo access a route needs.
type need int

const (
	needPull need = iota // read
	needPush             // write records, send commands
)

// signedIn serves a route open to any signed-in account.
func (f *fakeCloud) signedIn(handle func(http.ResponseWriter, *http.Request, caller) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := f.caller(r)
		if err == nil {
			err = handle(w, r, c)
		}
		if err != nil {
			writeError(w, err)
		}
	}
}

// inRepo serves a route of the repo in the path, open to the accounts with the access n to it.
func (f *fakeCloud) inRepo(n need, handle func(http.ResponseWriter, *http.Request, caller, string) error) http.HandlerFunc {
	return f.signedIn(func(w http.ResponseWriter, r *http.Request, c caller) error {
		slug, err := wire.Slug(r.PathValue("o"), r.PathValue("r"))
		if err != nil {
			return badRequest(err)
		}
		if err := f.checkAccess(r.Context(), c, slug, n); err != nil {
			return err
		}
		return handle(w, r, c, slug)
	})
}

// caller is the account of the request's bearer token.
func (f *fakeCloud) caller(r *http.Request) (caller, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(token) == "" {
		return caller{}, refuse(http.StatusUnauthorized, wire.CodeGitHub, "sign in with GitHub")
	}
	u, err := f.gh.User(r.Context(), token)
	if err != nil {
		return caller{}, fmt.Errorf("checking the sign-in: %w", err)
	}
	return caller{User: u, token: token}, nil
}

// checkAccess asks GitHub (or its cached answer) whether c has the access n to the repo.
func (f *fakeCloud) checkAccess(ctx context.Context, c caller, slug string, n need) error {
	a, err := f.gh.Repo(ctx, c.token, slug)
	switch {
	case err != nil:
		return fmt.Errorf("checking access to %s: %w", slug, err)
	case n == needPush && !a.Push:
		return refuse(http.StatusForbidden, wire.CodeRepo, "you need write access to %s on GitHub", slug)
	case !a.Pull:
		return refuse(http.StatusForbidden, wire.CodeRepo, "you need read access to %s on GitHub", slug)
	}
	return nil
}

// ownMachineLocked is the machine when it is bound to c, and a 403 machine otherwise. The caller
// holds mu.
func (f *fakeCloud) ownMachineLocked(c caller, machineID string) (*wire.Machine, error) {
	m := f.machines[machineID]
	if m == nil || f.owners[machineID] != c.ID {
		return nil, refuse(http.StatusForbidden, wire.CodeMachine, "machine %q is not one of your machines", machineID)
	}
	return m, nil
}

func (f *fakeCloud) me(w http.ResponseWriter, _ *http.Request, c caller) error {
	writeJSON(w, http.StatusOK, wire.Me{Login: c.Login, ID: c.ID})
	return nil
}

func (f *fakeCloud) bindMachine(w http.ResponseWriter, r *http.Request, c caller) error {
	var in wire.MachineBind
	if err := readBody(w, r, &in, false); err != nil {
		return err
	}
	if err := wire.CheckMachineID(in.MachineID); err != nil {
		return badRequest(err)
	}
	m := wire.Machine{MachineID: in.MachineID, Name: cmp.Or(strings.TrimSpace(in.Name), in.MachineID), LastSeenAt: f.stamp()}
	if len(m.Name) > wire.MaxMachineName {
		return refuse(http.StatusBadRequest, wire.CodeBadRequest, "the name is over %d bytes", wire.MaxMachineName)
	}
	repos, err := slugSet(in.Repos)
	if err != nil {
		return badRequest(err)
	}
	m.Repos = repos
	f.mu.Lock()
	defer f.mu.Unlock()
	if owner, bound := f.owners[m.MachineID]; bound && owner != c.ID {
		return refuse(http.StatusConflict, wire.CodeMachine, "this machine is signed in to another GitHub account")
	}
	f.machines[m.MachineID], f.owners[m.MachineID] = &m, c.ID
	writeJSON(w, http.StatusOK, m)
	return nil
}

// slugSet checks and lowercases repo slugs, without repeats, in their first order.
func slugSet(in []string) ([]string, error) {
	out := []string{}
	for _, s := range in {
		slug, err := wire.ParseSlug(s)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, slug) {
			out = append(out, slug)
		}
	}
	return out, nil
}

func (f *fakeCloud) listMachines(w http.ResponseWriter, _ *http.Request, c caller) error {
	f.mu.Lock()
	out := []wire.Machine{}
	for id, m := range f.machines {
		if f.owners[id] == c.ID {
			out = append(out, *m)
		}
	}
	f.mu.Unlock()
	slices.SortFunc(out, func(a, b wire.Machine) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.MachineID, b.MachineID))
	})
	writeJSON(w, http.StatusOK, out)
	return nil
}

// touchLocked records that the machine was heard from. The caller holds mu.
func (f *fakeCloud) touchLocked(machineID string) {
	if m := f.machines[machineID]; m != nil {
		m.LastSeenAt = f.stamp()
	}
}

func (f *fakeCloud) putRecord(w http.ResponseWriter, r *http.Request, c caller, slug string) error {
	key := recordKey{r.PathValue("kind"), r.PathValue("id")}
	if !wire.IsRecordKind(key.kind) {
		return refuse(http.StatusBadRequest, wire.CodeBadRequest, "unknown record kind %q", key.kind)
	}
	if err := wire.CheckID(key.id); err != nil {
		return badRequest(err)
	}
	var in wire.RecordPut
	if err := readBody(w, r, &in, false); err != nil {
		return err
	}
	if in.Version <= 0 {
		return refuse(http.StatusBadRequest, wire.CodeBadRequest, "version must be positive")
	}
	body := json.RawMessage("null") // a deleted record keeps no body
	if !in.Deleted {
		body = json.RawMessage(strings.TrimSpace(string(in.Body)))
		if len(body) == 0 || body[0] != '{' {
			return refuse(http.StatusBadRequest, wire.CodeBadRequest, "body must be a JSON object")
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.ownMachineLocked(c, in.MachineID); err != nil {
		return err
	}
	repo := f.repoLocked(slug)
	old, exists := repo.records[key]
	switch {
	case exists && wire.IsOwnedKind(key.kind) && old.MachineID != in.MachineID:
		return refuse(http.StatusConflict, wire.CodeNotOwner, "another machine owns this record")
	case exists && in.Version <= old.Version:
		writeJSON(w, http.StatusOK, old)
		return nil
	}
	repo.log = append(repo.log, key)
	rec := wire.Record{Kind: key.kind, ID: key.id, MachineID: in.MachineID, Login: c.Login, Version: in.Version,
		Deleted: in.Deleted, Seq: int64(len(repo.log)), UpdatedAt: f.stamp(), Body: body}
	repo.records[key] = rec
	f.touchLocked(in.MachineID)
	f.changedLocked()
	writeJSON(w, http.StatusOK, rec)
	return nil
}

func (f *fakeCloud) records(w http.ResponseWriter, r *http.Request, _ caller, slug string) error {
	q := r.URL.Query()
	after, err := queryInt(q.Get("after"), 0, 0, math.MaxInt64)
	if err != nil {
		return badRequest(fmt.Errorf("after: %w", err))
	}
	limit, err := queryInt(q.Get("limit"), wire.DefaultRecordPage, 1, wire.MaxRecordPage)
	if err != nil {
		return badRequest(fmt.Errorf("limit: %w", err))
	}
	f.mu.Lock()
	recs := f.repoLocked(slug).recordsAfter(after, limit)
	f.mu.Unlock()
	page := wire.RecordPage{Records: recs, Next: after}
	if len(recs) > 0 {
		page.Next = recs[len(recs)-1].Seq
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// queryInt parses a query value in [min, max], def when it is empty.
func queryInt(v string, def, min, max int64) (int64, error) {
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("%q is not a number from %d to %d", v, min, max)
	}
	return n, nil
}

// recordsAfter is up to limit of the repo's records with a seq above after, in seq order: a walk
// of the log from after, O(limit plus the stale entries passed). The caller holds mu.
func (r *fakeRepo) recordsAfter(after, limit int64) []wire.Record {
	out := []wire.Record{}
	for i := after; i < int64(len(r.log)) && int64(len(out)) < limit; i++ {
		if rec := r.records[r.log[i]]; rec.Seq == i+1 {
			out = append(out, rec)
		}
	}
	return out
}
