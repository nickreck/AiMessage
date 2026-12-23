package wire

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Record kinds. A record of an owned kind is changed only by the machine that first wrote it;
// a record of a shared kind by any machine with push access, the highest version winning.
const (
	KindWork         = "work"
	KindSession      = "session"
	KindChat         = "chat"
	KindTodo         = "todo"
	KindMemory       = "memory"
	KindRepoSettings = "repo_settings"
)

// KindMachine is the command kind whose target is a machine rather than a record.
const KindMachine = "machine"

// recordKinds maps each record kind to whether it is owned.
var recordKinds = map[string]bool{
	KindWork: true, KindSession: true, KindChat: true, KindTodo: true,
	KindMemory: false, KindRepoSettings: false,
}

// IsRecordKind reports whether kind is a record kind.
func IsRecordKind(kind string) bool {
	_, ok := recordKinds[kind]
	return ok
}

// IsOwnedKind reports whether records of kind belong to the machine that first wrote them.
func IsOwnedKind(kind string) bool { return recordKinds[kind] }

// Command actions.
const (
	ActionWorkAnswer     = "work.answer"
	ActionWorkApprove    = "work.approve"
	ActionWorkReject     = "work.reject"
	ActionWorkMessage    = "work.message"
	ActionChatSend       = "chat.send"
	ActionChatPermission = "chat.permission"
	ActionTodoUpdate     = "todo.update"
	ActionWorkCreate     = "work.create"
	ActionWorkPause      = "work.pause"
	ActionWorkResume     = "work.resume"
	ActionWorkCancel     = "work.cancel"
	ActionWorkClose      = "work.close"
	ActionWorkCap        = "work.cap"
	ActionWorkAutonomy   = "work.autonomy"
	ActionChatInterrupt  = "chat.interrupt"
	ActionSessionClose   = "session.close"
	ActionTodoCreate     = "todo.create"
	ActionTodoRun        = "todo.run"

	ActionAnalyticsReport   = "analytics.report"
	ActionSessionShip       = "session.ship"
	ActionSessionShipText   = "session.ship_text"
	ActionSessionMerge      = "session.merge"
	ActionSessionReopen     = "session.reopen"
	ActionWorkPRReady       = "work.pr.ready"
	ActionWorkPRMerge       = "work.pr.merge"
	ActionWorkPRMergeCancel = "work.pr.merge_cancel"
	ActionWorkPRRetry       = "work.pr.retry"
	ActionWorkMend          = "work.mend"
	ActionMendStart         = "mend.start"
	ActionBugFile           = "bug.file"
	ActionBugStart          = "bug.start"
	ActionBugReopen         = "bug.reopen"
	ActionBugDeployed       = "bug.deployed"

	ActionWorkCompare    = "work.compare"
	ActionWorkPieceRoute = "work.piece.route"
	ActionWorkPieceRetry = "work.piece.retry"
	ActionWorkPieceSkip  = "work.piece.skip"
	ActionWorkRestart    = "work.restart"
	ActionSessionForget  = "session.forget"
	ActionMachineOptions = "machine.options"
)

// Autonomy levels a work.autonomy may set, the range of the Mac's involvement slider.
const (
	MinAutonomyLevel = 1
	MaxAutonomyLevel = 9
)

// WorkAnswerArgs answers an open question of a work item: answers keyed by question, free
// text, or you_decide to hand the decision to the manager.
type WorkAnswerArgs struct {
	Entry     int64             `json:"entry"`
	Answers   map[string]string `json:"answers,omitempty"`
	Text      string            `json:"text,omitempty"`
	YouDecide bool              `json:"you_decide,omitempty"`
}

// PlanDecisionArgs approves or rejects a plan version; a rejection needs a reason.
type PlanDecisionArgs struct {
	Version int    `json:"version"`
	Reason  string `json:"reason,omitempty"`
}

// TextArgs is a message to a work item's manager (work.message) or to a session (chat.send).
type TextArgs struct {
	Text string `json:"text"`
}

// ChatPermissionArgs answers a session's permission request.
type ChatPermissionArgs struct {
	ID    string `json:"id"`
	Allow bool   `json:"allow"`
}

// TodoUpdateArgs changes the fields it sets on a todo.
type TodoUpdateArgs struct {
	Title *string `json:"title,omitempty"`
	Done  *bool   `json:"done,omitempty"`
	Notes *string `json:"notes,omitempty"`
}

// Work kinds a work.create starts.
const (
	WorkKindCommission = "commission"
	WorkKindErrand     = "errand"
)

// Tools an errand may run, auto letting the Mac choose.
const (
	ToolClaude = "claude"
	ToolGrok   = "grok"
	ToolAuto   = "auto"
)

// Ways an errand runs: a chat the phone can follow, or the agent's own terminal on the Mac.
const (
	ModeChat     = "chat"
	ModeTerminal = "terminal"
)

// MaxOptionLen is the longest model, effort or branch name a command may carry, in bytes.
const MaxOptionLen = 256

// WorkCreateArgs starts a commission or an errand on the target machine. The errand options
// (tool, model, effort, branch, new_branch, mode) are refused on a commission; empty ones take the
// Mac's defaults. NewBranch makes Branch a new branch, so it needs one.
type WorkCreateArgs struct {
	Kind      string `json:"kind"`
	Objective string `json:"objective"`
	Title     string `json:"title,omitempty"`
	ErrandOptions
}

// ErrandOptions are the choices of the Mac's new-errand wizard.
type ErrandOptions struct {
	Tool      string `json:"tool,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Branch    string `json:"branch,omitempty"`
	NewBranch bool   `json:"new_branch,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

// WorkCompareArgs starts the same errand twice on the target machine, once with Claude and once
// with Grok, each in chat on its own branch, as the Mac's Compare does. An empty branch takes the
// Mac's default. Each tool may be given its own model and effort; an empty value takes that
// tool's default.
type WorkCompareArgs struct {
	Objective    string `json:"objective"`
	Title        string `json:"title,omitempty"`
	Branch       string `json:"branch,omitempty"`
	ClaudeModel  string `json:"claude_model,omitempty"`
	ClaudeEffort string `json:"claude_effort,omitempty"`
	GrokModel    string `json:"grok_model,omitempty"`
	GrokEffort   string `json:"grok_effort,omitempty"`
}

// PieceArgs names one piece of a commission built by pieces.
type PieceArgs struct {
	Piece string `json:"piece"`
}

// WorkPieceRouteArgs moves a piece to another model, and optionally another effort.
type WorkPieceRouteArgs struct {
	PieceArgs
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
}

// Roles a work.restart restarts.
const (
	RoleManager = "manager"
	RoleWorker  = "worker"
)

// WorkRestartArgs restarts a work item's manager, or its worker; Piece names the piece whose
// builder restarts and is allowed only with the worker.
type WorkRestartArgs struct {
	Role  string `json:"role"`
	Piece string `json:"piece,omitempty"`
}

// MachineOptionsArgs asks the target machine for the choices of its new-errand form: its tools,
// models and efforts, and the local branches of Repo ("owner/repo") when one is given.
type MachineOptionsArgs struct {
	Repo string `json:"repo,omitempty"`
}

// WorkCapArgs sets a work item's budget in US dollars.
type WorkCapArgs struct {
	USD float64 `json:"usd"`
}

// WorkAutonomyArgs resets a work item's involvement to a preset level, or with Dials fine-tunes
// it. With dials, level 0 keeps the work item's level.
type WorkAutonomyArgs struct {
	Level int    `json:"level"`
	Dials *Dials `json:"dials,omitempty"`
}

// Range of one involvement dial; 0 takes the preset's value.
const (
	MinDial = 1
	MaxDial = 5
)

// Dials are the involvement dials of the Mac's fine-tune editor, each MinDial to MaxDial, or 0 for
// the preset's value. The Mac keeps code review and test level at the strictest whatever is sent.
type Dials struct {
	Discovery      int `json:"discovery,omitempty"`
	Requirements   int `json:"requirements,omitempty"`
	PlannerFreedom int `json:"planner_freedom,omitempty"`
	PlanDetail     int `json:"plan_detail,omitempty"`
	Supervision    int `json:"supervision,omitempty"`
	ConsultRights  int `json:"consult_rights,omitempty"`
	CodeReview     int `json:"code_review,omitempty"`
	TestLevel      int `json:"test_level,omitempty"`
}

type namedDial struct {
	name  string
	value int
}

// values lists the dials by their JSON names, in the Mac's display order.
func (d Dials) values() []namedDial {
	return []namedDial{
		{"discovery", d.Discovery}, {"requirements", d.Requirements}, {"planner_freedom", d.PlannerFreedom},
		{"plan_detail", d.PlanDetail}, {"supervision", d.Supervision}, {"consult_rights", d.ConsultRights},
		{"code_review", d.CodeReview}, {"test_level", d.TestLevel},
	}
}

// TodoCreateArgs adds a todo to the target machine's list for the repo.
type TodoCreateArgs struct {
	Title string `json:"title"`
	Notes string `json:"notes,omitempty"`
}

// TodoRunArgs starts work on a todo, as an errand or as a commission.
type TodoRunArgs struct {
	As string `json:"as"`
}

// Analytics views an analytics.report may ask for, each one of the Mac's Analytics requests.
// Schema and questions ignore the period and take no page.
const (
	ViewOverview  = "overview"
	ViewDelivery  = "delivery"
	ViewQuality   = "quality"
	ViewBusiness  = "business"
	ViewExplore   = "explore"
	ViewSchema    = "schema"
	ViewQuestions = "questions"
)

// Analytics periods, the Mac's period picker.
const (
	PeriodDay     = "day"
	PeriodWeek    = "week"
	PeriodMonth   = "month"
	PeriodQuarter = "quarter"
	PeriodYear    = "year"
)

// Limits of an Explore question in an analytics.report.
const (
	MaxExploreList  = 16
	MaxExploreWord  = 100
	MaxExploreLimit = 1000
)

// AnalyticsReportArgs asks the target machine for one of its Analytics answers. Page counts back
// from the current period (0 is this one). Explore is the question of the explore view and is
// refused on any other.
type AnalyticsReportArgs struct {
	View    string       `json:"view"`
	Period  string       `json:"period,omitempty"`
	Page    int          `json:"page,omitempty"`
	Explore *ExploreArgs `json:"explore,omitempty"`
}

// ExploreArgs is a question of any dataset, as the Mac's Explore tab asks it.
type ExploreArgs struct {
	Dataset  string          `json:"dataset,omitempty"`
	By       []string        `json:"by,omitempty"`
	Measures []string        `json:"measures,omitempty"`
	Where    []ExploreClause `json:"where,omitempty"`
	Sort     string          `json:"sort,omitempty"`
	Limit    int             `json:"limit,omitempty"`
	Facets   []string        `json:"facets,omitempty"`
}

// ExploreClause keeps the rows whose dimension Dim has one of Values, or none of them when Not.
type ExploreClause struct {
	Dim    string   `json:"dim"`
	Values []string `json:"values"`
	Not    bool     `json:"not,omitempty"`
}

// SessionShipArgs commits, pushes and opens a pull request for a session's changes, as the Mac's
// Ship sheet does; the pull request's base is the Mac's default.
type SessionShipArgs struct {
	Commit  bool   `json:"commit"`
	Message string `json:"message,omitempty"`
	Push    bool   `json:"push"`
	OpenPR  bool   `json:"open_pr"`
	Title   string `json:"title,omitempty"`
	Body    string `json:"body,omitempty"`
	Draft   bool   `json:"draft,omitempty"`
}

// Mend focuses: what a Mend run fixes. Empty means MendFixBoth.
const (
	MendFixBoth     = "both"
	MendFixCI       = "ci"
	MendFixComments = "comments"
)

// WorkMendArgs starts a Mend run on a work item's pull request. An empty model takes the Mac's
// default.
type WorkMendArgs struct {
	Fix   string `json:"fix,omitempty"`
	Note  string `json:"note,omitempty"`
	Model string `json:"model,omitempty"`
}

// MendStartArgs starts a Mend run on pull request PR of the command's repo, on the target
// machine.
type MendStartArgs struct {
	PR int `json:"pr"`
	WorkMendArgs
}

// MaxBugDescription is the longest bug description, in characters, the Mac's own limit.
const MaxBugDescription = 20000

// BugFileArgs reports a bug against a work item in the owner's words; the Mac titles it.
type BugFileArgs struct {
	Description string `json:"description"`
}

// BugArgs names one of the work item's bugs.
type BugArgs struct {
	BugID string `json:"bug_id"`
}

// BugStartArgs starts the fix of one of the work item's bugs as an errand or a commission. An
// empty As takes triage's suggestion, else an errand.
type BugStartArgs struct {
	BugArgs
	As string `json:"as,omitempty"`
}

// actionSpec is the target kind of an action and the check of its arguments.
type actionSpec struct {
	kind  string
	check func(args []byte) error
}

var actions = map[string]actionSpec{
	ActionWorkAnswer: {KindWork, argsCheck(func(a WorkAnswerArgs) error {
		if a.Entry <= 0 {
			return errors.New("entry is required")
		}
		if len(a.Answers) == 0 && strings.TrimSpace(a.Text) == "" && !a.YouDecide {
			return errors.New("give answers, text or you_decide")
		}
		return nil
	})},
	ActionWorkApprove: {KindWork, argsCheck(func(a PlanDecisionArgs) error { return requireVersion(a) })},
	ActionWorkReject: {KindWork, argsCheck(func(a PlanDecisionArgs) error {
		if err := requireVersion(a); err != nil {
			return err
		}
		return requireText("reason", a.Reason)
	})},
	ActionWorkMessage: {KindWork, argsCheck(func(a TextArgs) error { return requireText("text", a.Text) })},
	ActionChatSend:    {KindSession, argsCheck(func(a TextArgs) error { return requireText("text", a.Text) })},
	ActionChatPermission: {KindSession, argsCheck(func(a ChatPermissionArgs) error {
		return requireText("id", a.ID)
	})},
	ActionTodoUpdate: {KindTodo, argsCheck(func(a TodoUpdateArgs) error {
		if a.Title == nil && a.Done == nil && a.Notes == nil {
			return errors.New("set title, done or notes")
		}
		if a.Title != nil {
			return requireText("title", *a.Title)
		}
		return nil
	})},
	ActionWorkCreate: {KindMachine, argsCheck(checkWorkCreate)},
	ActionWorkCompare: {KindMachine, argsCheck(func(a WorkCompareArgs) error {
		return errors.Join(requireText("objective", a.Objective), checkOption("branch", a.Branch),
			checkOption("claude_model", a.ClaudeModel), checkOption("claude_effort", a.ClaudeEffort),
			checkOption("grok_model", a.GrokModel), checkOption("grok_effort", a.GrokEffort))
	})},
	ActionWorkPieceRoute: {KindWork, argsCheck(func(a WorkPieceRouteArgs) error {
		return errors.Join(checkPiece(a.PieceArgs), requireText("model", a.Model), checkOption("model", a.Model),
			checkOption("effort", a.Effort))
	})},
	ActionWorkPieceRetry: {KindWork, argsCheck(checkPiece)},
	ActionWorkPieceSkip:  {KindWork, argsCheck(checkPiece)},
	ActionWorkRestart:    {KindWork, argsCheck(checkWorkRestart)},
	ActionSessionForget:  {KindSession, noArgs},
	ActionMachineOptions: {KindMachine, argsCheck(func(a MachineOptionsArgs) error {
		if a.Repo == "" {
			return nil
		}
		_, err := ParseSlug(a.Repo)
		return err
	})},
	ActionWorkPause:     {KindWork, noArgs},
	ActionWorkResume:    {KindWork, noArgs},
	ActionWorkCancel:    {KindWork, noArgs},
	ActionWorkClose:     {KindWork, noArgs},
	ActionChatInterrupt: {KindSession, noArgs},
	ActionSessionClose:  {KindSession, noArgs},
	ActionWorkCap: {KindWork, argsCheck(func(a WorkCapArgs) error {
		if a.USD <= 0 {
			return errors.New("usd must be above 0")
		}
		return nil
	})},
	ActionWorkAutonomy: {KindWork, argsCheck(checkWorkAutonomy)},
	ActionTodoCreate:   {KindMachine, argsCheck(func(a TodoCreateArgs) error { return requireText("title", a.Title) })},
	ActionTodoRun: {KindTodo, argsCheck(func(a TodoRunArgs) error {
		if a.As != "errand" && a.As != "commission" {
			return fmt.Errorf("as must be errand or commission, not %q", a.As)
		}
		return nil
	})},
	ActionAnalyticsReport: {KindMachine, argsCheck(checkAnalyticsReport)},
	ActionSessionShip: {KindSession, argsCheck(func(a SessionShipArgs) error {
		if !a.Commit && !a.Push && !a.OpenPR {
			return errors.New("set commit, push or open_pr")
		}
		return nil
	})},
	ActionSessionShipText:   {KindSession, noArgs},
	ActionSessionMerge:      {KindSession, noArgs},
	ActionSessionReopen:     {KindSession, noArgs},
	ActionWorkPRReady:       {KindWork, noArgs},
	ActionWorkPRMerge:       {KindWork, noArgs},
	ActionWorkPRMergeCancel: {KindWork, noArgs},
	ActionWorkPRRetry:       {KindWork, noArgs},
	ActionWorkMend:          {KindWork, argsCheck(checkWorkMend)},
	ActionMendStart: {KindMachine, argsCheck(func(a MendStartArgs) error {
		if a.PR <= 0 {
			return errors.New("pr must be above 0")
		}
		return checkWorkMend(a.WorkMendArgs)
	})},
	ActionBugFile: {KindWork, argsCheck(func(a BugFileArgs) error {
		if n := utf8.RuneCountInString(a.Description); n > MaxBugDescription {
			return fmt.Errorf("description is %d characters, at most %d", n, MaxBugDescription)
		}
		return requireText("description", a.Description)
	})},
	ActionBugStart: {KindWork, argsCheck(func(a BugStartArgs) error {
		if a.As != "" && a.As != "errand" && a.As != "commission" {
			return fmt.Errorf("as must be errand or commission, not %q", a.As)
		}
		return checkBug(a.BugArgs)
	})},
	ActionBugReopen:   {KindWork, argsCheck(checkBug)},
	ActionBugDeployed: {KindWork, argsCheck(checkBug)},
}

// replyKinds maps each action that asks for a reply to the kind of reply it gets.
var replyKinds = map[string]string{
	ActionAnalyticsReport: ReplyAnalytics, ActionSessionShipText: ReplyShipText, ActionMachineOptions: ReplyMachineOptions,
}

// OwnerOnly reports whether only the account of the machine that owns the target record may send
// action, as only a commission's owner may skip one of its pieces on the Mac.
func OwnerOnly(action string) bool { return ownerOnlyActions[action] }

// ownerOnlyActions are the actions only the target record's owner may send.
var ownerOnlyActions = map[string]bool{ActionWorkPieceSkip: true}

// ReplyKind returns the kind of reply the action asks for, and false when it asks for none.
func ReplyKind(action string) (string, bool) {
	kind, ok := replyKinds[action]
	return kind, ok
}

// isReplyKind reports whether some action asks for a reply of kind, a scan of the few in
// replyKinds.
func isReplyKind(kind string) bool {
	for _, k := range replyKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// CheckReply checks a reply to the command commandID: its own id, a kind some action asks for,
// and either an ok answer with a body or an error with its reason and no body.
func CheckReply(commandID string, r Reply) error {
	if r.CommandID != commandID {
		return fmt.Errorf("command_id %q is not the path's %q", r.CommandID, commandID)
	}
	if !isReplyKind(r.Kind) {
		return fmt.Errorf("unknown reply kind %q", r.Kind)
	}
	hasBody := len(r.Body) > 0 && string(bytes.TrimSpace(r.Body)) != "null"
	switch r.Status {
	case ReplyOK:
		if r.Error != "" {
			return errors.New("an ok reply has no error")
		}
		if !hasBody {
			return errors.New("an ok reply needs a body")
		}
	case ReplyError:
		if hasBody {
			return errors.New("an error reply has no body")
		}
		return requireText("error", r.Error)
	default:
		return fmt.Errorf("status must be %s or %s, not %q", ReplyOK, ReplyError, r.Status)
	}
	return nil
}

// periods and views are the values an analytics.report may name.
var (
	periods = map[string]bool{PeriodDay: true, PeriodWeek: true, PeriodMonth: true, PeriodQuarter: true, PeriodYear: true}
	views   = map[string]bool{
		ViewOverview: true, ViewDelivery: true, ViewQuality: true, ViewBusiness: true, ViewExplore: true,
		ViewSchema: true, ViewQuestions: true,
	}
)

// checkAnalyticsReport checks a view and its period: every view but schema and questions needs a
// period, those two take no page, and only explore takes a question.
func checkAnalyticsReport(a AnalyticsReportArgs) error {
	if !views[a.View] {
		return fmt.Errorf("unknown view %q", a.View)
	}
	periodless := a.View == ViewSchema || a.View == ViewQuestions
	switch {
	case a.Period != "" && !periods[a.Period]:
		return fmt.Errorf("unknown period %q", a.Period)
	case a.Period == "" && !periodless:
		return errors.New("period is required")
	case a.Page < 0:
		return errors.New("page must be 0 or more")
	case a.Page > 0 && periodless:
		return fmt.Errorf("%s takes no page", a.View)
	case a.Explore != nil && a.View != ViewExplore:
		return fmt.Errorf("%s takes no explore question", a.View)
	case a.Explore != nil:
		return checkExplore(*a.Explore)
	}
	return nil
}

// checkExplore holds an Explore question to its limits. The Mac checks the names themselves; a
// word here only has to survive the Mac's query, which splits lists at commas.
func checkExplore(q ExploreArgs) error {
	if q.Limit < 0 || q.Limit > MaxExploreLimit {
		return fmt.Errorf("limit must be 0 to %d", MaxExploreLimit)
	}
	if len(q.Where) > MaxExploreList {
		return fmt.Errorf("where has %d clauses, at most %d", len(q.Where), MaxExploreList)
	}
	errs := []error{checkWords("by", q.By), checkWords("measures", q.Measures), checkWords("facets", q.Facets)}
	if q.Dataset != "" {
		errs = append(errs, checkWord("dataset", q.Dataset))
	}
	if q.Sort != "" {
		errs = append(errs, checkWord("sort", q.Sort))
	}
	for _, c := range q.Where {
		if strings.ContainsAny(c.Dim, "=!") {
			errs = append(errs, fmt.Errorf("where dim %q holds = or !", c.Dim))
		}
		if len(c.Values) == 0 {
			errs = append(errs, fmt.Errorf("where %q has no values", c.Dim))
		}
		errs = append(errs, checkWord("where dim", c.Dim), checkWords("where values", c.Values))
	}
	return errors.Join(errs...)
}

// checkWords checks a list of at most MaxExploreList words.
func checkWords(field string, words []string) error {
	if len(words) > MaxExploreList {
		return fmt.Errorf("%s has %d items, at most %d", field, len(words), MaxExploreList)
	}
	errs := make([]error, len(words))
	for i, w := range words {
		errs[i] = checkWord(field, w)
	}
	return errors.Join(errs...)
}

// checkWord checks one word of an Explore question: 1 to MaxExploreWord bytes, with no comma and
// no control character.
func checkWord(field, w string) error {
	if w == "" || len(w) > MaxExploreWord {
		return fmt.Errorf("%s must be 1 to %d bytes", field, MaxExploreWord)
	}
	if strings.ContainsRune(w, ',') || strings.IndexFunc(w, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s %q holds a comma or a control character", field, w)
	}
	return nil
}

// checkWorkCreate checks a commission or an errand; only an errand takes the errand options.
func checkWorkCreate(a WorkCreateArgs) error {
	switch a.Kind {
	case WorkKindErrand:
		return errors.Join(requireText("objective", a.Objective), checkErrandOptions(a.ErrandOptions))
	case WorkKindCommission:
		if a.ErrandOptions != (ErrandOptions{}) {
			return errors.New("a commission takes no tool, model, effort, branch, new_branch or mode")
		}
		return requireText("objective", a.Objective)
	}
	return fmt.Errorf("kind must be %s or %s, not %q", WorkKindCommission, WorkKindErrand, a.Kind)
}

func checkErrandOptions(o ErrandOptions) error {
	errs := []error{checkOption("model", o.Model), checkOption("effort", o.Effort), checkOption("branch", o.Branch)}
	switch o.Tool {
	case "", ToolClaude, ToolGrok, ToolAuto:
	default:
		errs = append(errs, fmt.Errorf("tool must be %s, %s or %s, not %q", ToolClaude, ToolGrok, ToolAuto, o.Tool))
	}
	switch o.Mode {
	case "", ModeChat, ModeTerminal:
	default:
		errs = append(errs, fmt.Errorf("mode must be %s or %s, not %q", ModeChat, ModeTerminal, o.Mode))
	}
	if o.NewBranch && o.Branch == "" {
		errs = append(errs, errors.New("new_branch needs a branch"))
	}
	return errors.Join(errs...)
}

// checkOption checks a model, effort or branch name: empty for the Mac's default, else at most
// MaxOptionLen bytes with no surrounding spaces and no control character.
func checkOption(field, s string) error {
	if s == "" {
		return nil
	}
	if len(s) > MaxOptionLen || strings.TrimSpace(s) != s || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s must be at most %d bytes, with no surrounding spaces or control characters", field, MaxOptionLen)
	}
	return nil
}

func checkPiece(a PieceArgs) error {
	if err := requireText("piece", a.Piece); err != nil {
		return err
	}
	return CheckID(a.Piece)
}

func checkWorkRestart(a WorkRestartArgs) error {
	switch a.Role {
	case RoleManager:
		if a.Piece != "" {
			return errors.New("piece is only for the worker")
		}
		return nil
	case RoleWorker:
		if a.Piece == "" {
			return nil
		}
		return checkPiece(PieceArgs{Piece: a.Piece})
	}
	return fmt.Errorf("role must be %s or %s, not %q", RoleManager, RoleWorker, a.Role)
}

// checkWorkAutonomy checks a preset level, or with dials a level of 0 (keep the work item's) and
// every dial 0 to MaxDial.
func checkWorkAutonomy(a WorkAutonomyArgs) error {
	keepsLevel := a.Dials != nil && a.Level == 0
	if !keepsLevel && (a.Level < MinAutonomyLevel || a.Level > MaxAutonomyLevel) {
		return fmt.Errorf("level must be %d to %d", MinAutonomyLevel, MaxAutonomyLevel)
	}
	if a.Dials == nil {
		return nil
	}
	var errs []error
	for _, dial := range a.Dials.values() {
		if dial.value < 0 || dial.value > MaxDial {
			errs = append(errs, fmt.Errorf("dial %s must be %d to %d, or 0 for the preset's", dial.name, MinDial, MaxDial))
		}
	}
	return errors.Join(errs...)
}

func checkWorkMend(a WorkMendArgs) error {
	return errors.Join(checkMendFix(a.Fix), checkOption("model", a.Model))
}

// checkMendFix checks what a Mend run fixes; empty means both.
func checkMendFix(fix string) error {
	switch fix {
	case "", MendFixBoth, MendFixCI, MendFixComments:
		return nil
	}
	return fmt.Errorf("fix must be %s, %s or %s, not %q", MendFixBoth, MendFixCI, MendFixComments, fix)
}

func checkBug(a BugArgs) error {
	if err := requireText("bug_id", a.BugID); err != nil {
		return err
	}
	return CheckID(a.BugID)
}

// noArgs checks the arguments of an action that takes none: only an empty object passes.
var noArgs = argsCheck(func(struct{}) error { return nil })

// CheckCommand checks that action is a known action on kind and that args fit it. Absent args
// count as an empty object.
func CheckCommand(kind, action string, args json.RawMessage) error {
	spec, ok := actions[action]
	if !ok {
		return fmt.Errorf("unknown action %q", action)
	}
	if spec.kind != kind {
		return fmt.Errorf("%s acts on kind %s, not %q", action, spec.kind, kind)
	}
	if len(bytes.TrimSpace(args)) == 0 {
		args = []byte("{}")
	}
	if err := spec.check(args); err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	return nil
}

// argsCheck decodes args strictly into T and runs check on the result.
func argsCheck[T any](check func(T) error) func([]byte) error {
	return func(args []byte) error {
		var a T
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&a); err != nil {
			return fmt.Errorf("bad args: %w", err)
		}
		if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
			return errors.New("bad args: more than one JSON value")
		}
		return check(a)
	}
}

func requireVersion(a PlanDecisionArgs) error {
	if a.Version <= 0 {
		return errors.New("version is required")
	}
	return nil
}

func requireText(field, s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("%s is required", field)
	}
	return nil
}

// Slug returns the sync key of a GitHub repo, "owner/repo" lowercased, or an error when owner
// or repo is not a GitHub name.
func Slug(owner, repo string) (string, error) {
	owner, repo = strings.ToLower(owner), strings.ToLower(repo)
	if !validName(owner, 39) || strings.HasPrefix(owner, ".") {
		return "", fmt.Errorf("%q is not a GitHub owner", owner)
	}
	if !validName(repo, 100) || repo == "." || repo == ".." {
		return "", fmt.Errorf("%q is not a GitHub repo name", repo)
	}
	return owner + "/" + repo, nil
}

// ParseSlug checks an "owner/repo" string and returns it lowercased.
func ParseSlug(s string) (string, error) {
	owner, repo, ok := strings.Cut(s, "/")
	if !ok {
		return "", fmt.Errorf("%q is not owner/repo", s)
	}
	return Slug(owner, repo)
}

// validName reports whether s is 1..max of the characters GitHub allows in names.
func validName(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// MaxIDLen is the longest record or machine id.
const MaxIDLen = 256

// CheckID checks a record id: 1..MaxIDLen bytes of UTF-8 without control characters or
// surrounding spaces. A chat id holds a slash ("<session>/<index>").
func CheckID(id string) error {
	if id == "" || len(id) > MaxIDLen || !utf8.ValidString(id) || strings.TrimSpace(id) != id {
		return fmt.Errorf("bad id %q", id)
	}
	for _, r := range id {
		if unicode.IsControl(r) {
			return fmt.Errorf("bad id %q", id)
		}
	}
	return nil
}

// CheckMachineID checks a machine id: 1..MaxIDLen letters, digits, '-', '_' or '.'.
func CheckMachineID(id string) error {
	if !validName(strings.ToLower(id), MaxIDLen) {
		return fmt.Errorf("bad machine id %q", id)
	}
	return nil
}

// CheckPresence checks a presence PUT: a machine id, no device or a known one, at most
// MaxPresenceItems items, each a work item or session with a good id, and no item twice.
func CheckPresence(p PresencePut) error {
	if err := CheckMachineID(p.MachineID); err != nil {
		return err
	}
	if p.Device != "" && p.Device != DeviceMac && p.Device != DevicePhone {
		return fmt.Errorf("device must be %s or %s, not %q", DeviceMac, DevicePhone, p.Device)
	}
	if len(p.Items) > MaxPresenceItems {
		return fmt.Errorf("%d items, at most %d", len(p.Items), MaxPresenceItems)
	}
	seen := make(map[PresenceItem]bool, len(p.Items))
	for _, it := range p.Items {
		if it.Kind != KindWork && it.Kind != KindSession {
			return fmt.Errorf("presence kind must be %s or %s, not %q", KindWork, KindSession, it.Kind)
		}
		if err := CheckID(it.ID); err != nil {
			return err
		}
		key := PresenceItem{Kind: it.Kind, ID: it.ID}
		if seen[key] {
			return fmt.Errorf("%s %q is listed twice", it.Kind, it.ID)
		}
		seen[key] = true
	}
	return nil
}

// Push token lengths, in hex characters.
const (
	minPushToken = 64
	maxPushToken = 200
)

// CheckPushDevice checks a push registration: a device id like a machine id, an APNs token of
// 64 to 200 hex characters (whole bytes) and a known environment.
func CheckPushDevice(d PushDevice) error {
	if err := CheckMachineID(d.DeviceID); err != nil {
		return fmt.Errorf("bad device id: %w", err)
	}
	if _, err := hex.DecodeString(d.Token); err != nil || len(d.Token) < minPushToken || len(d.Token) > maxPushToken {
		return fmt.Errorf("token must be %d to %d hex characters", minPushToken, maxPushToken)
	}
	if d.Environment != PushSandbox && d.Environment != PushProduction {
		return fmt.Errorf("environment must be %s or %s, not %q", PushSandbox, PushProduction, d.Environment)
	}
	return nil
}
