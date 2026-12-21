package daemon

import "testing"

func TestNoTwoTypesShareASchemaName(t *testing.T) {
	_, collisions := buildOpenAPI()
	for _, c := range collisions {
		t.Errorf("two Go types share one schema name, so the second is described by the first's schema (rename one): %s", c)
	}
}
