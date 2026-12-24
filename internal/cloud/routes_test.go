//go:build integration

package cloud

import (
	"testing"

	"github.com/nickreck/guild/cloudapi/wire"
)

// The server declares every route the client calls.
func TestServerDeclaresEveryClientRoute(t *testing.T) {
	e := newEnv(t)
	declared := make(map[string]bool, len(e.srv.routes))
	for _, rt := range e.srv.routes {
		declared[rt.pattern] = true
	}
	for _, rt := range wire.Routes() {
		if !declared[rt] {
			t.Errorf("wire.Routes lists %q, which the server does not declare", rt)
		}
	}
}
