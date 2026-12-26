package cli

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/nickreck/guild/internal/client"
	"github.com/nickreck/guild/internal/daemon"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

const workUsage = "work new OBJECTIVE -r REPO [--base REF] [--title T] [--autonomy 1-9] [--dial NAME=1-5]... [--review-rounds 1-10] [--consult-limit 1-100] [-m|--planner MODEL] [--effort|--planner-effort E] [--attach FILE]...|ls [--all]|show WORK|plan WORK [VERSION]|answer WORK ENTRY TEXT|message WORK TEXT|chat WORK [--json]|autonomy WORK [1-9] [--dial NAME=1-5]...|approve|reject WORK [VERSION] [--raise-to USD]|pause|resume|cancel|close WORK|cap WORK USD|restart WORK manager|worker [PIECE]|graph WORK|pieces WORK|questions [WORK] [--limit N]|events [--work ID] [--since S] [--text] [--format jsonl|csv]|summaries [--since S] [--format csv|jsonl]|piece retry|skip WORK PIECE|pr retry WORK|route simulate|show|WORK PIECE MODEL [EFFORT]"

// workRef finds a work item by id, id prefix, exact title or unique title fragment, among all items.
func workRef(ref string) (store.Work, error) {
	var list daemon.WorkList
	if err := client.Do(http.MethodGet, "/v1/work?all=1", nil, &list); err != nil {
		return store.Work{}, err
	}
	var frag []store.Work
	for _, w := range list.Work {
		if w.ID == ref || strings.EqualFold(w.Title, ref) {
			return w.Work, nil
		}
		if strings.HasPrefix(w.ID, ref) || strings.Contains(strings.ToLower(w.Title), strings.ToLower(ref)) {
			frag = append(frag, w.Work)
		}
	}
	switch len(frag) {
	case 0:
		return store.Work{}, fmt.Errorf("no work item %q (guild work ls --all lists them)", ref)
	case 1:
		return frag[0], nil
	}
	return store.Work{}, fmt.Errorf("%q matches %d work items; use more of the id or title", ref, len(frag))
}

func workCmd(args []string) error {
	if len(args) == 0 {
		return usageErr(workUsage)
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "ls", "list":
		return workList(rest)
	case "new":
		return workNew(rest)
	case "route":
		return workRouteCmd(rest)
	case "rubric":
		return workRubricCmd(rest)
	case "questions":
		return workQuestionsCmd(rest)
	case "events":
		return workEventsCmd(rest)
	case "summaries":
		return workSummariesCmd(rest)
	case "graph":
		if len(rest) == 0 {
			return usageErr(workUsage)
		}
		w, err := workRef(rest[0])
		if err != nil {
			return err
		}
		return workGraphCmd(w, rest[1:])
	case "pieces":
		if len(rest) == 0 {
			return usageErr(workUsage)
		}
		w, err := workRef(rest[0])
		if err != nil {
			return err
		}
		return workPiecesCmd(w, rest[1:])
	case "piece":
		if len(rest) != 3 && len(rest) != 4 {
			return usageErr(pieceUsage)
		}
		w, err := workRef(rest[1])
		if err != nil {
			return err
		}
		return workPieceCmd(rest[0], w, rest[2], rest[3:])
	case "pr":
		if len(rest) != 2 || rest[0] != "retry" {
			return usageErr("work pr retry WORK")
		}
		w, err := workRef(rest[1])
		if err != nil {
			return err
		}
		return workPost("/v1/work/"+w.ID+"/pr/retry", nil)
	case "show", "plan", "answer", "message", "chat", "autonomy", "approve", "reject", "cancel", "restart", "pause", "resume", "close", "cap":
		if len(rest) == 0 {
			return usageErr(workUsage)
		}
		w, err := workRef(rest[0])
		if err != nil {
			return err
		}
		return workOn(verb, w, rest[1:])
	}
	return usageErr(workUsage)
}

func workList(args []string) error {
	path := "/v1/work"
	if hasFlag(args, "--all") {
		path += "?all=1"
	}
	var list daemon.WorkList
	if err := client.Do(http.MethodGet, path, nil, &list); err != nil {
		return err
	}
	if hasFlag(args, "--json") {
		return dumpJSON(list)
	}
	if len(list.Work) == 0 {
		fmt.Println("No work items.")
	}
	for _, w := range list.Work {
		need := ""
		if w.NeedsYou > 0 {
			need = fmt.Sprintf("  needs you: %d", w.NeedsYou)
		}
		state := w.Phase
		if w.Paused {
			state += " (paused)"
		}
		fmt.Printf("%-16s %-18s autonomy %d  plan v%d%s  %s\n", w.ID, state, w.Autonomy, w.PlanVersion, need, w.Title)
	}
	return nil
}

// parseWorkNew reads the arguments of `work new`: the request (without attachments), the files to
// attach and whether to print JSON.
func parseWorkNew(args []string) (req daemon.WorkCreateRequest, attach []string, asJSON bool, err error) {
	var words []string
	intArg := func(v string, dst *int) error {
		n, err := strconv.Atoi(v)
		if err != nil {
			return usageErr(workUsage)
		}
		*dst = n
		return nil
	}
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			i++
			if i >= len(args) {
				return "", usageErr(workUsage)
			}
			return args[i], nil
		}
		var err error
		switch a := args[i]; a {
		case "-r", "--repo":
			req.Repo, err = next()
		case "--base":
			req.Base, err = next()
		case "--title":
			req.Title, err = next()
		case "-m", "--model", "--planner":
			req.PlannerModel, err = next()
		case "--effort", "--planner-effort":
			req.PlannerEffort, err = next()
		case "--attach":
			var f string
			if f, err = next(); err == nil {
				attach = append(attach, f)
			}
		case "--cap":
			var v string
			if v, err = next(); err == nil {
				if req.CostCapUSD, err = strconv.ParseFloat(v, 64); err != nil {
					err = usageErr(workUsage)
				}
			}
		case "--autonomy":
			var v string
			if v, err = next(); err == nil {
				err = intArg(v, &req.Autonomy)
			}
		case "--dial":
			var v string
			if v, err = next(); err == nil {
				err = dialArg(v, &req.Dials)
			}
		case "--review-rounds":
			var v string
			if v, err = next(); err == nil {
				err = intArg(v, &req.ReviewRounds)
			}
		case "--consult-limit":
			var v string
			if v, err = next(); err == nil {
				err = intArg(v, &req.ConsultLimit)
			}
		case "--json":
			asJSON = true
		default:
			if strings.HasPrefix(a, "--") {
				return req, nil, false, fmt.Errorf("unknown flag %s", a)
			}
			words = append(words, a)
		}
		if err != nil {
			return req, nil, false, err
		}
	}
	req.Objective = strings.TrimSpace(strings.Join(words, " "))
	if req.Objective == "" {
		return req, nil, false, usageErr(workUsage)
	}
	return req, attach, asJSON, nil
}

func workNew(args []string) error {
	req, attach, asJSON, err := parseWorkNew(args)
	if err != nil {
		return err
	}
	if req.Attachments, err = quickAttachments(attach); err != nil {
		return err
	}
	return withDaemonErr(func() error {
		if req.Repo == "" {
			var repos daemon.RepoList
			if err := client.Do(http.MethodGet, "/v1/repos", nil, &repos); err != nil {
				return err
			}
			req.Repo = repos.Active
		}
		if req.Repo == "" {
			return errors.New("choose a repo with -r NAME (or guild repo use NAME)")
		}
		var d daemon.WorkDetail
		err := client.Do(http.MethodPost, "/v1/work", req, &d)
		var se *client.StatusError
		if errors.As(err, &se) && se.Code == http.StatusConflict && strings.Contains(se.Body, "budget_warning") {
			fmt.Println(se.Message)
			if !confirm("Start anyway?") {
				return errors.New("not started")
			}
			req.ConfirmBudget = true
			err = client.Do(http.MethodPost, "/v1/work", req, &d)
		}
		if err != nil {
			return err
		}
		if asJSON {
			return dumpJSON(d)
		}
		fmt.Printf("Started %s (%s, autonomy %d %s). Follow it with: guild work show %s\n", d.Work.Title, d.Work.ID, d.Work.Autonomy, d.Policy.Name, d.Work.ID)
		return nil
	})
}

func workOn(verb string, w store.Work, args []string) error {
	base := "/v1/work/" + w.ID
	var d daemon.WorkDetail
	switch verb {
	case "show":
		if err := client.Do(http.MethodGet, base, nil, &d); err != nil {
			return err
		}
		if hasFlag(args, "--json") {
			return dumpJSON(d)
		}
		printWork(d)
		return nil
	case "plan":
		path := base + "/plans"
		if len(args) > 0 {
			path += "/" + args[0]
			var p store.WorkPlan
			if err := client.Do(http.MethodGet, path, nil, &p); err != nil {
				return err
			}
			fmt.Printf("Plan version %d (%s)\n\n%s\n", p.Version, p.State, p.Body)
			return nil
		}
		if err := client.Do(http.MethodGet, base, nil, &d); err != nil {
			return err
		}
		if d.Plan == nil {
			fmt.Println("No plan yet.")
			return nil
		}
		fmt.Printf("Plan version %d (%s)\n\n%s\n", d.Plan.Version, d.Plan.State, d.Plan.Body)
		return nil
	case "answer":
		req := daemon.WorkAnswerRequest{}
		if len(args) == 0 {
			return usageErr("work answer WORK ENTRY TEXT | --you-decide")
		}
		n, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return usageErr("work answer WORK ENTRY TEXT | --you-decide")
		}
		req.Entry = n
		if hasFlag(args[1:], "--you-decide") {
			req.YouDecide = true
		} else {
			req.Text = strings.Join(args[1:], " ")
		}
		return workPost(base+"/answer", req)
	case "message":
		if len(args) == 0 {
			return usageErr("work message WORK TEXT")
		}
		return workPost(base+"/message", daemon.WorkMessageRequest{Text: strings.Join(args, " ")})
	case "chat":
		return workChatCmd(base, args)
	case "autonomy":
		req, err := parseWorkAutonomy(args)
		if err != nil {
			return err
		}
		return workPost(base+"/autonomy", req)
	case "approve", "reject":
		version, asked := 0, false
		if len(args) > 0 {
			if n, err := strconv.Atoi(args[0]); err == nil {
				version, asked, args = n, true, args[1:]
			}
		}
		raise := 0.0
		if i := indexOf(args, "--raise-to"); i >= 0 && i+1 < len(args) {
			v, err := strconv.ParseFloat(args[i+1], 64)
			if err != nil {
				return usageErr("work approve WORK [VERSION] [--raise-to USD]")
			}
			raise = v
			args = append(append([]string{}, args[:i]...), args[i+2:]...)
		}
		if version == 0 && !asked {
			// The version the open approval request asks about (0 for a cost cap request before any plan).
			found := false
			if err := client.Do(http.MethodGet, base, nil, &d); err != nil {
				return err
			}
			for _, it := range d.OpenItems {
				if it.Kind == "approval_request" {
					if v, ok := it.Data["version"].(float64); ok {
						version, found = int(v), true
					}
				}
			}
			if !found {
				return errors.New("nothing is waiting for approval")
			}
		}
		reason := ""
		if i := indexOf(args, "--reason"); i >= 0 && i+1 < len(args) {
			reason = strings.Join(args[i+1:], " ")
		}
		return workPost(base+"/"+verb, daemon.WorkApproveRequest{Version: version, Reason: reason, RaiseTo: raise})
	case "cancel", "pause", "resume", "close":
		return workPost(base+"/"+verb, nil)
	case "cap":
		if len(args) != 1 {
			return usageErr("work cap WORK USD   (0 removes the item's own cap)")
		}
		usd, err := strconv.ParseFloat(strings.TrimPrefix(args[0], "$"), 64)
		if err != nil {
			return usageErr("work cap WORK USD   (0 removes the item's own cap)")
		}
		return workPost(base+"/cap", daemon.WorkCapRequest{USD: usd})
	case "restart":
		if len(args) < 1 || len(args) > 2 || (args[0] != "manager" && args[0] != "worker") {
			return usageErr("work restart WORK manager|worker [PIECE]")
		}
		req := daemon.WorkRestartRequest{Role: args[0]}
		if len(args) == 2 {
			req.Piece = args[1]
		}
		return workPost(base+"/restart", req)
	}
	return usageErr(workUsage)
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

func workPost(path string, body any) error {
	var d daemon.WorkDetail
	if err := client.Do(http.MethodPost, path, body, &d); err != nil {
		return err
	}
	printWork(d)
	return nil
}

func printWork(d daemon.WorkDetail) {
	w := d.Work
	state := w.Phase
	if w.Paused {
		state += " (paused)"
	}
	if w.Closed {
		state += " (closed)"
	}
	fmt.Printf("%s  %s\n  id %s  phase %s  autonomy %d %s  shape %s\n", w.Title, w.Repo, w.ID, state, w.Autonomy, policyName(d.Policy), orDash(w.Shape))
	fmt.Printf("  dials: %s\n", dialSummary(d.Policy.Dials))
	if d.Policy.Experiment != "" {
		fmt.Printf("  dial experiment arm: %s\n", d.Policy.Experiment)
	}
	cost := d.Cost.Cost
	if d.Cost.LowerBound {
		cost += "+"
	}
	if d.Cost.Cap != "" {
		cost += fmt.Sprintf(" of %s cap (%d%%)", d.Cost.Cap, d.Cost.Percent)
	}
	fmt.Printf("  plan: version %d, approved %d  cost %s\n", w.PlanVersion, w.ApprovedVersion, cost)
	if w.ReviewRounds > 0 || w.ConsultLimit > 0 {
		fmt.Printf("  stronger builder after: %s send-backs, %s consults (- is the setting)\n", orDash(positive(w.ReviewRounds)), orDash(positive(w.ConsultLimit)))
	}
	h := d.Health
	last := "never"
	if h.LastReconcileAt != nil {
		last = h.LastReconcileAt.Local().Format("15:04:05")
	}
	fmt.Printf("  health: %d round(s) without progress, %d restart(s), %d failed send(s), %d panic(s), last reconcile %s\n", h.Rounds, h.Restarts, h.SendFailures, h.Panics, last)
	if len(d.OpenItems) == 0 {
		fmt.Println("  nothing needs you")
	}
	for _, it := range d.OpenItems {
		fmt.Printf("  needs you: #%d %s: %s\n", it.ID, it.Kind, it.Title)
	}
	for _, s := range d.Sessions {
		line := fmt.Sprintf("  session %s  %s  %s", s.ID, orDash(s.Role), s.Status)
		if s.ID == w.WorkerSession {
			line += "  branch " + orDash(s.Branch)
		}
		fmt.Println(line)
	}
	if w.WorkerSession != "" {
		fmt.Printf("  worker: %s, %d consult(s) waiting for the manager\n", workerState(d), len(d.OpenConsults))
	}
	for _, c := range d.OpenConsults {
		kind, _ := c.Data["kind"].(string)
		fmt.Printf("  consult #%d (%s): %s\n", c.ID, orDash(kind), c.Title)
	}
}

// workerState says in a word what the worker session is doing.
func workerState(d daemon.WorkDetail) string {
	for _, s := range d.Sessions {
		if s.ID == d.Work.WorkerSession {
			if s.Closed {
				return "closed"
			}
			return s.Status
		}
	}
	return "not started"
}

// positive is n as text, or "" when it is 0 or less.
func positive(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

var workAutonomyUsage = "work autonomy WORK [1-9] [--dial NAME=1-5]... (dials: " + strings.Join(work.TunableDialIDs(), ", ") + ")"

// errQualityBarFixed refuses a --dial for code review or testing.
var errQualityBarFixed = errors.New("code review and testing are always at the strictest and can't be changed")

// dialArg reads one --dial NAME=N into dials, creating them on first use. An unknown name, code
// review or test level, or a value outside 1 to 5 is an error.
func dialArg(v string, dials **work.Dials) error {
	name, val, ok := strings.Cut(v, "=")
	n, err := strconv.Atoi(strings.TrimSpace(val))
	if !ok || err != nil {
		return fmt.Errorf("--dial takes NAME=N, for example discovery=4 (the dials are %s)", strings.Join(work.TunableDialIDs(), ", "))
	}
	name = strings.TrimSpace(name)
	if work.IsQualityDial(name) {
		return errQualityBarFixed
	}
	if *dials == nil {
		*dials = &work.Dials{}
	}
	return (*dials).Set(name, n)
}

// parseWorkAutonomy reads `work autonomy WORK [1-9] [--dial NAME=N]...` (after WORK). A level alone
// resets to that preset; dials alone fine-tune the current level.
func parseWorkAutonomy(args []string) (daemon.WorkAutonomyRequest, error) {
	var req daemon.WorkAutonomyRequest
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--dial":
			if i+1 >= len(args) {
				return req, usageErr(workAutonomyUsage)
			}
			i++
			if err := dialArg(args[i], &req.Dials); err != nil {
				return req, err
			}
		default:
			n, err := strconv.Atoi(a)
			if err != nil || req.Level != 0 {
				return req, usageErr(workAutonomyUsage)
			}
			req.Level = n
		}
	}
	if req.Level == 0 && req.Dials == nil {
		return req, usageErr(workAutonomyUsage)
	}
	return req, nil
}

// policyName is the preset's name, marked when the dials were fine-tuned.
func policyName(p work.Policy) string {
	if p.Custom {
		return p.Name + " (fine-tuned)"
	}
	return p.Name
}

// dialSummary lists the dials as NAME=N.
func dialSummary(d work.Dials) string {
	parts := make([]string, 0, len(work.DialIDs))
	for _, id := range work.DialIDs {
		parts = append(parts, fmt.Sprintf("%s=%d", id, d.Get(id)))
	}
	return strings.Join(parts, " ")
}
