package cli

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/daemon"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/work"
)

// workQuestionsCmd is `work questions [WORK] [--limit N] [--json]`: the questions builders asked
// the planner and what became of them, for one work item or across all of them.
func workQuestionsCmd(args []string) error {
	var ref string
	path := "/v1/work/questions"
	limit := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
		case args[i] == "--limit" && i+1 < len(args):
			i++
			limit = args[i]
		case strings.HasPrefix(args[i], "-"):
			return usageErr("work questions [WORK] [--limit N] [--json]")
		case ref == "":
			ref = args[i]
		default:
			return usageErr("work questions [WORK] [--limit N] [--json]")
		}
	}
	var wk store.Work
	if ref != "" {
		w, err := workRef(ref)
		if err != nil {
			return err
		}
		wk = w
		path = "/v1/work/" + w.ID + "/questions"
	} else if limit != "" {
		path += "?limit=" + limit
	}
	var reply daemon.QuestionsReply
	if err := client.Do(http.MethodGet, path, nil, &reply); err != nil {
		return err
	}
	if hasFlag(args, "--json") {
		return dumpJSON(reply)
	}
	printQuestions(reply, wk.ID == "")
	return nil
}

func printQuestions(reply daemon.QuestionsReply, showWork bool) {
	s := reply.Summary
	fmt.Printf("%d asked: %d answered alone, %d answered and told, %d sent to the owner, %d waiting; median wait %s\n",
		s.Asked, s.AnsweredAlone, s.AnsweredAndTold, s.SentToOwner, s.Waiting, waitText(int64(s.MedianWaitSeconds)))
	for _, q := range reply.Questions {
		who := q.AskerRole
		if q.Piece != "" {
			who += " " + q.Piece
		}
		where := ""
		if showWork {
			where = "  [" + q.WorkTitle + "]"
		}
		fmt.Printf("#%-5d %-14s %-10s %-11s %6s  %s%s\n", q.ID, q.AskedAt.Local().Format("Jan 02 15:04"), clip(who, 10), questionOutcome(q), waitText(q.WaitSeconds), clip(q.Question, 70), where)
	}
}

// questionOutcome is what became of a question, in the owner's words.
func questionOutcome(q work.QuestionRow) string {
	switch {
	case q.Status == work.QuestionWithOwner:
		return "with owner"
	case q.Status == work.QuestionWaiting:
		return "waiting"
	case q.WentToOwner:
		return "asked owner"
	case q.Disposition == string(work.Inform):
		return "told owner"
	}
	return "answered"
}

func waitText(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	return (time.Duration(sec) * time.Second).String()
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
