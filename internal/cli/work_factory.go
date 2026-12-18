package cli

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/daemon"
	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/work"
)

const routeUsage = "work route simulate [--kind K] (--grade 1-5 | --facts FACT,FACT,...) [--risk low|medium|high] [--context small|medium|large] [--budget USD] [--json]|work route show [--json]|work route WORK PIECE MODEL [EFFORT]"

// workRouteCmd is `work route ...`: the routing table, the simulator and the per-piece override.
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
	for tier := 1; tier <= 5; tier++ {
		var parts []string
		for _, c := range r.Table[tier] {
			p := c.Model + effortSuffix(c.Effort)
			if len(c.Kinds) > 0 {
				ks := make([]string, len(c.Kinds))
				for i, k := range c.Kinds {
					ks[i] = string(k)
				}
				p += " [" + strings.Join(ks, ",") + "]"
			}
			parts = append(parts, p)
		}
		fmt.Printf("tier %d  %s\n", tier, strings.Join(parts, ", "))
	}
	custom := "defaults"
	if r.Customized.Table || r.Customized.Weights || r.Customized.Estimates || r.Customized.SensitivePaths {
		custom = "customized (aimessage config get work_routing | work_routing_weights | work_token_estimates | work_sensitive_paths)"
	}
	wt := r.Weights
	fmt.Printf("weights ambiguity %.2f blast_radius %.2f security %.2f external_impact %.2f cost %.2f latency %.2f novelty %.2f verifiability %.2f; %s\n",
		wt.Ambiguity, wt.BlastRadius, wt.Security, wt.ExternalImpact, wt.Cost, wt.Latency, wt.Novelty, wt.Verifiability, custom)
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
