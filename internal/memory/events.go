package memory

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Event is one time memory was consulted. The daemon stores them so the app
// can show whether agents check memory before they work.
type Event struct {
	Kind      string // recall, search, context, explore or record
	Source    string // hook or mcp
	Name      string // hook event or tool name
	SessionID string
	Repo      string
	Query     string
	Hits      int
	IDs       []int64
	Chars     int
}

// OnEvent sets where this service reports memory events; nil stops reporting.
func (s *Service) OnEvent(fn func(Event)) {
	s.evMu.Lock()
	s.evSink = fn
	s.evMu.Unlock()
}

func (s *Service) emit(e Event) {
	s.evMu.RLock()
	fn := s.evSink
	s.evMu.RUnlock()
	if fn == nil {
		return
	}
	if len(e.IDs) > 40 {
		e.IDs = e.IDs[:40]
	}
	e.Query = oneLine(e.Query, 200)
	fn(e)
}

var recalledID = regexp.MustCompile(`\[[A-Za-z]+ #(\d+)\]`)

func recalledIDs(text string) []int64 {
	var ids []int64
	for _, m := range recalledID.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			ids = append(ids, n)
		}
	}
	return ids
}

// noteRecall reports the block a hook handed the agent.
func (s *Service) noteRecall(event, session, cwd, task, text string) {
	ids := recalledIDs(text)
	s.emit(Event{Kind: "recall", Source: "hook", Name: strings.TrimPrefix(event, "memory-"), SessionID: session,
		Repo: s.repoName(cwd), Query: task, Hits: len(ids), IDs: ids, Chars: len(text)})
}

// noteCall reports a memory tool call an agent made.
func (s *Service) noteCall(name string, args map[string]any, out any) {
	e := Event{Source: "mcp", Name: name, SessionID: first(args, "session"), Repo: s.repoName(projectArg(args))}
	switch name {
	case "memory_search":
		e.Kind, e.Query = "search", first(args, "query")
		if m, ok := out.(map[string]any); ok {
			if hits, ok := m["hits"].([]hit); ok {
				for _, h := range hits {
					e.IDs = append(e.IDs, h.ID)
				}
				e.Hits = len(hits)
			}
		}
	case "memory_context":
		e.Kind, e.Query = "context", first(args, "task", "description")
		if m, ok := out.(map[string]any); ok {
			text, _ := m["context"].(string)
			e.Chars = len(text)
			e.IDs = recalledIDs(text)
			e.Hits = len(e.IDs)
		}
	case "memory_explore":
		e.Kind, e.Query = "explore", first(args, "entity", "name")
	default:
		if !writeTools[name] {
			return
		}
		e.Kind = "record"
	}
	s.emit(e)
}

func (s *Service) repoName(cwd string) string {
	if cwd == "" {
		return ""
	}
	return s.project(cwd).Name
}

// Summary is the one line shown to the user when memory is recalled for them,
// for example "memory: 6 items recalled (#140 #183 #27 +3)".
func Summary(text string) string {
	ids := recalledIDs(text)
	if len(ids) == 0 {
		return "memory: checked, nothing relevant recalled"
	}
	shown := ids
	if len(shown) > 5 {
		shown = shown[:5]
	}
	parts := make([]string, len(shown))
	for i, id := range shown {
		parts[i] = "#" + strconv.FormatInt(id, 10)
	}
	more := ""
	if len(ids) > len(shown) {
		more = fmt.Sprintf(" +%d", len(ids)-len(shown))
	}
	noun := "items"
	if len(ids) == 1 {
		noun = "item"
	}
	return fmt.Sprintf("memory: %d %s recalled (%s%s)", len(ids), noun, strings.Join(parts, " "), more)
}
