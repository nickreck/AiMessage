package cli

import (
	"fmt"
	"net/http"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/daemon"
	"github.com/nickreck/aimessage/internal/store"
)

const pieceUsage = "work piece retry WORK PIECE | work piece skip WORK PIECE --confirm"

// workPiecesCmd is `work pieces WORK`: where every piece is in its lifecycle.
func workPiecesCmd(w store.Work, args []string) error {
	var reply daemon.WorkGraphReply
	if err := client.Do(http.MethodGet, "/v1/work/"+w.ID+"/graph", nil, &reply); err != nil {
		return err
	}
	if hasFlag(args, "--json") {
		return dumpJSON(reply)
	}
	if reply.Graph == nil {
		fmt.Println("No plan graph yet.")
		return nil
	}
	for _, p := range reply.Graph.Pieces {
		extra := ""
		switch {
		case p.Status == store.PieceStatusMerged && p.MergedSHA != "":
			extra = "  merged " + p.MergedSHA[:min(8, len(p.MergedSHA))]
		case p.BlockedReason != "":
			extra = "  " + p.BlockedReason
		case p.FailReason != "":
			extra = "  " + p.FailReason
		case p.Branch != "":
			extra = "  " + p.Branch
		}
		if p.Escalations > 0 {
			extra += fmt.Sprintf("  (escalated %dx)", p.Escalations)
		}
		fmt.Printf("  %-14s %-10s %-22s $%.2f  %s%s\n", p.ID, p.Status, p.Model+effortSuffix(p.Effort), p.CostUSD, p.Title, extra)
	}
	return nil
}

// workPieceCmd is `work piece retry|skip WORK PIECE`.
func workPieceCmd(verb string, w store.Work, piece string, args []string) error {
	base := "/v1/work/" + w.ID + "/pieces/" + piece
	switch verb {
	case "retry":
		return workPost(base+"/retry", nil)
	case "skip":
		return workPost(base+"/skip", daemon.WorkPieceSkipRequest{Confirm: hasFlag(args, "--confirm")})
	}
	return usageErr(pieceUsage)
}
