package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/nickreck/guild/internal/client"
	"github.com/nickreck/guild/internal/daemon"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

const routeUsage = "work route simulate [--kind K] (--grade 1-5 | --facts FACT,FACT,...) [--scope PATH,PATH,...] [--risk low|medium|high] [--context small|medium|large] [--budget USD] [--json]|work route show [--json]|work route WORK PIECE MODEL [EFFORT]"

// workRouteCmd is `work route ...`: the routing settings, the simulator and the per-piece override.
func workRouteCmd(args []string) error {
	if len(args) == 0 {
		return usageErr(routeUsage)
	}
	switch args[0] {
	case "simulate":
		return withDaemonErr(func() error { return routeSimulate(args[1:]) })
	case "show":
		return withDaemonErr(func() error { return routeShow(args[1:]) })
	}
	if len(args) < 3 || len(args) > 4 {
		return usageErr(routeUsage)
	}
	return withDaemonErr(func() error {
		w, err := workRef(args[0])
		if err != nil {
			return err
		}
		req := daemon.WorkPieceRouteRequest{Model: args[2]}
		if len(args) == 4 {
			req.Effort = args[3]
		}
		var d daemon.WorkDetail
		if err := client.Do(http.MethodPost, "/v1/work/"+w.ID+"/pieces/"+args[1]+"/route", req, &d); err != nil {
			return err
		}
		fmt.Printf("Piece %s will be built by %s%s (your choice).\n", args[1], req.Model, effortSuffix(req.Effort))
		printGraph(d.Graph)
		return nil
	})
}

func effortSuffix(effort string) string {
	if effort == "" {
		return ""
	}
	return "/" + effort
}

func routeSimulate(args []string) error {
	req := daemon.RoutingSimulateRequest{}
	asJSON := false
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			i++
			if i >= len(args) {
				return "", usageErr(routeUsage)
			}
			return args[i], nil
		}
		var v string
		var err error
		switch args[i] {
		case "--kind":
			req.Kind, err = next()
		case "--risk":
			req.Risk, err = next()
		case "--context":
			req.Context, err = next()
		case "--grade":
			if v, err = next(); err == nil {
				req.Grade, err = strconv.Atoi(v)
			}
		case "--budget":
			if v, err = next(); err == nil {
				req.BudgetUSD, err = strconv.ParseFloat(strings.TrimPrefix(v, "$"), 64)
			}
		case "--facts":
			if v, err = next(); err == nil {
				req.Facts = map[string]bool{}
				for _, id := range strings.Split(v, ",") {
					if id = strings.TrimSpace(id); id != "" {
						req.Facts[id] = true
					}
				}
			}
		case "--scope":
			if v, err = next(); err == nil {
				for _, p := range strings.Split(v, ",") {
					if p = strings.TrimSpace(p); p != "" {
						req.Scope = append(req.Scope, p)
					}
				}
			}
		case "--json":
			asJSON = true
		default:
			return usageErr(routeUsage)
		}
		if err != nil {
			return usageErr(routeUsage)
		}
	}
	var out daemon.RoutingSimulateReply
	if err := client.Do(http.MethodPost, "/v1/work/routing/simulate", req, &out); err != nil {
		return err
	}
	if asJSON {
		return dumpJSON(out)
	}
	fmt.Printf("%s piece, grade %d, %s risk, %s context\n", out.Request.Kind, out.Request.Grade, out.Request.Risk, out.Request.Context)
	if out.Grade != nil {
		var cats []string
		for _, c := range out.Grade.Categories {
			cats = append(cats, fmt.Sprintf("%s %d", c.ID, c.Score))
		}
		fmt.Printf("  grade: mean %.2f rounds to %d, floor %d, final %d (%s)\n", out.Grade.Mean, out.Grade.Computed, out.Grade.Floor, out.Grade.Final, strings.Join(cats, ", "))
	}
	fmt.Printf("  tier %d (%s)\n", out.Tier, strings.Join(out.TierSteps, ", "))
	for _, c := range out.Candidates {
		mark := "  "
		if c.Chosen {
			mark = "->"
		}
		note := fmt.Sprintf("$%.2f to $%.2f", float64(c.EstLowMicros)/1e6, float64(c.EstHighMicros)/1e6)
		if c.Rejected != "" {
			note = "rejected: " + c.Rejected
		}
		fmt.Printf("  %s %s/%s  %s\n", mark, c.Model, orDash(c.Effort), note)
	}
	fmt.Printf("  %d routing script(s) ran\n", out.ScriptsRan)
	for _, p := range out.ScriptProblems {
		fmt.Printf("  script %s was left out: %s\n", p.Script, p.Reason)
	}
	fmt.Printf("  reviewer %s%s (%s)\n", out.Reviewer.Model, effortSuffix(out.Reviewer.Effort), out.Reviewer.Reason)
	if out.Status == factory.StatusBlocked {
		fmt.Printf("  blocked: %s\n", out.Reason)
		return nil
	}
	fmt.Printf("  %s%s via %s, estimated $%.2f to $%.2f\n", out.Model, effortSuffix(out.Effort), out.Tool, out.EstLowUSD, out.EstHighUSD)
	return nil
}

func routeShow(args []string) error {
	var r daemon.RoutingReply
	if err := client.Do(http.MethodGet, "/v1/work/routing", nil, &r); err != nil {
		return err
	}
	if hasFlag(args, "--json") {
		return dumpJSON(r)
	}
	fmt.Println("builders and reviewers are chosen by the routing rubrics (Settings, Rubrics)")
	custom := "defaults"
	if r.Customized.Weights || r.Customized.SensitivePaths {
		custom = "customized (guild config get work_routing_weights | work_sensitive_paths)"
	}
	var wts []string
	for _, c := range r.GradingRubric.Categories {
		wts = append(wts, fmt.Sprintf("%s %.2f", c.ID, c.Weight))
	}
	fmt.Printf("weights %s; %s\n", strings.Join(wts, " "), custom)
	if r.Customized.GradingRubric || r.Customized.ReviewRubric || r.Customized.QuestionRubric {
		fmt.Println("rubrics customized (guild work rubric show)")
	}
	var globs []string
	for g := range r.SensitivePaths {
		globs = append(globs, g)
	}
	sort.Strings(globs)
	for _, g := range globs {
		fmt.Printf("sensitive %-28s -> %s\n", g, r.SensitivePaths[g])
	}
	fmt.Printf("rubric version %d: %d categories (use --json for the facts)\n", r.RubricVersion, len(r.Rubric))
	fmt.Printf("planner %s\n", orDash(r.Planner.Model+effortSuffix(r.Planner.Effort)))
	return nil
}

const rubricUsage = "work rubric show [grading|review|question]|work rubric set FILE|work rubric reset [grading|review|question|all]"

// rubricParts maps the part names of `work rubric` to the keys of the routing API.
var rubricParts = map[string]string{"grading": "grading_rubric", "review": "review_rubric", "question": "question_rubric"}

// workRubricCmd is `work rubric ...`: the grading, review and question rubrics that new requests
// are created with.
func workRubricCmd(args []string) error {
	if len(args) == 0 {
		return usageErr(rubricUsage)
	}
	switch args[0] {
	case "show":
		if len(args) > 2 {
			return usageErr(rubricUsage)
		}
		part := ""
		if len(args) == 2 {
			if part = rubricParts[args[1]]; part == "" {
				return usageErr(rubricUsage)
			}
		}
		return withDaemonErr(func() error { return rubricShow(part) })
	case "set":
		if len(args) != 2 {
			return usageErr(rubricUsage)
		}
		return withDaemonErr(func() error { return rubricSet(args[1]) })
	case "reset":
		if len(args) > 2 {
			return usageErr(rubricUsage)
		}
		parts := []string{"grading_rubric", "review_rubric", "question_rubric"}
		if len(args) == 2 && args[1] != "all" {
			if p := rubricParts[args[1]]; p != "" {
				parts = []string{p}
			} else {
				return usageErr(rubricUsage)
			}
		}
		return withDaemonErr(func() error {
			var r daemon.RoutingReply
			if err := client.Do(http.MethodPost, "/v1/work/routing", daemon.RoutingSaveRequest{Reset: parts}, &r); err != nil {
				return err
			}
			fmt.Printf("Reset %s to the shipped rubric. Requests that already exist keep theirs.\n", strings.Join(parts, ", "))
			return nil
		})
	}
	return usageErr(rubricUsage)
}

// rubricFile is what `work rubric set FILE` reads: any of the three rubrics.
type rubricFile struct {
	GradingRubric  *factory.GradingRubric  `json:"grading_rubric"`
	ReviewRubric   *[]factory.ReviewItem   `json:"review_rubric"`
	QuestionRubric *factory.QuestionRubric `json:"question_rubric"`
}

func rubricShow(part string) error {
	var r daemon.RoutingReply
	if err := client.Do(http.MethodGet, "/v1/work/routing", nil, &r); err != nil {
		return err
	}
	switch part {
	case "grading_rubric":
		return dumpJSON(r.GradingRubric)
	case "review_rubric":
		return dumpJSON(r.ReviewRubric)
	case "question_rubric":
		return dumpJSON(r.QuestionRubric)
	}
	return dumpJSON(rubricFile{GradingRubric: &r.GradingRubric, ReviewRubric: &r.ReviewRubric, QuestionRubric: &r.QuestionRubric})
}

func rubricSet(path string) error {
	var raw []byte
	var err error
	if path == "-" {
		raw, err = io.ReadAll(os.Stdin)
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	var f rubricFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return fmt.Errorf("%s: %w (expected an object with grading_rubric, review_rubric and/or question_rubric)", path, err)
	}
	if f.GradingRubric == nil && f.ReviewRubric == nil && f.QuestionRubric == nil {
		return fmt.Errorf("%s has none of grading_rubric, review_rubric, question_rubric", path)
	}
	var r daemon.RoutingReply
	if err := client.Do(http.MethodPost, "/v1/work/routing", daemon.RoutingSaveRequest{GradingRubric: f.GradingRubric, ReviewRubric: f.ReviewRubric, QuestionRubric: f.QuestionRubric}, &r); err != nil {
		return err
	}
	fmt.Println("Saved. New requests are created with these rubrics; requests that already exist keep theirs.")
	return nil
}

// workGraphCmd is `work graph WORK`.
func workGraphCmd(w store.Work, args []string) error {
	var reply daemon.WorkGraphReply
	if err := client.Do(http.MethodGet, "/v1/work/"+w.ID+"/graph", nil, &reply); err != nil {
		return err
	}
	if hasFlag(args, "--json") {
		return dumpJSON(reply)
	}
	if reply.Graph == nil {
		fmt.Println("No plan graph yet: the planner submits one when the plan is stable.")
		return nil
	}
	printGraph(reply.Graph)
	return nil
}

func printGraph(g *work.GraphView) {
	if g == nil {
		return
	}
	stale := ""
	if g.Stale {
		stale = " (the plan was revised since)"
	}
	fmt.Printf("Plan graph for plan version %d%s: grade %d, estimated $%.2f to $%.2f, %d piece(s)", g.Version, stale, g.PlanGrade, g.EstLowUSD, g.EstHighUSD, len(g.Pieces))
	if g.Blocked > 0 {
		fmt.Printf(", %d blocked", g.Blocked)
	}
	fmt.Println()
	for _, p := range g.Pieces {
		who := p.Model + effortSuffix(p.Effort)
		if p.Overridden {
			who += " (your choice)"
		}
		if p.Status == store.PieceStatusBlocked {
			who = "BLOCKED: " + p.BlockedReason
		}
		deps := ""
		if len(p.DependsOn) > 0 {
			deps = "  after " + strings.Join(p.DependsOn, ",")
		}
		fmt.Printf("  %-14s %-13s grade %d tier %d  $%.2f-$%.2f  %s%s\n", p.ID, p.Kind, p.Grade, p.Tier, p.EstLowUSD, p.EstHighUSD, who, deps)
	}
}
