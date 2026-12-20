package eval_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"testing"

	"github.com/nickreck/guild/evalkit"
	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/record"
)

// schema reads one of evalkit's JSON Schemas from the source Guild embeds.
func schema(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := fs.ReadFile(evalkit.Source, "src/evalkit/schemas/"+name)
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// check validates v against the subset of JSON Schema evalkit's schemas use: type, required,
// properties, additionalProperties, items, enum, const, minLength, minItems, maxItems, minimum,
// maximum and exclusiveMinimum. It returns the problems found, each with its path.
func check(s map[string]any, v any, path string) []string {
	var out []string
	bad := func(format string, a ...any) { out = append(out, path+": "+fmt.Sprintf(format, a...)) }
	if want, ok := s["type"].(string); ok && !hasType(v, want) {
		bad("expected %s, got %T", want, v)
		return out
	}
	if c, ok := s["const"]; ok && fmt.Sprint(c) != fmt.Sprint(v) {
		bad("expected %v", c)
	}
	if enum, ok := s["enum"].([]any); ok {
		found := false
		for _, e := range enum {
			found = found || fmt.Sprint(e) == fmt.Sprint(v)
		}
		if !found {
			bad("%v is not one of %v", v, enum)
		}
	}
	switch x := v.(type) {
	case string:
		if m, ok := s["minLength"].(float64); ok && float64(len(x)) < m {
			bad("shorter than %v", m)
		}
	case float64:
		if m, ok := s["minimum"].(float64); ok && x < m {
			bad("below %v", m)
		}
		if m, ok := s["maximum"].(float64); ok && x > m {
			bad("above %v", m)
		}
		if m, ok := s["exclusiveMinimum"].(float64); ok && x <= m {
			bad("not above %v", m)
		}
	case []any:
		if m, ok := s["minItems"].(float64); ok && float64(len(x)) < m {
			bad("fewer than %v items", m)
		}
		if m, ok := s["maxItems"].(float64); ok && float64(len(x)) > m {
			bad("more than %v items", m)
		}
		if items, ok := s["items"].(map[string]any); ok {
			for i, it := range x {
				out = append(out, check(items, it, fmt.Sprintf("%s[%d]", path, i))...)
			}
		}
	case map[string]any:
		for _, r := range asList(s["required"]) {
			if _, ok := x[r.(string)]; !ok {
				bad("missing %s", r)
			}
		}
		props, _ := s["properties"].(map[string]any)
		for k, val := range x {
			if ps, ok := props[k].(map[string]any); ok {
				out = append(out, check(ps, val, path+"."+k)...)
				continue
			}
			switch extra := s["additionalProperties"].(type) {
			case bool:
				if !extra {
					bad("unknown field %s", k)
				}
			case map[string]any:
				out = append(out, check(extra, val, path+"."+k)...)
			}
		}
	}
	return out
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func hasType(v any, want string) bool {
	switch want {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	case "boolean":
		_, ok := v.(bool)
		return ok
	}
	return false
}

// validateBundle checks every record of a bundle against evalkit's schemas.
func validateBundle(t *testing.T, b eval.Bundle) {
	t.Helper()
	for _, f := range []struct {
		name, schema string
		data         []byte
	}{
		{eval.SuiteFile, "suite.json", b.Suite}, {eval.TasksFile, "task.json", b.Tasks},
		{eval.TrialsFile, "trial.json", b.Trials}, {eval.ReferencesFile, "reference.json", b.References},
	} {
		s := schema(t, f.schema)
		for i, rec := range lines(t, f.data) {
			for _, p := range check(s, rec, fmt.Sprintf("%s:%d", f.name, i+1)) {
				t.Error(p)
			}
		}
	}
}

func TestBundlesValidateAgainstEvalkitsSchemas(t *testing.T) {
	golden, _ := goldenBundle(t)
	validateBundle(t, golden)
	for _, target := range []string{record.TargetRequestCost, record.TargetPieceCost} {
		p := november
		p.Target = target
		b, _ := historyExport(t, p)
		validateBundle(t, b)
	}
}

func TestTheValidatorCatchesBadRecords(t *testing.T) {
	trial := schema(t, "trial.json")
	bad := map[string]any{"id": "", "task_id": "t", "variant": "v", "attempt": 0.5, "tags": map[string]any{"a": 1.0}}
	if got := check(trial, bad, "trial"); len(got) != 3 {
		t.Errorf("problems %v, want an empty id, a fractional attempt and a numeric tag", got)
	}
	suite := schema(t, "suite.json")
	if got := check(suite, map[string]any{"name": "x", "tasks": "t", "graders": []any{}, "typo": 1.0}, "suite"); len(got) != 2 {
		t.Errorf("problems %v, want no graders and an unknown field", got)
	}
}
