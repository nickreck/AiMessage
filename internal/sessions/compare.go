package sessions

import "github.com/nickreck/guild/internal/agents"

// CompareRequests is req once for each tool a Compare runs, Claude then Grok, as `guild new
// --compare`, the Mac's Compare and a work.compare from the cloud start them. A model that belongs
// to the other tool is dropped for that side, so it takes its tool's default, and a name gets the
// tool after it ("fix bug (claude)"); an empty name stays empty, so the daemon names it. owner
// tells which tool a model belongs to, or "" when it cannot tell (agents.OwnerOf).
func CompareRequests(req CreateRequest, owner func(model string) string) []CreateRequest {
	var out []CreateRequest
	for _, tool := range []string{agents.Claude, agents.Grok} {
		r := req
		r.Tool = tool
		if mt := owner(r.Model); mt != "" && mt != tool {
			r.Model = ""
		}
		if r.Name != "" {
			r.Name += " (" + tool + ")"
		}
		out = append(out, r)
	}
	return out
}
