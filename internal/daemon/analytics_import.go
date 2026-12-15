package daemon

import (
	"net/http"
	"time"

	"github.com/nickreck/aimessage/internal/analytics"
	"github.com/nickreck/aimessage/internal/sessions"
)

// historyEvery is how often the daemon re-reads history sources while it runs.
const historyEvery = 30 * time.Minute

// prPollEvery is how often sessions with an open PR are checked on GitHub.
const prPollEvery = 2 * time.Minute

// importHistory reads history that predates aimessage (Claude Code
// transcripts, grok prompt logs, git commits of the known repos) into the
// analytics store. It is cheap when nothing changed.
func (s *Server) importHistory() (analytics.ImportResult, error) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return analytics.ImportResult{}, err
	}
	// Repos found under repos_dir count too, not only the saved list; with
	// none saved every transcript would be skipped and the history stay empty.
	cfg.Repos = sessions.Repos(cfg)
	return analytics.ImportHistory(s.store, cfg, analytics.ImportOptions{})
}

// historyLoop imports once at start and then periodically until the daemon quits.
func (s *Server) historyLoop() {
	t := time.NewTicker(historyEvery)
	defer t.Stop()
	for {
		_, _ = s.importHistory()
		select {
		case <-s.quit:
			return
		case <-t.C:
		}
	}
}

func (s *Server) analyticsImport(w http.ResponseWriter, r *http.Request) {
	res, err := s.importHistory()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
