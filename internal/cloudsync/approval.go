package cloudsync

import (
	"errors"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/skills"
	"github.com/nickreck/guild/internal/store"
)

// ErrNotShared: an approval of content that no synced repo shares as something needing approval.
var ErrNotShared = errors.New("no synced repo shares a rubric or skill that needs approval with this sha256")

// SharedItems lists the items of every synced repo's shared settings, with what this Mac makes of
// each (SharedFor). With secrets set, each skill's secret references are looked up too.
func SharedItems(st *store.Store, cfg config.Config, secrets *skills.Resolver) ([]SharedItem, error) {
	out := []SharedItem{}
	for _, r := range cfg.Repos {
		sh, err := SharedFor(st, cfg, r.Name, secrets)
		if err != nil {
			return nil, err
		}
		out = append(out, sh.Items...)
	}
	return out, nil
}

// Approve approves the shared content with the sha256 for use on this Mac, or with approve false
// withdraws the approval. Only content a synced repo shares now, and that needs approval, can be
// approved; it stays approved, for any repo that shares it, until it is withdrawn. Content that
// changes has another sha256 and needs approving again.
func Approve(st *store.Store, cfg config.Config, sha256 string, approve bool, now time.Time) error {
	if !approve {
		return st.RevokeCloudApproval(sha256)
	}
	items, err := SharedItems(st, cfg, nil)
	if err != nil {
		return err
	}
	for _, it := range items {
		if it.SHA256 == sha256 && it.NeedsApproval {
			return st.ApproveCloud(sha256, now)
		}
	}
	return ErrNotShared
}
