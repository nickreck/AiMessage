package memory

import (
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"
)

type related struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Dir   string `json:"dir"`
	Label string `json:"label"`
	Name  string `json:"name"`
}

type hit struct {
	ID         int64     `json:"id"`
	Label      string    `json:"label"`
	Name       string    `json:"name"`
	Summary    string    `json:"summary"`
	Score      float64   `json:"score"`
	Scope      string    `json:"scope"`
	Project    string    `json:"project,omitempty"`
	Status     string    `json:"status"`
	Confidence float64   `json:"confidence"`
	Recorded   string    `json:"recorded_at"`
	Via        int64     `json:"via,omitempty"` // set when found by following a relation from this hit
	Related    []related `json:"related,omitempty"`
}

type excerptHit struct {
	ID       int64   `json:"id"`
	SourceID int64   `json:"source_id"`
	Source   string  `json:"source"`
	Part     int     `json:"part"`
	Text     string  `json:"text"`
	Speakers string  `json:"speakers,omitempty"`
	Start    string  `json:"start,omitempty"`
	End      string  `json:"end,omitempty"`
	Score    float64 `json:"score"`
}

// SearchOptions are the arguments of memory_search.
type SearchOptions struct {
	Query          string
	Project        string // working directory, repo name, or project key; empty searches everything
	Labels         []string
	AllProjects    bool
	IncludeHistory bool
	MinConfidence  float64
	Limit          int
	ExcerptLimit   int // -1 for none
}

// SearchResult is the answer to memory_search.
type SearchResult struct {
	Hits     []hit            `json:"hits"`
	Excerpts []excerptHit     `json:"excerpts"`
	Entities []map[string]any `json:"entities"`
}

const (
	tierCurrent, tierGlobal, tierRelated, tierOther = 1.0, 0.8, 0.5, 0.4
	rrfK                                            = 60
	recencyHalfLifeDays                             = 180.0
	recencyFloor                                    = 0.25
	expandPerHit                                    = 6
	expandParents                                   = 5
	expandAdded                                     = 3
	expandDiscount                                  = 0.5
)

const entityLabelList = `('System','Technology','Entity','Team','Person','Project','Repository','Component','Source','Conversation')`

var nonKnowledge = map[string]bool{"System": true, "Technology": true, "Entity": true, "Team": true, "Person": true, "Project": true, "Repository": true, "Component": true, "Source": true, "Conversation": true}

type nmeta struct {
	id      int64
	label   string
	status  string
	scope   string
	project string
	conf    float32
	updated int64
}

type emeta struct {
	id, source int64
	scope      string
	project    string
}

// vecIndex holds every embedding in memory for brute-force cosine search.
// A write bumps the service generation; the next search refreshes the index,
// re-reading only rows changed since the last build and reusing the other
// vectors, so one write does not cost a full reload.
type vecIndex struct {
	model    string // vectors of this model only
	gen      uint64
	dv       int64
	built    int64 // unix seconds of this build
	rebuilds int   // incremental refreshes since the last full load
	nodes    []nmeta
	nvec     [][]float32
	byID     map[int64]int
	maxID    int64
	exc      []emeta
	evec     [][]float32
	maxExc   int64
}

func (s *Service) dataVersion() int64 {
	var v int64
	_ = s.db.QueryRow(`PRAGMA data_version`).Scan(&v)
	return v
}

// index returns the vector index for the live embedder's model.
func (s *Service) index() (*vecIndex, error) { return s.indexFor(s.activeModel()) }

// indexFor returns the vector index holding only vectors made by model, so
// vectors from different models are never compared.
func (s *Service) indexFor(model string) (*vecIndex, error) {
	s.idxMu.Lock()
	defer s.idxMu.Unlock()
	g, dv := s.gen.Load(), s.dataVersion()
	if s.idx != nil && s.idx.model == model && s.idx.gen == g && s.idx.dv == dv {
		return s.idx, nil
	}
	old := s.idx
	if old != nil && (old.rebuilds >= 50 || old.model != model) {
		old = nil
	}
	ix, err := s.buildIndex(old, model)
	if err == errIndexStale && old != nil {
		ix, err = s.buildIndex(nil, model)
	}
	if err != nil {
		return nil, err
	}
	ix.gen, ix.dv = g, dv
	s.idx = ix
	return ix, nil
}

var errIndexStale = fmt.Errorf("index needs a full rebuild")

func (s *Service) buildIndex(old *vecIndex, model string) (*vecIndex, error) {
	ix := &vecIndex{model: model, built: time.Now().Unix(), byID: map[int64]int{}}
	var cut, maxID, maxExc int64 // rows at or past these need their vectors read
	if old != nil {
		cut, maxID, maxExc = old.built-2, old.maxID, old.maxExc
		ix.rebuilds = old.rebuilds + 1
	}
	// Every row is listed so full-text hits can be placed; only rows whose
	// vector came from this model carry a vector.
	rows, err := s.db.Query(`SELECT id, label, status, scope, project_key, confidence, updated_at, emb_model=?,
		CASE WHEN emb_model=? AND (updated_at>=? OR id>?) THEN embedding END FROM nodes WHERE label NOT IN `+entityLabelList+` ORDER BY id`, model, model, cut, maxID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m nmeta
		var conf float64
		var blob []byte
		var match bool
		if err := rows.Scan(&m.id, &m.label, &m.status, &m.scope, &m.project, &conf, &m.updated, &match, &blob); err != nil {
			rows.Close()
			return nil, err
		}
		var v []float32
		switch {
		case !match:
		case len(blob) > 0:
			if len(blob) != dim*4 {
				continue
			}
			v = decodeVec(blob)
		case old != nil:
			i, ok := old.byID[m.id]
			if !ok {
				continue
			}
			v = old.nvec[i]
		default:
			continue
		}
		m.conf = float32(conf)
		ix.byID[m.id] = len(ix.nodes)
		ix.nodes = append(ix.nodes, m)
		ix.nvec = append(ix.nvec, v)
		ix.maxID = m.id
	}
	err = rowsDone(rows, "node vectors")
	rows.Close()
	if err != nil {
		return nil, err
	}
	var oldExc map[int64]int
	if old != nil {
		oldExc = make(map[int64]int, len(old.exc))
		for i, e := range old.exc {
			oldExc[e.id] = i
		}
	}
	rows, err = s.db.Query(`SELECT id, source_id, scope, project_key, emb_model=?, CASE WHEN emb_model=? AND id>? THEN embedding END FROM excerpts ORDER BY id`, model, model, maxExc)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m emeta
		var blob []byte
		var match bool
		if err := rows.Scan(&m.id, &m.source, &m.scope, &m.project, &match, &blob); err != nil {
			rows.Close()
			return nil, err
		}
		var v []float32
		switch {
		case !match:
		case len(blob) > 0:
			if len(blob) != dim*4 {
				continue
			}
			v = decodeVec(blob)
		default:
			if i, ok := oldExc[m.id]; ok && old.exc[i].source == m.source {
				v = old.evec[i]
			} else if old != nil {
				rows.Close()
				return nil, errIndexStale // an id was reused for a different excerpt
			} else {
				continue
			}
		}
		ix.exc = append(ix.exc, m)
		ix.evec = append(ix.evec, v)
		ix.maxExc = m.id
	}
	err = rowsDone(rows, "excerpt vectors")
	rows.Close()
	if err != nil {
		return nil, err
	}
	return ix, nil
}

// scoring picks which scopes are searched and how much each counts.
type scoring struct {
	none    bool // no project known: every scope counts fully
	current string
	global  float64
	related map[string]bool
	all     bool
}

func (s *Service) scoring(project string, all bool) scoring {
	sc := scoring{all: all || project == ""}
	if project == "" {
		sc.none = true
		return sc
	}
	ref := s.project(project)
	sc.current = ref.Key
	sc.related = s.relatedProjects(ref.Key)
	return sc
}

// tier is the weight of a scope, and whether it is searched at all.
func (sc scoring) tier(scope, project string) (float64, bool) {
	switch {
	case sc.none:
		return 1, true
	case scope == "global":
		return tierGlobal, true
	case project == sc.current:
		return tierCurrent, true
	case sc.related[project]:
		return tierRelated, true
	}
	return tierOther, sc.all
}

// Thresholds for the entity-overlap signal and caps per signal.
const (
	relatedSharedTech     = 2 // chose this many of the same technologies
	relatedSharedEntities = 3 // reference this many of the same systems or components
	relatedPerSignal      = 5
)

// relatedProjects are projects likely to hold knowledge that applies to this
// one. Three signals, strongest first: they chose at least two of the same
// technologies; they share a remote owner or organization; they reference at
// least three of the same entities (systems, technologies, components).
func (s *Service) relatedProjects(project string) map[string]bool {
	out := map[string]bool{}
	collect := func(query string, args ...any) {
		rows, err := s.db.Query(query, args...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				warnSkippedRow("related projects", err)
			} else if k != project {
				out[k] = true
			}
		}
		if err := rowsDone(rows, "related projects"); err != nil {
			slog.Warn("memory: some related projects are left out of the search", "project", project, "err", err)
		}
	}
	collect(`SELECT o.project_key FROM nodes d
		JOIN edges de ON de.src = d.id AND de.type='SELECTED' AND de.active=1
		JOIN edges oe ON oe.dst = de.dst AND oe.type='SELECTED' AND oe.active=1
		JOIN nodes o ON o.id = oe.src AND o.project_key != '' AND o.project_key != d.project_key
		WHERE d.project_key=? GROUP BY o.project_key HAVING COUNT(DISTINCT de.dst) >= ?
		ORDER BY COUNT(DISTINCT de.dst) DESC LIMIT ?`, project, relatedSharedTech, relatedPerSignal)
	if org := remoteOwner(project); org != "" {
		collect(`SELECT DISTINCT project_key FROM nodes WHERE project_key LIKE ? ESCAPE '\' AND project_key != ? LIMIT ?`,
			likeEscape(org)+"/%", project, relatedPerSignal)
	}
	collect(`SELECT o.project_key FROM nodes d
		JOIN edges de ON de.src = d.id AND de.active=1 AND de.type IN ('ABOUT','AFFECTS','INVOLVES','SELECTED','CONSIDERED','REJECTED')
		JOIN nodes ent ON ent.id = de.dst AND ent.label IN ('System','Technology','Entity','Component')
		JOIN edges oe ON oe.dst = de.dst AND oe.active=1 AND oe.type IN ('ABOUT','AFFECTS','INVOLVES','SELECTED','CONSIDERED','REJECTED')
		JOIN nodes o ON o.id = oe.src AND o.project_key != '' AND o.project_key != d.project_key
		WHERE d.project_key=? GROUP BY o.project_key HAVING COUNT(DISTINCT de.dst) >= ?
		ORDER BY COUNT(DISTINCT de.dst) DESC LIMIT ?`, project, relatedSharedEntities, relatedPerSignal)
	return out
}

// remoteOwner returns "host/org" for a remote-derived key like host/org/repo,
// and "" for any other kind of key.
func remoteOwner(key string) string {
	if strings.HasPrefix(key, "local/") {
		return ""
	}
	parts := strings.Split(key, "/")
	if len(parts) < 3 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// recency is how fresh a record is for ranking. Only a live record (active or abandoned) gains from
// a recent edit: superseding, flagging or merging one moves its updated_at too, which must never lift
// it, so history ranks at the floor.
func (m nmeta) recency(now time.Time) float64 {
	if m.status != "active" && m.status != "abandoned" {
		return recencyFloor
	}
	return recency(m.updated, now)
}

func recency(updated int64, now time.Time) float64 {
	age := now.Sub(time.Unix(updated, 0)).Hours() / 24
	if age < 0 {
		age = 0
	}
	return math.Max(math.Pow(0.5, age/recencyHalfLifeDays), recencyFloor)
}

type scored struct {
	idx   int
	score float32
}

// topK keeps the k best scores in descending order.
type topK struct {
	k   int
	buf []scored
}

func (t *topK) add(i int, sc float32) {
	if len(t.buf) == t.k && sc <= t.buf[len(t.buf)-1].score {
		return
	}
	pos := sort.Search(len(t.buf), func(j int) bool { return t.buf[j].score < sc })
	t.buf = append(t.buf, scored{})
	copy(t.buf[pos+1:], t.buf[pos:])
	t.buf[pos] = scored{i, sc}
	if len(t.buf) > t.k {
		t.buf = t.buf[:t.k]
	}
}

const minCosine = 0.08

func dot(a, b []float32) float32 {
	var d float32
	for i := range a {
		d += a[i] * b[i]
	}
	return d
}

var stopWords = map[string]bool{"the": true, "a": true, "an": true, "and": true, "or": true, "of": true, "to": true, "in": true, "is": true, "it": true, "for": true, "on": true, "with": true, "how": true, "do": true, "we": true, "i": true, "this": true, "that": true}

// ftsExpr turns free text into a safe FTS5 query: quoted words joined by OR.
func ftsExpr(q string, and bool) string {
	var terms []string
	seen := map[string]bool{}
	for _, w := range strings.Fields(normKey(q)) {
		if len(w) < 2 || stopWords[w] || seen[w] {
			continue
		}
		seen[w] = true
		terms = append(terms, `"`+w+`"`)
		if len(terms) >= 12 {
			break
		}
	}
	if and {
		return strings.Join(terms, " AND ")
	}
	return strings.Join(terms, " OR ")
}

func (s *Service) ftsIDs(table, expr string, limit int) []int64 {
	if expr == "" {
		return nil
	}
	ids, err := queryKept(&s.db, "full-text hits", scanID, `SELECT rowid FROM `+table+` WHERE `+table+` MATCH ? ORDER BY bm25(`+table+`) LIMIT ?`, expr, limit)
	if err != nil {
		slog.Warn("memory: the search goes on without full-text hits", "table", table, "err", err)
	}
	return ids
}

func rrf(lists ...[]int64) map[int64]float64 {
	out := map[int64]float64{}
	for _, l := range lists {
		for r, id := range l {
			out[id] += 1.0 / float64(rrfK+r+1)
		}
	}
	return out
}

// Search mixes full-text and vector scores with reciprocal rank fusion.
func (s *Service) Search(query string, limit int) ([]hit, error) {
	r, err := s.SearchWith(SearchOptions{Query: query, Limit: limit, ExcerptLimit: -1})
	return r.Hits, err
}

// SearchWith is hybrid search: vector and full-text rankings fused with RRF,
// weighted by confidence, recency and scope tier, then expanded one hop
// through relations.
func (s *Service) SearchWith(o SearchOptions) (SearchResult, error) {
	started := time.Now()
	defer func() { s.recordLatency(time.Since(started)) }()
	res := SearchResult{Hits: []hit{}, Excerpts: []excerptHit{}, Entities: []map[string]any{}}
	o.Query = strings.TrimSpace(o.Query)
	if o.Query == "" {
		return res, fmt.Errorf("query is required")
	}
	if o.Limit <= 0 {
		o.Limit = 10
	}
	if o.Limit > 50 {
		o.Limit = 50
	}
	qvec, model := s.embedQuery(o.Query)
	ix, err := s.indexFor(model)
	if err != nil {
		return res, err
	}
	sc := s.scoring(o.Project, o.AllProjects)
	fetch := max(o.Limit*4, 30)

	allowed := map[string]bool{}
	for _, l := range o.Labels {
		allowed[strings.ToLower(l)] = true
	}
	ok := func(m nmeta) bool {
		if len(allowed) > 0 && !allowed[strings.ToLower(m.label)] {
			return false
		}
		if float64(m.conf) < o.MinConfidence {
			return false
		}
		if !o.IncludeHistory && m.status != "active" && m.status != "abandoned" {
			return false
		}
		_, in := sc.tier(m.scope, m.project)
		return in
	}
	tk := topK{k: fetch}
	for i := range ix.nodes {
		if !ok(ix.nodes[i]) {
			continue
		}
		if ix.nvec[i] == nil {
			continue
		}
		if c := dot(qvec, ix.nvec[i]); c >= minCosine {
			tk.add(i, c)
		}
	}
	vecIDs := make([]int64, len(tk.buf))
	for i, b := range tk.buf {
		vecIDs[i] = ix.nodes[b.idx].id
	}
	var ftsIDs []int64
	for _, id := range s.ftsIDs("nodes_fts", ftsExpr(o.Query, false), fetch*2) {
		if i, in := ix.byID[id]; in && ok(ix.nodes[i]) {
			ftsIDs = append(ftsIDs, id)
		}
	}
	fused := rrf(vecIDs, ftsIDs)
	now := time.Now()
	type cand struct {
		id    int64
		score float64
		via   int64
	}
	var cands []cand
	for id, base := range fused {
		m := ix.nodes[ix.byID[id]]
		t, _ := sc.tier(m.scope, m.project)
		cands = append(cands, cand{id: id, score: base * float64(m.conf) * m.recency(now) * t})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].id < cands[j].id
	})
	if len(cands) > o.Limit {
		cands = cands[:o.Limit]
	}

	// One-hop expansion: a hit's neighbours are shown with it, and the best
	// knowledge neighbours (a problem's solution, a decision's lesson) join the results.
	ids := make([]int64, len(cands))
	for i, c := range cands {
		ids[i] = c.id
	}
	neigh := s.neighbors(ids, expandPerHit)
	have := map[int64]bool{}
	for _, c := range cands {
		have[c.id] = true
	}
	added := 0
	for _, c := range cands[:min(len(cands), expandParents)] {
		for _, n := range neigh[c.id] {
			if added >= expandAdded || have[n.ID] || nonKnowledge[n.Label] {
				continue
			}
			i, in := ix.byID[n.ID]
			if !in || !ok(ix.nodes[i]) {
				continue
			}
			have[n.ID] = true
			added++
			m := ix.nodes[i]
			t, _ := sc.tier(m.scope, m.project)
			cands = append(cands, cand{id: n.ID, via: c.id, score: c.score * expandDiscount * t / math.Max(t, tierCurrent)})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	if len(cands) > o.Limit {
		cands = cands[:o.Limit]
	}
	all := make([]int64, len(cands))
	for i, c := range cands {
		all[i] = c.id
	}
	rowsByID, err := s.fetchNodes(all)
	if err != nil {
		return res, err
	}
	for _, c := range cands {
		h, ok := rowsByID[c.id]
		if !ok {
			continue
		}
		h.Score = math.Round(c.score*1e6) / 1e6
		h.Via = c.via
		if len(h.Summary) > 1000 {
			h.Summary = h.Summary[:1000]
		}
		if c.via == 0 {
			h.Related = neigh[c.id]
		}
		res.Hits = append(res.Hits, h)
	}
	if o.ExcerptLimit >= 0 {
		if o.ExcerptLimit == 0 {
			o.ExcerptLimit = 5
		}
		res.Excerpts = s.searchExcerpts(ix, sc, o.Query, qvec, o.ExcerptLimit)
	}
	res.Entities = s.entitiesInQuery(o.Query, 3)
	return res, nil
}

func (s *Service) searchExcerpts(ix *vecIndex, sc scoring, query string, qvec []float32, limit int) []excerptHit {
	out := []excerptHit{}
	if len(ix.exc) == 0 {
		return out
	}
	byID := map[int64]int{}
	tk := topK{k: max(limit*4, 20)}
	for i, m := range ix.exc {
		byID[m.id] = i
		if _, in := sc.tier(m.scope, m.project); !in {
			continue
		}
		if ix.evec[i] == nil {
			continue
		}
		if c := dot(qvec, ix.evec[i]); c >= minCosine {
			tk.add(i, c)
		}
	}
	vecIDs := make([]int64, len(tk.buf))
	for i, b := range tk.buf {
		vecIDs[i] = ix.exc[b.idx].id
	}
	var ftsIDs []int64
	for _, id := range s.ftsIDs("excerpts_fts", ftsExpr(query, false), 40) {
		if i, in := byID[id]; in {
			if _, ok := sc.tier(ix.exc[i].scope, ix.exc[i].project); ok {
				ftsIDs = append(ftsIDs, id)
			}
		}
	}
	fused := rrf(vecIDs, ftsIDs)
	type sc2 struct {
		id    int64
		score float64
	}
	var l []sc2
	for id, v := range fused {
		m := ix.exc[byID[id]]
		t, _ := sc.tier(m.scope, m.project)
		l = append(l, sc2{id, v * t})
	}
	sort.Slice(l, func(i, j int) bool {
		if l[i].score != l[j].score {
			return l[i].score > l[j].score
		}
		return l[i].id < l[j].id
	})
	if len(l) > limit {
		l = l[:limit]
	}
	for _, e := range l {
		var h excerptHit
		err := s.db.QueryRow(`SELECT x.id, x.source_id, n.name, x.seq, x.text, x.speakers, x.start_ts, x.end_ts FROM excerpts x JOIN nodes n ON n.id=x.source_id WHERE x.id=? AND n.status='active'`, e.id).
			Scan(&h.ID, &h.SourceID, &h.Source, &h.Part, &h.Text, &h.Speakers, &h.Start, &h.End)
		if err != nil {
			continue
		}
		h.Part++
		h.Score = math.Round(e.score*1e6) / 1e6
		if len(h.Text) > 600 {
			h.Text = h.Text[:600]
		}
		out = append(out, h)
	}
	return out
}

func placeholders(n int) string {
	if n == 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func idArgs(ids []int64) []any {
	a := make([]any, len(ids))
	for i, id := range ids {
		a[i] = id
	}
	return a
}

func (s *Service) fetchNodes(ids []int64) (map[int64]hit, error) {
	out := map[int64]hit{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(`SELECT id,label,name,summary,status,confidence,scope,project_key,created_at FROM nodes WHERE id IN (`+placeholders(len(ids))+`)`, idArgs(ids)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h hit
		var at int64
		if err := rows.Scan(&h.ID, &h.Label, &h.Name, &h.Summary, &h.Status, &h.Confidence, &h.Scope, &h.Project, &at); err != nil {
			return nil, err
		}
		h.Recorded = time.Unix(at, 0).UTC().Format(time.RFC3339)
		out[h.ID] = h
	}
	return out, rows.Err()
}

// neighbors returns up to per active neighbours of each node, either direction.
func (s *Service) neighbors(ids []int64, per int) map[int64][]related {
	out := map[int64][]related{}
	if len(ids) == 0 {
		return out
	}
	args := append(idArgs(ids), idArgs(ids)...)
	rows, err := s.db.Query(`SELECT e.src, e.dst, e.type, n.id, n.label, n.name FROM edges e
		JOIN nodes n ON n.id = CASE WHEN e.src IN (`+placeholders(len(ids))+`) THEN e.dst ELSE e.src END
		WHERE e.active=1 AND n.status IN ('active','abandoned') AND n.label NOT IN ('Project','Source')
		AND e.type NOT IN ('EVIDENCED_BY','ABOUT_PROJECT')
		AND (e.src IN (`+placeholders(len(ids))+`) OR e.dst IN (`+placeholders(len(ids))+`)) ORDER BY e.id DESC`, append(idArgs(ids), args...)...)
	if err != nil {
		return out
	}
	defer rows.Close()
	in := map[int64]bool{}
	for _, id := range ids {
		in[id] = true
	}
	for rows.Next() {
		var src, dst int64
		var r related
		if err := rows.Scan(&src, &dst, &r.Type, &r.ID, &r.Label, &r.Name); err != nil {
			warnSkippedRow("neighbours", err)
			continue
		}
		owner, dir := src, "out"
		if !in[src] {
			owner, dir = dst, "in"
		}
		r.Dir = dir
		if len(out[owner]) < per {
			out[owner] = append(out[owner], r)
		}
	}
	if err := rowsDone(rows, "neighbours"); err != nil {
		slog.Warn("memory: search results may be missing some neighbours", "err", err)
	}
	return out
}
