package memory

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type mergeGroup struct {
	keep  int64
	drops []int64
	names map[int64]string
}

// entityClusters groups shared-name entities that answer to a common alias.
func (s *Service) entityClusters() ([]mergeGroup, error) {
	rows, err := s.db.Query(`SELECT n.id, n.label, n.name, (SELECT COUNT(*) FROM edges e WHERE e.src=n.id OR e.dst=n.id) FROM nodes n WHERE n.label IN ('System','Technology','Entity','Team','Person') AND n.status!='merged'`)
	if err != nil {
		return nil, err
	}
	deg := map[int64]int{}
	names := map[int64]string{}
	for rows.Next() {
		var id int64
		var label, name string
		var d int
		if err := rows.Scan(&id, &label, &name, &d); err != nil {
			rows.Close()
			return nil, fmt.Errorf("reading entities: %w", err)
		}
		deg[id], names[id] = d, label+":"+name
	}
	err = rowsDone(rows, "entities")
	rows.Close()
	if err != nil {
		return nil, err
	}
	parent := map[int64]int64{}
	var find func(int64) int64
	find = func(i int64) int64 {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for id := range deg {
		parent[id] = id
	}
	arows, err := s.db.Query(`SELECT alias_norm, node_id FROM aliases ORDER BY alias_norm`)
	if err != nil {
		return nil, err
	}
	byAlias := map[string][]int64{}
	for arows.Next() {
		var a string
		var id int64
		if err := arows.Scan(&a, &id); err != nil {
			arows.Close()
			return nil, fmt.Errorf("reading aliases: %w", err)
		}
		if _, ok := deg[id]; ok {
			byAlias[a] = append(byAlias[a], id)
		}
	}
	err = rowsDone(arows, "aliases")
	arows.Close()
	if err != nil {
		return nil, err
	}
	for _, ids := range byAlias {
		for _, o := range ids[1:] {
			parent[find(o)] = find(ids[0])
		}
	}
	groups := map[int64][]int64{}
	for id := range deg {
		groups[find(id)] = append(groups[find(id)], id)
	}
	var out []mergeGroup
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		sort.Slice(g, func(i, j int) bool {
			if deg[g[i]] != deg[g[j]] {
				return deg[g[i]] > deg[g[j]]
			}
			return g[i] < g[j]
		})
		out = append(out, mergeGroup{keep: g[0], drops: g[1:], names: names})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].keep < out[j].keep })
	return out, nil
}

func (s *Service) mergeEntity(q dbq, keep, drop int64) error {
	for _, st := range []string{
		`UPDATE edges SET src=? WHERE src=?`,
		`UPDATE edges SET dst=? WHERE dst=?`,
		`UPDATE OR IGNORE aliases SET node_id=? WHERE node_id=?`,
	} {
		if _, err := q.Exec(st, keep, drop); err != nil {
			return err
		}
	}
	for _, st := range []string{
		`DELETE FROM aliases WHERE node_id=?`,
		`UPDATE nodes SET status='merged' WHERE id=?`,
		`DELETE FROM nodes_fts WHERE rowid=?`,
	} {
		if _, err := q.Exec(st, drop); err != nil {
			return err
		}
	}
	return nil
}

// dedupeEdges collapses edges with the same endpoints and type, keeping the
// active one and the summed evidence.
func dedupeEdges(q dbq) error {
	_, err := q.Exec(`UPDATE edges SET evidence_count = (SELECT SUM(e2.evidence_count) FROM edges e2 WHERE e2.src=edges.src AND e2.dst=edges.dst AND e2.type=edges.type),
		active = (SELECT MAX(e2.active) FROM edges e2 WHERE e2.src=edges.src AND e2.dst=edges.dst AND e2.type=edges.type)
		WHERE id IN (SELECT MIN(id) FROM edges GROUP BY src,dst,type HAVING COUNT(*)>1)`)
	if err != nil {
		return err
	}
	_, err = q.Exec(`DELETE FROM edges WHERE id NOT IN (SELECT MIN(id) FROM edges GROUP BY src,dst,type)`)
	return err
}

type nearDup struct{ keep, drop int64 }

func tokenSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(normKey(s)) {
		m[stem(w)] = true
	}
	return m
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

const nearDupThreshold = 0.85

// nearDuplicates finds active knowledge nodes in one label and scope whose
// wording is nearly identical. The newer one stays.
func (s *Service) nearDuplicates() ([]nearDup, error) {
	rows, err := s.db.Query(`SELECT id, label, scope, project_key, name || ' ' || summary FROM nodes WHERE status='active' AND label IN ('Fact','Lesson','Decision','Idea','Question','Problem','Solution','Preference') ORDER BY id`)
	if err != nil {
		return nil, err
	}
	type item struct {
		id   int64
		toks map[string]bool
	}
	groups := map[string][]item{}
	for rows.Next() {
		var id int64
		var label, scope, project, text string
		if err := rows.Scan(&id, &label, &scope, &project, &text); err != nil {
			rows.Close()
			return nil, fmt.Errorf("reading records: %w", err)
		}
		k := label + "|" + scope + "|" + project
		if len(groups[k]) < 400 {
			groups[k] = append(groups[k], item{id, tokenSet(text)})
		}
	}
	err = rowsDone(rows, "records")
	rows.Close()
	if err != nil {
		return nil, err
	}
	var out []nearDup
	gone := map[int64]bool{}
	for _, g := range groups {
		for i := range g {
			for j := i + 1; j < len(g); j++ {
				if gone[g[i].id] || gone[g[j].id] {
					continue
				}
				if jaccard(g[i].toks, g[j].toks) >= nearDupThreshold {
					out = append(out, nearDup{keep: g[j].id, drop: g[i].id})
					gone[g[i].id] = true
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].drop < out[j].drop })
	return out, nil
}

type vagueEdge struct {
	id, src, dst int64
	typ          string
	swap         bool
}

// Tidy cleans up the graph: merges entities that share a name or alias,
// remaps vague RELATED_TO relations whose phrase has a canonical predicate,
// drops self-loops, supersedes near-duplicate records and queues
// low-confidence records for review. Without apply it only reports. Applying
// first writes a backup next to the database.
func (s *Service) Tidy(apply bool) (any, error) {
	groups, err := s.entityClusters()
	if err != nil {
		return nil, err
	}
	dups, err := s.nearDuplicates()
	if err != nil {
		return nil, err
	}
	vague := s.vagueRelationsTx(&s.db)
	var loops int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM edges WHERE src=dst`).Scan(&loops)
	var lowConf int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM nodes WHERE status='active' AND confidence<0.3 AND label NOT IN ` + entityLabelList + ` AND id NOT IN (SELECT node_id FROM review)`).Scan(&lowConf)

	merges := []string{}
	for _, g := range groups {
		var drops []string
		for _, d := range g.drops {
			drops = append(drops, g.names[d])
		}
		merges = append(merges, fmt.Sprintf("keep %s, merge %s", g.names[g.keep], strings.Join(drops, ", ")))
	}
	res := map[string]any{"apply": apply, "dry_run": !apply, "merges": merges, "near_duplicates": len(dups),
		"remap_relations": len(vague), "self_loops": loops, "flag_for_review": lowConf}
	if !apply {
		return res, nil
	}
	if r := s.Degraded(); r != "" {
		return degradedResult(r, ""), nil
	}
	backup, err := s.backup("pre-tidy")
	if err != nil {
		return nil, fmt.Errorf("backup failed, database unchanged: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.tx(func(q dbq) error {
		for _, g := range groups {
			for _, d := range g.drops {
				if err := s.mergeEntity(q, g.keep, d); err != nil {
					return err
				}
			}
		}
		for _, v := range s.vagueRelationsTx(q) {
			src, dst := v.src, v.dst
			if v.swap {
				src, dst = dst, src
			}
			if _, err := q.Exec(`UPDATE edges SET src=?, dst=?, type=? WHERE id=?`, src, dst, v.typ, v.id); err != nil {
				return err
			}
		}
		if _, err := q.Exec(`DELETE FROM edges WHERE src=dst`); err != nil {
			return err
		}
		if err := dedupeEdges(q); err != nil {
			return err
		}
		for _, d := range dups {
			if err := setStatus(q, d.drop, "superseded"); err != nil {
				return err
			}
			if err := s.link(q, d.keep, d.drop, "SUPERSEDES", map[string]any{"reason": "near-duplicate merged by tidy"}, true); err != nil {
				return err
			}
		}
		_, err := q.Exec(`INSERT INTO review(node_id, reason, created_at) SELECT id, 'low confidence', ? FROM nodes WHERE status='active' AND confidence<0.3 AND label NOT IN `+entityLabelList+` AND id NOT IN (SELECT node_id FROM review)`, time.Now().Unix())
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("tidy failed (%v); database unchanged, backup at %s", err, backup)
	}
	res["backup"] = backup
	res["merged"] = len(merges)
	return res, nil
}

// vagueRelationsTx re-reads inside the transaction (the plan may be stale).
func (s *Service) vagueRelationsTx(q dbq) []vagueEdge {
	rows, err := q.Query(`SELECT id, src, dst, props FROM edges WHERE type='RELATED_TO' AND active=1`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []vagueEdge
	for rows.Next() {
		var v vagueEdge
		var props string
		if err := rows.Scan(&v.id, &v.src, &v.dst, &props); err != nil {
			warnSkippedRow("vague relations", err)
			continue
		}
		if said, _ := jsonMap(props)["predicate_text"].(string); said != "" {
			if t, sw := normalizePredicate(said); t != "RELATED_TO" {
				v.typ, v.swap = t, sw
				out = append(out, v)
			}
		}
	}
	if err := rowsDone(rows, "vague relations"); err != nil {
		slog.Warn("memory: tidy leaves some vague relations for the next run", "err", err)
	}
	return out
}

// backup writes a consistent copy of the database next to it (0600).
func (s *Service) backup(label string) (string, error) {
	dest := filepath.Join(filepath.Dir(s.path), fmt.Sprintf("memory.backup-%s-%s.db", time.Now().Format("20060102-150405"), label))
	if err := os.WriteFile(dest, nil, 0o600); err != nil {
		return "", err
	}
	if err := os.Remove(dest); err != nil {
		return "", err
	}
	if _, err := s.db.Exec(`VACUUM INTO ?`, dest); err != nil {
		return "", err
	}
	_ = os.Chmod(dest, 0o600)
	return dest, nil
}
