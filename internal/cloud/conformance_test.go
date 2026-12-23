//go:build integration

package cloud

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/cloudtest"
	"github.com/nickreck/guild/cloudapi/conformance"
)

// The service keeps the contract the Guild client is tested against.
func TestConformance(t *testing.T) {
	conformance.Run(t, func(t *testing.T, gh *cloudtest.GitHub, ping time.Duration) string {
		srv, err := New(Options{DB: filepath.Join(t.TempDir(), "cloud.db"), GitHubAPI: gh.URL, PingInterval: ping})
		if err != nil {
			t.Fatal(err)
		}
		hs := httptest.NewServer(srv)
		t.Cleanup(func() {
			srv.EndFeeds()
			hs.CloseClientConnections()
			hs.Close()
			if err := srv.Close(); err != nil {
				t.Error(err)
			}
		})
		return hs.URL
	})
}
