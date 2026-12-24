package wire

import (
	"net/http"
	"strings"
	"testing"
)

// Every route is a method and a /v1 path, listed once, and none is an admin route.
func TestRoutesAreClientRoutes(t *testing.T) {
	methods := map[string]bool{http.MethodGet: true, http.MethodPost: true, http.MethodPut: true, http.MethodDelete: true}
	seen := map[string]bool{}
	for _, rt := range Routes() {
		method, path, ok := strings.Cut(rt, " ")
		if !ok || !methods[method] || !strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/v1/admin/") {
			t.Errorf("route %q is not a client route: want a method, a space and a /v1 path outside /v1/admin", rt)
		}
		if seen[rt] {
			t.Errorf("route %q is listed twice", rt)
		}
		seen[rt] = true
	}
	if len(seen) == 0 {
		t.Fatal("no routes")
	}
}

// Each call returns its own list, so a caller that changes it changes nobody else's.
func TestRoutesReturnsACopy(t *testing.T) {
	Routes()[0] = "changed"
	if Routes()[0] == "changed" {
		t.Error("Routes returned a shared slice")
	}
}
