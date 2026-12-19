package config

import "testing"

func TestValidateRubricLibrary(t *testing.T) {
	ok := RubricEntry{ID: "tone", Name: "Tone", Projects: []string{"*"}}
	if err := ValidateRubricLibrary(nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRubricLibrary([]RubricEntry{ok}); err != nil {
		t.Fatal(err)
	}
	for name, l := range map[string][]RubricEntry{
		"bad id":    {{ID: "Bad Id", Name: "x", Projects: []string{"*"}}},
		"no name":   {{ID: "a", Name: " ", Projects: []string{"*"}}},
		"dup id":    {ok, {ID: "tone", Name: "Other", Projects: []string{"*"}}},
		"dup name":  {ok, {ID: "b", Name: "TONE", Projects: []string{"*"}}},
		"projects":  {{ID: "a", Name: "A"}},
		"empty prj": {{ID: "a", Name: "A", Projects: []string{" "}}},
	} {
		if err := ValidateRubricLibrary(l); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	e := RubricEntry{Projects: []string{"app"}}
	if !e.AllowedIn("app") || e.AllowedIn("other") || e.AllowedIn("") {
		t.Error("AllowedIn")
	}
}
