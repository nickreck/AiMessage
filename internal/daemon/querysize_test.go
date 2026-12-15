package daemon

import (
	"net/http/httptest"
	"testing"
)

func TestQuerySize(t *testing.T) {
	cases := map[string]bool{
		"/a?cols=120&rows=40": true,
		"/a":                  false,
		"/a?cols=0&rows=40":   false,
		"/a?cols=x&rows=40":   false,
		"/a?cols=5000&rows=4": false,
	}
	for url, want := range cases {
		c, r, ok := querySize(httptest.NewRequest("GET", url, nil))
		if ok != want {
			t.Errorf("%s: ok=%v want %v", url, ok, want)
		}
		if ok && (c != 120 || r != 40) {
			t.Errorf("%s: got %dx%d", url, c, r)
		}
	}
}
