package memory

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
)

type node struct {
	Label      string
	Key        string
	Name       string
	Summary    string
	Aliases    string
	Extra      string // more text to embed that is not stored in a column
	Props      map[string]any
	Status     string
	Confidence float64
	Scope      string
	Project    string
}

// upsert inserts a node, or refreshes the one with the same label, key and
// project. The full-text row is replaced, never duplicated.
func (s *Service) upsert(q dbq, n node) (int64, error) {
	if n.Props == nil {
		n.Props = map[string]any{}
	}
	raw, _ := json.Marshal(n.Props)
	if n.Status == "" {
		n.Status = "active"
	}
	if n.Confidence == 0 {
		n.Confidence = 0.7
	}
	if n.Scope == "" {
		n.Scope = "global"
	}
	if n.Scope == "global" {
		n.Project = ""
	}
	if n.Key == "" {
		n.Key = shaKey(n.Label + ":" + normKey(n.Name))
	}
	vec, model := s.embedDoc(n.Name + "\n" + n.Summary + "\n" + n.Aliases + "\n" + n.Extra)
	now := time.Now().Unix()
	var id int64
	err := q.QueryRow(`INSERT INTO nodes(label, key, name, summary, aliases, props, status, confidence, scope, project_key, embedding, emb_model, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(label, key, project_key) DO UPDATE SET
		 name=excluded.name, summary=excluded.summary, aliases=excluded.aliases, props=excluded.props,
		 status=excluded.status, confidence=excluded.confidence, scope=excluded.scope,
		 embedding=excluded.embedding, emb_model=excluded.emb_model, updated_at=excluded.updated_at
		RETURNING id`,
		n.Label, n.Key, n.Name, n.Summary, n.Aliases, string(raw), n.Status, n.Confidence, n.Scope, n.Project, encodeVec(vec), model, now, now).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, ftsPut(q, id, n.Name, n.Summary, n.Aliases)
}

func ftsPut(q dbq, id int64, name, summary, aliases string) error {
	if _, err := q.Exec(`DELETE FROM nodes_fts WHERE rowid=?`, id); err != nil {
		return err
	}
	_, err := q.Exec(`INSERT INTO nodes_fts(rowid, name, summary, aliases) VALUES(?,?,?,?)`, id, name, summary, aliases)
	return err
}

// link adds an edge, or strengthens the existing one. active=false records a
// relation that used to hold.
func (s *Service) link(q dbq, src, dst int64, kind string, props map[string]any, active bool) error {
	if src == 0 || dst == 0 || src == dst {
		return nil
	}
	raw, _ := json.Marshal(props)
	act := 0
	if active {
		act = 1
	}
	var id int64
	err := q.QueryRow(`SELECT id FROM edges WHERE src=? AND dst=? AND type=? LIMIT 1`, src, dst, kind).Scan(&id)
	if err == nil {
		_, err = q.Exec(`UPDATE edges SET active=?, evidence_count=evidence_count+1, props=? WHERE id=?`, act, string(raw), id)
		return err
	}
	_, err = q.Exec(`INSERT INTO edges(src, dst, type, props, active, created_at) VALUES(?,?,?,?,?,?)`, src, dst, kind, string(raw), act, time.Now().Unix())
	return err
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

// first returns the first non-empty string among keys.
func first(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := str(m, k); v != "" {
			return v
		}
	}
	return ""
}

func boolArg(m map[string]any, k string) bool {
	switch v := m[k].(type) {
	case bool:
		return v
	case string:
		b, _ := strconv.ParseBool(v)
		return b
	}
	return false
}

func floatArg(m map[string]any, k string, def float64) float64 {
	switch v := m[k].(type) {
	case float64:
		if v > 0 && v <= 1 {
			return v
		}
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f <= 1 {
			return f
		}
	}
	return def
}

// parseID accepts 12, "12", "#12" and 12.0.
func parseID(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(x), "#"), 10, 64)
		return n
	}
	return 0
}

func idList(v any) []int64 {
	var out []int64
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if id := parseID(e); id > 0 {
				out = append(out, id)
			}
		}
	case string, float64:
		if id := parseID(x); id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// recCtx is where a record is written.
type recCtx struct {
	scope   string
	project string
	ref     ProjectRef
	conf    float64
	sources []int64
	ignored bool
}

// context works out scope, project and provenance for a record. defScope is
// the kind's default; "scope", "global_scope" and "project_only" override it.
func (s *Service) recContext(args map[string]any, defScope string) recCtx {
	c := recCtx{scope: defScope, conf: floatArg(args, "confidence", 0.9), sources: idList(args["source_ids"])}
	switch sc := str(args, "scope"); {
	case sc == "global" || sc == "project":
		c.scope = sc
	case boolArg(args, "global_scope"):
		c.scope = "global"
	case boolArg(args, "project_only"):
		c.scope = "project"
	}
	proj := first(args, "project_key", "repo_path", "cwd", "project")
	if proj != "" {
		c.ref = s.project(proj)
		c.project = c.ref.Key
		c.ignored = c.ref.Ignored
	}
	if c.project == "" {
		c.scope = "global"
	}
	if c.scope == "global" {
		c.project = ""
	}
	return c
}

func (c recCtx) node(label, name, summary string) node {
	return node{Label: label, Name: name, Summary: summary, Scope: c.scope, Project: c.project, Confidence: c.conf}
}

func (s *Service) evidence(q dbq, from int64, c recCtx) error {
	for _, src := range c.sources {
		var n int64
		if q.QueryRow(`SELECT id FROM nodes WHERE id=? AND label='Source'`, src).Scan(&n) != nil {
			continue
		}
		if err := s.link(q, from, n, "EVIDENCED_BY", nil, true); err != nil {
			return err
		}
	}
	return nil
}

// Record applies one record_* tool call.
func (s *Service) Record(kind string, args map[string]any) (any, error) {
	if r := s.Degraded(); r != "" {
		return s.degradedWrite(kind, args, r), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordOne(kind, args)
}

func (s *Service) degradedWrite(kind string, args map[string]any, reason string) any {
	spooled := ""
	if err := s.spool(kind, args); err == nil {
		spooled = s.spoolPath()
	}
	return degradedResult(reason, spooled)
}

func (s *Service) recordOne(kind string, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	switch kind {
	case "supersede":
		return s.supersede(args)
	case "flag_incorrect":
		return s.flag(args)
	case "record_batch":
		return s.recordBatch(args)
	}
	// Resolve the project before the transaction: it may query the database.
	defScope := map[string]string{"record_preference": "global", "record_fact": "global", "record_question": "global", "record_relation": "global"}[kind]
	if defScope == "" {
		defScope = "project"
	}
	rc := s.recContext(args, defScope)
	c := func(string) recCtx { return rc }
	var out any
	err := s.tx(func(q dbq) error {
		var err error
		switch kind {
		case "record_decision":
			out, err = s.recordDecision(q, args, c("project"))
		case "record_lesson":
			out, err = s.recordKnowledge(q, "Lesson", args, c("project"), []string{"title", "name"}, []string{"detail", "summary"})
		case "record_idea":
			out, err = s.recordKnowledge(q, "Idea", args, c("project"), []string{"title", "name"}, []string{"detail", "summary"})
		case "record_preference":
			out, err = s.recordPreference(q, args, c("global"))
		case "record_fact":
			out, err = s.recordFact(q, args, c("global"))
		case "record_question":
			out, err = s.recordQuestion(q, args, c("global"))
		case "record_problem_solution":
			out, err = s.recordProblem(q, args, c("project"))
		case "record_relation":
			out, err = s.recordRelation(q, args, c("global"))
		default:
			err = fmt.Errorf("unknown record %s", kind)
		}
		return err
	})
	return out, err
}

func skipped() map[string]any {
	return map[string]any{"status": "skipped", "reason": "project excluded by .memoryignore or projects.toml"}
}

func saved(id int64) map[string]any { return map[string]any{"id": id, "status": "saved"} }

func (s *Service) recordKnowledge(q dbq, label string, args map[string]any, c recCtx, nameKeys, sumKeys []string) (any, error) {
	if c.ignored {
		return skipped(), nil
	}
	name := first(args, nameKeys...)
	if name == "" {
		return nil, fmt.Errorf("%s is required", nameKeys[0])
	}
	n := c.node(label, name, first(args, sumKeys...))
	n.Props = map[string]any{}
	id, err := s.upsert(q, n)
	if err != nil {
		return nil, err
	}
	if err := s.linkTechs(q, id, args["technologies"], "INVOLVES"); err != nil {
		return nil, err
	}
	if err := s.evidence(q, id, c); err != nil {
		return nil, err
	}
	return saved(id), nil
}

type techRef struct{ name, kind, reason string }

func techRefs(v any) []techRef {
	var out []techRef
	add := func(e any) {
		switch x := e.(type) {
		case string:
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, techRef{name: x})
			}
		case map[string]any:
			if n := first(x, "name", "title"); n != "" {
				out = append(out, techRef{name: n, kind: str(x, "kind"), reason: str(x, "reason")})
			}
		}
	}
	if l, ok := v.([]any); ok {
		for _, e := range l {
			add(e)
		}
	} else if v != nil {
		add(v)
	}
	return out
}

func (s *Service) linkTechs(q dbq, from int64, v any, edge string) error {
	for _, t := range techRefs(v) {
		id, err := s.resolveEntity(q, t.name, "technology", t.kind, nil)
		if err != nil {
			return err
		}
		if err := s.link(q, from, id, edge, nil, true); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) recordDecision(q dbq, args map[string]any, c recCtx) (any, error) {
	if c.ignored {
		return skipped(), nil
	}
	title := first(args, "title", "name")
	if title == "" {
		return nil, fmt.Errorf("title is required")
	}
	var opts []map[string]any
	var optText []string
	for _, ch := range []string{"selected", "considered", "rejected"} {
		for _, t := range techRefs(args[ch]) {
			opts = append(opts, map[string]any{"name": t.name, "kind": t.kind, "choice": ch, "reason": t.reason})
			optText = append(optText, t.name)
		}
	}
	n := c.node("Decision", title, first(args, "rationale", "summary"))
	n.Props = map[string]any{"options": opts}
	n.Extra = strings.Join(optText, ", ")
	id, err := s.upsert(q, n)
	if err != nil {
		return nil, err
	}
	// An option becomes a graph link when it names a known entity or carries a
	// kind; plain approach phrases stay as text on the decision.
	for _, o := range opts {
		name, kind := o["name"].(string), o["kind"].(string)
		eid := s.findEntity(q, name)
		if eid == 0 && kind != "" {
			if eid, err = s.resolveEntity(q, name, "technology", kind, nil); err != nil {
				return nil, err
			}
		}
		if eid == 0 {
			continue
		}
		edge := map[string]string{"selected": "SELECTED", "considered": "CONSIDERED", "rejected": "REJECTED"}[o["choice"].(string)]
		if err := s.link(q, id, eid, edge, map[string]any{"reason": o["reason"]}, true); err != nil {
			return nil, err
		}
	}
	if comp := str(args, "component"); comp != "" {
		eid, err := s.resolveEntity(q, comp, "system", "", nil)
		if err != nil {
			return nil, err
		}
		if err := s.link(q, id, eid, "AFFECTS", nil, true); err != nil {
			return nil, err
		}
	}
	if err := s.evidence(q, id, c); err != nil {
		return nil, err
	}
	return saved(id), nil
}

func (s *Service) recordPreference(q dbq, args map[string]any, c recCtx) (any, error) {
	if c.ignored {
		return skipped(), nil
	}
	subject := first(args, "subject", "name")
	stance := first(args, "stance", "summary")
	if subject == "" || stance == "" {
		return nil, fmt.Errorf("subject and stance are required")
	}
	// Same subject, new stance: the old preference is superseded, history kept.
	olds, err := queryAll(q, "preferences on the subject", scanID, `SELECT id FROM nodes WHERE label='Preference' AND status='active' AND project_key=? AND lower(name)=lower(?)`, c.project, subject)
	if err != nil {
		return nil, err
	}
	n := c.node("Preference", subject, stance)
	n.Key = shaKey("Preference:" + normKey(subject) + ":" + normKey(stance))
	id, err := s.upsert(q, n)
	if err != nil {
		return nil, err
	}
	for _, old := range olds {
		if old == id {
			continue
		}
		if err := setStatus(q, old, "superseded"); err != nil {
			return nil, err
		}
		if err := s.link(q, id, old, "SUPERSEDES", map[string]any{"reason": "newer preference on the same subject"}, true); err != nil {
			return nil, err
		}
	}
	if err := s.linkTechs(q, id, args["technologies"], "INVOLVES"); err != nil {
		return nil, err
	}
	if err := s.evidence(q, id, c); err != nil {
		return nil, err
	}
	return saved(id), nil
}

func (s *Service) recordFact(q dbq, args map[string]any, c recCtx) (any, error) {
	if c.ignored {
		return skipped(), nil
	}
	stmt := first(args, "statement", "name", "text")
	if stmt == "" {
		return nil, fmt.Errorf("statement is required")
	}
	topic := strings.ToLower(first(args, "topic"))
	if topic == "" {
		topic = "general"
	}
	n := c.node("Fact", stmt, first(args, "detail", "summary"))
	n.Props = map[string]any{"topic": topic}
	id, err := s.upsert(q, n)
	if err != nil {
		return nil, err
	}
	if err := s.linkAbout(q, id, args["about"]); err != nil {
		return nil, err
	}
	if err := s.evidence(q, id, c); err != nil {
		return nil, err
	}
	return saved(id), nil
}

func (s *Service) recordQuestion(q dbq, args map[string]any, c recCtx) (any, error) {
	if c.ignored {
		return skipped(), nil
	}
	question := first(args, "question", "name", "text")
	if question == "" {
		return nil, fmt.Errorf("question is required")
	}
	sum := first(args, "context", "summary")
	answer := str(args, "answer")
	if answer != "" {
		sum = strings.TrimSpace(sum + "\nAnswer: " + answer)
	}
	n := c.node("Question", question, sum)
	n.Props = map[string]any{"answered": answer != ""}
	id, err := s.upsert(q, n)
	if err != nil {
		return nil, err
	}
	if err := s.linkAbout(q, id, args["about"]); err != nil {
		return nil, err
	}
	if err := s.evidence(q, id, c); err != nil {
		return nil, err
	}
	return saved(id), nil
}

func (s *Service) recordProblem(q dbq, args map[string]any, c recCtx) (any, error) {
	if c.ignored {
		return skipped(), nil
	}
	problem, solution := str(args, "problem"), str(args, "solution")
	if problem == "" || solution == "" {
		return nil, fmt.Errorf("problem and solution are required")
	}
	outcome := strings.ToLower(first(args, "outcome"))
	if outcome != "partial" && outcome != "abandoned" {
		outcome = "worked"
	}
	pn := c.node("Problem", problem, first(args, "problem_detail"))
	pid, err := s.upsert(q, pn)
	if err != nil {
		return nil, err
	}
	sn := c.node("Solution", solution, first(args, "solution_detail", "summary"))
	sn.Props = map[string]any{"outcome": outcome}
	if outcome == "abandoned" {
		sn.Status = "abandoned"
	}
	sid, err := s.upsert(q, sn)
	if err != nil {
		return nil, err
	}
	if err := s.link(q, sid, pid, "SOLVES", map[string]any{"outcome": outcome}, outcome != "abandoned"); err != nil {
		return nil, err
	}
	out := map[string]any{"problem_id": pid, "solution_id": sid, "id": sid, "status": "saved"}
	if lesson := str(args, "lesson"); lesson != "" {
		ln := c.node("Lesson", lesson, "")
		lid, err := s.upsert(q, ln)
		if err != nil {
			return nil, err
		}
		if err := s.link(q, sid, lid, "RESULTED_IN", nil, true); err != nil {
			return nil, err
		}
		out["lesson_id"] = lid
	}
	for _, id := range []int64{pid, sid} {
		if err := s.linkTechs(q, id, args["technologies"], "INVOLVES"); err != nil {
			return nil, err
		}
		if err := s.evidence(q, id, c); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) recordRelation(q dbq, args map[string]any, c recCtx) (any, error) {
	if c.ignored {
		return skipped(), nil
	}
	subj, obj := entityArg(args["subject"], args["from"], str(args, "subject_type"), str(args, "subject_kind")), entityArg(args["object"], args["to"], str(args, "object_type"), str(args, "object_kind"))
	phrase := first(args, "predicate", "relation")
	if subj.name == "" || obj.name == "" {
		return nil, fmt.Errorf("subject and object are required")
	}
	if phrase == "" {
		return nil, fmt.Errorf("predicate is required")
	}
	pred, swap := normalizePredicate(phrase)
	a, err := s.resolveEntity(q, subj.name, subj.typ, subj.kind, subj.aliases)
	if err != nil {
		return nil, err
	}
	b, err := s.resolveEntity(q, obj.name, obj.typ, obj.kind, obj.aliases)
	if err != nil {
		return nil, err
	}
	if swap {
		a, b = b, a
	}
	if a == b {
		return nil, fmt.Errorf("subject and object are the same thing")
	}
	props := map[string]any{"predicate_text": phrase}
	if d := first(args, "detail", "summary"); d != "" {
		props["detail"] = d
	}
	// The relation itself remembers which sources back it, across restatements.
	var known []int64
	for _, src := range c.sources {
		var n int64
		if q.QueryRow(`SELECT id FROM nodes WHERE id=? AND label='Source'`, src).Scan(&n) == nil {
			known = append(known, n)
		}
	}
	if ids := mergeSourceIDs(edgeSourceIDs(q, a, b, pred), known); len(ids) > 0 {
		props["source_ids"] = ids
	}
	if err := s.link(q, a, b, pred, props, !boolArg(args, "former")); err != nil {
		return nil, err
	}
	for _, n := range known {
		if err := s.link(q, a, n, "EVIDENCED_BY", nil, true); err != nil {
			return nil, err
		}
	}
	return map[string]any{"id": a, "status": "saved", "type": pred, "subject_id": a, "object_id": b, "former": boolArg(args, "former")}, nil
}

const maxEdgeSources = 20

// edgeSourceIDs returns the source ids stored on an existing relation.
func edgeSourceIDs(q dbq, src, dst int64, kind string) []int64 {
	var raw string
	if q.QueryRow(`SELECT props FROM edges WHERE src=? AND dst=? AND type=? LIMIT 1`, src, dst, kind).Scan(&raw) != nil {
		return nil
	}
	var p struct {
		Sources []int64 `json:"source_ids"`
	}
	_ = json.Unmarshal([]byte(raw), &p)
	return p.Sources
}

// mergeSourceIDs appends new ids to old ones without repeats, keeping the
// most recent maxEdgeSources.
func mergeSourceIDs(old, add []int64) []int64 {
	out := append([]int64(nil), old...)
	for _, id := range add {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) > maxEdgeSources {
		out = out[len(out)-maxEdgeSources:]
	}
	return out
}

type entRef struct {
	name, typ, kind string
	aliases         []string
}

func entityArg(v, alt any, typ, kind string) entRef {
	if v == nil {
		v = alt
	}
	e := entRef{typ: typ, kind: kind}
	switch x := v.(type) {
	case string:
		e.name = strings.TrimSpace(x)
	case map[string]any:
		e.name = first(x, "name", "entity", "title", "label")
		if t := str(x, "type"); t != "" {
			e.typ = t
		}
		if k := str(x, "kind"); k != "" {
			e.kind = k
		}
		switch a := x["aliases"].(type) {
		case []any:
			for _, s := range a {
				if t, ok := s.(string); ok {
					e.aliases = append(e.aliases, t)
				}
			}
		case string:
			e.aliases = []string{a}
		}
	}
	return e
}

func (s *Service) linkAbout(q dbq, id int64, v any) error {
	var list []any
	switch x := v.(type) {
	case []any:
		list = x
	case nil:
	default:
		list = []any{x}
	}
	for _, a := range list {
		e := entityArg(a, nil, "", "")
		if e.name == "" {
			continue
		}
		eid, err := s.resolveEntity(q, e.name, e.typ, e.kind, e.aliases)
		if err != nil {
			return err
		}
		if err := s.link(q, id, eid, "ABOUT", nil, true); err != nil {
			return err
		}
	}
	return nil
}

var entityLabels = map[string]string{"system": "System", "team": "Team", "person": "Person", "technology": "Technology"}

const sharedLabels = `('System','Technology','Entity','Team','Person','Project')`

// findEntity returns the id of an entity answering to name, or 0.
func (s *Service) findEntity(q dbq, name string) int64 {
	var id int64
	_ = q.QueryRow(`SELECT n.id FROM aliases a JOIN nodes n ON n.id=a.node_id
		WHERE a.alias_norm=? AND n.status!='merged' AND n.label IN `+sharedLabels+` ORDER BY n.id LIMIT 1`, normKey(name)).Scan(&id)
	return id
}

// resolveEntity finds the entity a name or alias refers to, or creates it.
// Entities are shared across projects.
func (s *Service) resolveEntity(q dbq, name, typ, kind string, aliases []string) (int64, error) {
	norm := normKey(name)
	if norm == "" {
		return 0, fmt.Errorf("entity name is required")
	}
	id := s.findEntity(q, name)
	if id == 0 {
		label := entityLabels[strings.ToLower(typ)]
		if label == "" {
			label = "System"
			if kind == "" {
				kind = typ
			}
		}
		props, _ := json.Marshal(map[string]any{"kind": kind})
		now := time.Now().Unix()
		evec, emodel := s.embedDoc(name + " " + kind)
		err := q.QueryRow(`INSERT INTO nodes(label,key,name,summary,props,confidence,scope,project_key,embedding,emb_model,created_at,updated_at)
			VALUES(?,?,?,?,?,0.9,'global','',?,?,?,?)
			ON CONFLICT(label,key,project_key) DO UPDATE SET updated_at=excluded.updated_at, status='active'
			RETURNING id`, label, norm, name, kind, string(props), encodeVec(evec), emodel, now, now).Scan(&id)
		if err != nil {
			return 0, err
		}
		if err := ftsPut(q, id, name, kind, strings.Join(aliases, " ")); err != nil {
			return 0, err
		}
	} else if kind != "" {
		_, _ = q.Exec(`UPDATE nodes SET summary=? WHERE id=? AND summary=''`, kind, id)
	}
	for _, a := range append([]string{name}, aliases...) {
		if k := normKey(a); k != "" {
			if _, err := q.Exec(`INSERT OR IGNORE INTO aliases(alias_norm,node_id) VALUES(?,?)`, k, id); err != nil {
				return 0, err
			}
		}
	}
	return id, nil
}

type batchItem struct {
	kind string
	args map[string]any
}

var batchKinds = map[string]string{
	"relation": "record_relation", "relationship": "record_relation", "edge": "record_relation", "link": "record_relation",
	"fact": "record_fact", "knowledge": "record_fact", "note": "record_fact", "architecture": "record_fact",
	"question": "record_question", "open_question": "record_question", "follow_up": "record_question",
	"decision": "record_decision", "lesson": "record_lesson", "learning": "record_lesson",
	"problem_solution": "record_problem_solution", "problem": "record_problem_solution", "bug": "record_problem_solution", "fix": "record_problem_solution", "incident": "record_problem_solution",
	"preference": "record_preference", "standard": "record_preference", "idea": "record_idea",
}

// batchAliases maps field names models commonly use onto the canonical ones, per record kind.
var batchAliases = map[string]map[string][]string{
	"record_relation":         {"predicate": {"relation", "verb", "rel", "relationship"}, "detail": {"description", "details", "note", "notes"}, "subject": {"from", "source", "src"}, "object": {"to", "target", "dst"}},
	"record_fact":             {"statement": {"name", "text", "fact", "content", "claim", "title", "summary"}, "detail": {"description", "details", "notes", "body"}, "about": {"entities", "refs", "systems"}},
	"record_question":         {"question": {"name", "text", "title", "q"}, "context": {"summary", "description", "details"}, "about": {"entities", "refs", "systems"}},
	"record_decision":         {"title": {"name", "text", "decision"}, "rationale": {"summary", "description", "why", "reason", "details"}},
	"record_lesson":           {"title": {"name", "text", "lesson"}, "detail": {"summary", "description", "details", "body"}},
	"record_problem_solution": {"solution": {"fix", "resolution"}, "problem": {"bug", "issue", "text"}, "problem_detail": {"problem_description"}, "solution_detail": {"solution_description", "fix_detail"}},
	"record_preference":       {"subject": {"name", "topic", "about", "area"}, "stance": {"summary", "text", "preference", "description", "value"}},
	"record_idea":             {"title": {"name", "text", "idea"}, "detail": {"summary", "description", "details"}},
}

func normalizeBatchItem(m map[string]any) (batchItem, error) {
	if inner, ok := m["data"].(map[string]any); ok {
		cp := map[string]any{"type": m["type"], "kind": m["kind"]}
		for k, v := range inner {
			cp[k] = v
		}
		m = cp
	}
	raw := strings.ToLower(strings.NewReplacer(" ", "_", "-", "_").Replace(first(m, "type", "kind")))
	kind := batchKinds[strings.TrimPrefix(raw, "record_")]
	if kind == "" {
		return batchItem{}, fmt.Errorf("unknown type %q; use relation, fact, question, decision, lesson, problem_solution, preference or idea", raw)
	}
	args := make(map[string]any, len(m))
	for k, v := range m {
		if k != "type" && k != "kind" {
			args[k] = v
		}
	}
	for canon, alts := range batchAliases[kind] {
		if _, ok := args[canon]; ok {
			continue
		}
		for _, a := range alts {
			if v, ok := args[a]; ok {
				args[canon] = v
				delete(args, a)
				break
			}
		}
	}
	return batchItem{kind, args}, nil
}

func (s *Service) recordBatch(args map[string]any) (any, error) {
	items, _ := args["items"].([]any)
	if len(items) == 0 {
		return nil, fmt.Errorf("items is required")
	}
	if len(items) > 200 {
		return nil, fmt.Errorf("batch limit is 200 items")
	}
	shared := map[string]any{}
	for _, k := range []string{"source_ids", "project_key", "repo_path", "cwd", "project"} {
		if v, ok := args[k]; ok {
			shared[k] = v
		}
	}
	var results []map[string]any
	var failed int
	for i, item := range items {
		m, ok := item.(map[string]any)
		var bi batchItem
		var err error
		if !ok {
			err = fmt.Errorf("item must be an object")
		} else if bi, err = normalizeBatchItem(m); err == nil {
			for k, v := range shared {
				if _, has := bi.args[k]; !has {
					bi.args[k] = v
				}
			}
			var res any
			if res, err = s.recordOne(bi.kind, bi.args); err == nil {
				r := map[string]any{"index": i, "ok": true, "type": strings.TrimPrefix(bi.kind, "record_")}
				if rm, ok := res.(map[string]any); ok {
					r["id"] = rm["id"]
					if rm["status"] == "skipped" {
						r["skipped"] = true
					}
				}
				results = append(results, r)
				continue
			}
		}
		failed++
		results = append(results, map[string]any{"index": i, "ok": false, "error": err.Error()})
	}
	out := map[string]any{"saved": len(items) - failed, "failed": failed, "results": results}
	if failed > 0 {
		out["hint"] = `Resend only the failed items. Example: {"type":"relation","subject":"A","predicate":"ingests from","object":"B"}`
	}
	return out, nil
}

func (s *Service) supersede(args map[string]any) (any, error) {
	old := parseID(firstAny(args, "old_id", "id"))
	nw := parseID(firstAny(args, "new_id", "by"))
	if old == 0 || nw == 0 {
		return nil, fmt.Errorf("old_id and new_id are required")
	}
	err := s.tx(func(q dbq) error {
		for _, id := range []int64{old, nw} {
			var x int64
			if q.QueryRow(`SELECT id FROM nodes WHERE id=?`, id).Scan(&x) != nil {
				return fmt.Errorf("no memory with id %d", id)
			}
		}
		if err := setStatus(q, old, "superseded"); err != nil {
			return err
		}
		return s.link(q, nw, old, "SUPERSEDES", map[string]any{"reason": first(args, "reason")}, true)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"status": "saved", "old_id": old, "new_id": nw}, nil
}

func firstAny(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil && v != "" {
			return v
		}
	}
	return nil
}

func (s *Service) flag(args map[string]any) (any, error) {
	id := parseID(firstAny(args, "node_id", "id"))
	if id == 0 {
		return nil, fmt.Errorf("node_id is required")
	}
	err := s.tx(func(q dbq) error {
		res, err := q.Exec(`UPDATE nodes SET confidence=MIN(confidence,0.2), status='flagged', updated_at=MAX(?, updated_at+1)
			WHERE id=? AND label NOT IN ('Source')`, time.Now().Unix(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("no memory with id %d", id)
		}
		_, err = q.Exec(`INSERT INTO review(node_id, reason, created_at) VALUES(?,?,?)`, id, first(args, "note", "reason"), time.Now().Unix())
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"status": "flagged", "id": id}, nil
}

// Predicates: canonical relation types, with common phrasings. Passive phrasings
// swap subject and object ("X is owned by Y" is "Y OWNS X").
var predicateForward = map[string][]string{
	"INGESTS_FROM":       {"ingests from", "ingests data from", "pulls from", "pulls data from", "loads from", "extracts from", "sources from", "gets data from", "receives data from", "imports from", "ingests"},
	"PUBLISHES_TO":       {"publishes to", "sends to", "pushes to", "emits to", "posts to", "streams to", "exports to"},
	"CONSUMES":           {"consumes", "consumes from", "subscribes to", "listens to"},
	"PRODUCES":           {"produces", "generates", "emits", "creates"},
	"READS_FROM":         {"reads from", "queries", "reads", "selects from", "looks up"},
	"WRITES_TO":          {"writes to", "loads into", "stores in", "persists to", "inserts into", "saves to", "writes"},
	"CALLS":              {"calls", "invokes", "requests", "hits"},
	"DEPENDS_ON":         {"depends on", "requires", "needs", "relies on"},
	"OWNS":               {"owns", "owner of", "is the owner of", "responsible for", "is responsible for", "manages"},
	"MAINTAINS":          {"maintains", "supports", "is on call for", "on call for", "operates"},
	"MEMBER_OF":          {"member of", "is a member of", "works on", "reports to"},
	"PART_OF":            {"part of", "is part of", "belongs to", "component of"},
	"HOSTED_ON":          {"hosted on", "is hosted on", "runs on", "is running on"},
	"DEPLOYED_TO":        {"deployed to", "deploys to", "is deployed to"},
	"STORES":             {"stores", "holds", "keeps"},
	"EXPOSES":            {"exposes", "serves", "provides", "offers"},
	"AUTHENTICATES_WITH": {"authenticates with", "authenticates via", "logs in with"},
	"SECURED_BY":         {"secured by", "is secured by", "encrypted with", "protected by"},
	"REPLACED_BY":        {"replaced by", "is replaced by", "migrated to", "superseded by"},
	"SYNCS_WITH":         {"syncs with", "replicates to", "synchronizes with", "mirrors"},
	"TRIGGERS":           {"triggers", "schedules", "kicks off", "starts", "orchestrates", "launches"},
	"MONITORS":           {"monitors", "alerts on", "observes", "watches"},
	"USES":               {"uses", "is built with", "built on", "written in", "is written in"},
	"CONTAINS":           {"contains", "includes", "has"},
}

var predicateInverse = map[string][]string{
	"INGESTS_FROM": {"is ingested by", "ingested by", "feeds", "feeds into"},
	"CONSUMES":     {"is consumed by", "consumed by"},
	"READS_FROM":   {"is read by", "read by", "is queried by"},
	"WRITES_TO":    {"is written by", "is loaded by"},
	"CALLS":        {"is called by", "called by"},
	"DEPENDS_ON":   {"is depended on by", "is a dependency of", "dependency of"},
	"OWNS":         {"is owned by", "owned by"},
	"MAINTAINS":    {"is maintained by", "maintained by", "is supported by", "is run by"},
	"USES":         {"is used by", "used by"},
	"TRIGGERS":     {"is triggered by", "triggered by"},
	"MONITORS":     {"is monitored by", "monitored by"},
	"PRODUCES":     {"is produced by", "produced by", "is generated by"},
	"PUBLISHES_TO": {"receives from"},
}

type predHit struct {
	typ  string
	swap bool
}

var predicateLookup = func() map[string]predHit {
	m := map[string]predHit{}
	for t, ps := range predicateForward {
		for _, p := range ps {
			m[p] = predHit{t, false}
		}
	}
	for t, ps := range predicateInverse {
		for _, p := range ps {
			if _, ok := m[p]; !ok {
				m[p] = predHit{t, true}
			}
		}
	}
	return m
}()

// normalizePredicate maps free text to a canonical type and whether subject
// and object swap. Unknown phrases become RELATED_TO (the phrase is kept on the edge).
func normalizePredicate(phrase string) (string, bool) {
	up := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(phrase), " ", "_"))
	if _, ok := predicateForward[up]; ok {
		return up, false
	}
	p := normKey(strings.ReplaceAll(phrase, "_", " "))
	if h, ok := predicateLookup[p]; ok {
		return h.typ, h.swap
	}
	w := strings.Fields(p)
	for i := range w { // one qualifier word: "ingests nightly from"
		if h, ok := predicateLookup[strings.Join(append(append([]string{}, w[:i]...), w[i+1:]...), " ")]; ok && len(w) > 2 {
			return h.typ, h.swap
		}
	}
	for n := len(w) - 1; n >= 2; n-- { // a known phrase inside a longer one
		for i := 0; i+n <= len(w); i++ {
			if h, ok := predicateLookup[strings.Join(w[i:i+n], " ")]; ok {
				return h.typ, h.swap
			}
		}
	}
	return "RELATED_TO", false
}

func (s *Service) writer() {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-tick.C:
			s.drain()
		}
	}
}

// requeueStale returns jobs a crashed process left running to the queue.
func (s *Service) requeueStale() {
	_, _ = s.db.Exec(`UPDATE jobs SET status='pending' WHERE status='running'`)
}

// drain applies pending jobs. A job is claimed with a conditional update, so
// two processes sharing the database never run the same job twice.
func (s *Service) drain() {
	if s.Degraded() != "" {
		return
	}
	// A re-embed job belongs to the model it names; only a process running
	// that model may work on it.
	type job struct {
		id        int64
		kind, raw string
	}
	batch, err := queryKept(&s.db, "pending jobs", func(rows *sql.Rows) (j job, err error) {
		err = rows.Scan(&j.id, &j.kind, &j.raw)
		return j, err
	}, `SELECT id, kind, payload FROM jobs WHERE status='pending' AND (kind!='reembed' OR payload=?) ORDER BY id LIMIT 20`, reembedPayload(s.liveModel()))
	if err != nil {
		slog.Warn("memory: pending jobs wait for the next pass", "err", err)
		return
	}
	for _, j := range batch {
		res, err := s.db.Exec(`UPDATE jobs SET status='running' WHERE id=? AND status='pending'`, j.id)
		if err != nil {
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		var args map[string]any
		_ = json.Unmarshal([]byte(j.raw), &args)
		var jerr error
		switch j.kind {
		case "memory_ingest":
			_, jerr = s.ingestArgs(args)
		case "reembed":
			// One batch per pass keeps other jobs and writers moving; the
			// job goes back to pending until nothing is left.
			e := s.es.active.Load()
			if e == nil {
				_, _ = s.db.Exec(`UPDATE jobs SET status='pending' WHERE id=?`, j.id)
				continue
			}
			left, err := s.reembedStep(e)
			if err == nil && left > 0 {
				_, _ = s.db.Exec(`UPDATE jobs SET status='pending' WHERE id=?`, j.id)
				continue
			}
			jerr = err
		default:
			_, jerr = s.Record(j.kind, args)
		}
		status, msg := "done", ""
		if jerr != nil {
			status, msg = "error", jerr.Error()
		}
		_, _ = s.db.Exec(`UPDATE jobs SET status=?, error=? WHERE id=?`, status, msg, j.id)
	}
}

// Enqueue stores a write for the daemon to apply. Used when the daemon is down.
func (s *Service) Enqueue(kind string, args map[string]any) (int64, error) {
	raw, _ := json.Marshal(args)
	res, err := s.db.Exec(`INSERT INTO jobs(kind, payload, created_at) VALUES(?,?,?)`, kind, string(raw), time.Now().Unix())
	if err != nil {
		return 0, s.noteWriteErr(err)
	}
	id, _ := res.LastInsertId()
	return id, nil
}

// Review lists flagged rows.
func (s *Service) Review() (any, error) {
	out, err := queryAll(&s.db, "flagged rows", func(rows *sql.Rows) (map[string]any, error) {
		var id, nid, at int64
		var label, name, reason string
		if err := rows.Scan(&id, &nid, &label, &name, &reason, &at); err != nil {
			return nil, err
		}
		return map[string]any{"id": id, "node_id": nid, "label": label, "name": name, "reason": reason, "created_at": at}, nil
	}, `SELECT review.id, nodes.id, nodes.label, nodes.name, review.reason, review.created_at FROM review JOIN nodes ON nodes.id = review.node_id ORDER BY review.id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out, nil
}
