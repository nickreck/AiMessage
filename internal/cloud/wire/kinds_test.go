package wire

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSlug(t *testing.T) {
	for _, tc := range []struct{ owner, repo, want string }{
		{"Acme", "App", "acme/app"},
		{"a-b", "x.y_z", "a-b/x.y_z"},
		{"acme", ".github", "acme/.github"},
	} {
		if got, err := Slug(tc.owner, tc.repo); err != nil || got != tc.want {
			t.Errorf("Slug(%q, %q) = %q, %v", tc.owner, tc.repo, got, err)
		}
	}
	for _, tc := range []struct{ owner, repo string }{
		{"", "app"}, {"acme", ""}, {".acme", "app"}, {"acme", "."}, {"acme", ".."},
		{"ac me", "app"}, {"acme", "a/b"}, {"acme", "a$b"}, {strings.Repeat("a", 40), "app"},
		{"acme", strings.Repeat("a", 101)}, {"acmé", "app"},
	} {
		if got, err := Slug(tc.owner, tc.repo); err == nil {
			t.Errorf("Slug(%q, %q) = %q, want an error", tc.owner, tc.repo, got)
		}
	}
}

func TestParseSlug(t *testing.T) {
	if got, err := ParseSlug("Acme/App"); err != nil || got != "acme/app" {
		t.Fatalf("ParseSlug: %q, %v", got, err)
	}
	for _, s := range []string{"acme", "acme/app/x", "/app", "acme/"} {
		if _, err := ParseSlug(s); err == nil {
			t.Errorf("ParseSlug(%q) has no error", s)
		}
	}
}

func TestCheckID(t *testing.T) {
	for _, id := range []string{"w1", "s1/12", "a b", strings.Repeat("x", MaxIDLen), "日本"} {
		if err := CheckID(id); err != nil {
			t.Errorf("CheckID(%q): %v", id, err)
		}
	}
	for _, id := range []string{"", " w1", "w1 ", "a\nb", "a\x00b", strings.Repeat("x", MaxIDLen+1), "\xff"} {
		if err := CheckID(id); err == nil {
			t.Errorf("CheckID(%q) has no error", id)
		}
	}
}

func TestCheckMachineID(t *testing.T) {
	for _, id := range []string{"m1", "Mac-Studio.local", "a_b"} {
		if err := CheckMachineID(id); err != nil {
			t.Errorf("CheckMachineID(%q): %v", id, err)
		}
	}
	for _, id := range []string{"", "a b", "a/b", strings.Repeat("x", MaxIDLen+1)} {
		if err := CheckMachineID(id); err == nil {
			t.Errorf("CheckMachineID(%q) has no error", id)
		}
	}
}

func TestOwnedKinds(t *testing.T) {
	for kind, owned := range map[string]bool{
		KindWork: true, KindSession: true, KindChat: true, KindTodo: true, KindMemory: false, KindRepoSettings: false,
	} {
		if !IsRecordKind(kind) || IsOwnedKind(kind) != owned {
			t.Errorf("%s: record kind %t, owned %t", kind, IsRecordKind(kind), IsOwnedKind(kind))
		}
	}
	for _, kind := range []string{KindMachine, "", "bug"} {
		if IsRecordKind(kind) || IsOwnedKind(kind) {
			t.Errorf("%q counts as a record kind", kind)
		}
	}
}

func TestCheckCommand(t *testing.T) {
	ok := []struct{ kind, action, args string }{
		{KindWork, ActionWorkAnswer, `{"entry":3,"answers":{"Which?":"A"}}`},
		{KindWork, ActionWorkAnswer, `{"entry":3,"text":"yes"}`},
		{KindWork, ActionWorkAnswer, `{"entry":3,"you_decide":true}`},
		{KindWork, ActionWorkApprove, `{"version":1}`},
		{KindWork, ActionWorkApprove, `{"version":1,"reason":"fine"}`},
		{KindWork, ActionWorkReject, `{"version":1,"reason":"too big"}`},
		{KindWork, ActionWorkMessage, `{"text":"hi"}`},
		{KindSession, ActionChatSend, `{"text":"hi"}`},
		{KindSession, ActionChatPermission, `{"id":"p1","allow":false}`},
		{KindTodo, ActionTodoUpdate, `{"done":false}`},
		{KindTodo, ActionTodoUpdate, `{"notes":""}`},
		{KindTodo, ActionTodoUpdate, `{"title":"New"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"commission","objective":"ship","title":"Ship"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix"}`},
		{KindWork, ActionWorkPause, `{}`},
		{KindWork, ActionWorkPause, ``},
		{KindWork, ActionWorkResume, `{}`},
		{KindWork, ActionWorkCancel, `{}`},
		{KindWork, ActionWorkClose, ` {} `},
		{KindSession, ActionChatInterrupt, `{}`},
		{KindSession, ActionSessionClose, `{}`},
		{KindSession, ActionSessionClose, `null`},
		{KindWork, ActionWorkCap, `{"usd":5}`},
		{KindWork, ActionWorkCap, `{"usd":0.01}`},
		{KindWork, ActionWorkAutonomy, `{"level":1}`},
		{KindWork, ActionWorkAutonomy, `{"level":9}`},
		{KindMachine, ActionTodoCreate, `{"title":"Buy milk"}`},
		{KindMachine, ActionTodoCreate, `{"title":"Buy milk","notes":"two"}`},
		{KindTodo, ActionTodoRun, `{"as":"errand"}`},
		{KindTodo, ActionTodoRun, `{"as":"commission"}`},
		{KindSession, ActionSessionShip, `{"commit":true,"message":"Fix it"}`},
		{KindSession, ActionSessionShip, `{"push":true}`},
		{KindSession, ActionSessionShip, `{"open_pr":true,"title":"Fix","body":"Why","draft":true}`},
		{KindSession, ActionSessionShip, `{"commit":true,"message":"m","push":true,"open_pr":true,"title":"t","body":"b","draft":false}`},
		{KindSession, ActionSessionShipText, `{}`},
		{KindSession, ActionSessionMerge, `{}`},
		{KindSession, ActionSessionReopen, ``},
		{KindWork, ActionWorkPRReady, `{}`},
		{KindWork, ActionWorkPRMerge, `{}`},
		{KindWork, ActionWorkPRMergeCancel, `{}`},
		{KindWork, ActionWorkPRRetry, `{}`},
		{KindWork, ActionWorkMend, `{}`},
		{KindWork, ActionWorkMend, `{"fix":"both"}`},
		{KindWork, ActionWorkMend, `{"fix":"ci","note":"only the lint job"}`},
		{KindWork, ActionWorkMend, `{"fix":"comments"}`},
		{KindMachine, ActionMendStart, `{"pr":12}`},
		{KindMachine, ActionMendStart, `{"pr":1,"fix":"ci","note":"lint"}`},
		{KindWork, ActionBugFile, `{"description":"Totals are off by one"}`},
		{KindWork, ActionBugFile, `{"description":"` + strings.Repeat("é", MaxBugDescription) + `"}`},
		{KindWork, ActionBugStart, `{"bug_id":"b1"}`},
		{KindWork, ActionBugStart, `{"bug_id":"b1","as":"errand"}`},
		{KindWork, ActionBugStart, `{"bug_id":"b1","as":"commission"}`},
		{KindWork, ActionBugReopen, `{"bug_id":"b1"}`},
		{KindWork, ActionBugDeployed, `{"bug_id":"b1"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","tool":"claude","model":"opus","effort":"high",` +
			`"branch":"main","mode":"chat"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","tool":"grok","branch":"fix/login","new_branch":true,"mode":"terminal"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","tool":"auto","new_branch":false}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","model":"` + strings.Repeat("m", MaxOptionLen) + `"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"commission","objective":"ship","new_branch":false}`},
		{KindMachine, ActionWorkCompare, `{"objective":"fix the login"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"fix the login","title":"Login","branch":"main"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"fix","claude_model":"opus","claude_effort":"high","grok_model":"grok-4","grok_effort":"low"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"fix","grok_model":"` + strings.Repeat("m", MaxOptionLen) + `"}`},
		{KindWork, ActionWorkPieceRoute, `{"piece":"m3-cloud","model":"sonnet"}`},
		{KindWork, ActionWorkPieceRoute, `{"piece":"m3-cloud","model":"grok-4","effort":"high"}`},
		{KindWork, ActionWorkPieceRetry, `{"piece":"m3-cloud"}`},
		{KindWork, ActionWorkPieceSkip, `{"piece":"m3-cloud"}`},
		{KindWork, ActionWorkRestart, `{"role":"manager"}`},
		{KindWork, ActionWorkRestart, `{"role":"worker"}`},
		{KindWork, ActionWorkRestart, `{"role":"worker","piece":"m3-cloud"}`},
		{KindWork, ActionWorkAutonomy, `{"level":5,"dials":{}}`},
		{KindWork, ActionWorkAutonomy, `{"level":0,"dials":{"discovery":1}}`},
		{KindWork, ActionWorkAutonomy, `{"dials":{"discovery":5,"requirements":1,"planner_freedom":2,"plan_detail":3,` +
			`"supervision":4,"consult_rights":0,"code_review":5,"test_level":5}}`},
		{KindWork, ActionWorkAutonomy, `{"level":3,"dials":null}`},
		{KindWork, ActionWorkMend, `{"model":"sonnet"}`},
		{KindWork, ActionWorkMend, `{"fix":"ci","model":"opus"}`},
		{KindMachine, ActionMendStart, `{"pr":3,"model":"opus"}`},
		{KindSession, ActionSessionForget, `{}`},
		{KindSession, ActionSessionForget, ``},
		{KindMachine, ActionMachineOptions, `{}`},
		{KindMachine, ActionMachineOptions, `{"repo":"Acme/App"}`},
	}
	for _, tc := range ok {
		if err := CheckCommand(tc.kind, tc.action, json.RawMessage(tc.args)); err != nil {
			t.Errorf("%s %s: %v", tc.action, tc.args, err)
		}
	}
	bad := []struct{ kind, action, args string }{
		{KindWork, "work.delete", `{}`},
		{KindSession, ActionWorkMessage, `{"text":"hi"}`},
		{KindMachine, ActionChatSend, `{"text":"hi"}`},
		{KindWork, ActionWorkCreate, `{"kind":"errand","objective":"fix"}`},
		{KindWork, ActionWorkAnswer, `{"text":"yes"}`},
		{KindWork, ActionWorkAnswer, `{"entry":3}`},
		{KindWork, ActionWorkAnswer, `{"entry":3,"text":"  "}`},
		{KindWork, ActionWorkApprove, `{}`},
		{KindWork, ActionWorkReject, `{"version":1}`},
		{KindWork, ActionWorkMessage, ``},
		{KindWork, ActionWorkMessage, `{"text":""}`},
		{KindWork, ActionWorkMessage, `{"text":"hi","extra":1}`},
		{KindWork, ActionWorkMessage, `{"text":"hi"} {}`},
		{KindWork, ActionWorkMessage, `{"text":"hi"}}`},
		{KindWork, ActionWorkMessage, `[]`},
		{KindSession, ActionChatPermission, `{"allow":true}`},
		{KindTodo, ActionTodoUpdate, `{}`},
		{KindTodo, ActionTodoUpdate, `{"title":""}`},
		{KindMachine, ActionWorkCreate, `{"kind":"job","objective":"x"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand"}`},
		{KindSession, ActionWorkPause, `{}`},
		{KindWork, ActionWorkPause, `{"why":"x"}`},
		{KindWork, ActionWorkResume, `[]`},
		{KindWork, ActionWorkCancel, `{"confirm":true}`},
		{KindWork, ActionWorkClose, `{} {}`},
		{KindWork, ActionChatInterrupt, `{}`},
		{KindSession, ActionChatInterrupt, `{"now":true}`},
		{KindWork, ActionSessionClose, `{}`},
		{KindWork, ActionWorkCap, `{}`},
		{KindWork, ActionWorkCap, `{"usd":0}`},
		{KindWork, ActionWorkCap, `{"usd":-1}`},
		{KindWork, ActionWorkCap, `{"usd":"5"}`},
		{KindWork, ActionWorkCap, `{"usd":5,"dials":{}}`},
		{KindSession, ActionWorkCap, `{"usd":5}`},
		{KindWork, ActionWorkAutonomy, `{}`},
		{KindWork, ActionWorkAutonomy, `{"level":0}`},
		{KindWork, ActionWorkAutonomy, `{"level":10}`},
		{KindWork, ActionWorkAutonomy, `{"level":1.5}`},
		{KindMachine, ActionTodoCreate, `{}`},
		{KindMachine, ActionTodoCreate, `{"title":"  "}`},
		{KindMachine, ActionTodoCreate, `{"title":"x","done":true}`},
		{KindTodo, ActionTodoCreate, `{"title":"x"}`},
		{KindTodo, ActionTodoRun, `{}`},
		{KindTodo, ActionTodoRun, `{"as":"job"}`},
		{KindTodo, ActionTodoRun, `{"as":"Errand"}`},
		{KindTodo, ActionTodoRun, `{"as":"errand","model":"x"}`},
		{KindWork, ActionTodoRun, `{"as":"errand"}`},
		{KindSession, ActionSessionShip, `{}`},
		{KindSession, ActionSessionShip, `{"message":"m","title":"t","draft":true}`},
		{KindSession, ActionSessionShip, `{"commit":true,"base":"main"}`},
		{KindSession, ActionSessionShip, `{"commit":"yes"}`},
		{KindWork, ActionSessionShip, `{"commit":true}`},
		{KindSession, ActionSessionShipText, `{"model":"x"}`},
		{KindWork, ActionSessionShipText, `{}`},
		{KindSession, ActionSessionMerge, `{"method":"squash"}`},
		{KindWork, ActionSessionMerge, `{}`},
		{KindSession, ActionSessionReopen, `{"now":true}`},
		{KindWork, ActionSessionReopen, `{}`},
		{KindWork, ActionWorkPRReady, `{"draft":false}`},
		{KindSession, ActionWorkPRReady, `{}`},
		{KindWork, ActionWorkPRMerge, `{"confirm":true}`},
		{KindSession, ActionWorkPRMerge, `{}`},
		{KindWork, ActionWorkPRMergeCancel, `[]`},
		{KindWork, ActionWorkPRRetry, `{"x":1}`},
		{KindWork, ActionWorkMend, `{"fix":"all"}`},
		{KindWork, ActionWorkMend, `{"fix":"CI"}`},
		{KindWork, ActionWorkMend, `{"confirm_budget":true}`},
		{KindMachine, ActionWorkMend, `{}`},
		{KindMachine, ActionMendStart, `{}`},
		{KindMachine, ActionMendStart, `{"pr":0}`},
		{KindMachine, ActionMendStart, `{"pr":-3}`},
		{KindMachine, ActionMendStart, `{"pr":1.5}`},
		{KindMachine, ActionMendStart, `{"pr":2,"fix":"all"}`},
		{KindMachine, ActionMendStart, `{"repo":"acme/app","pr":2}`},
		{KindWork, ActionMendStart, `{"pr":2}`},
		{KindWork, ActionBugFile, `{}`},
		{KindWork, ActionBugFile, `{"description":" \n "}`},
		{KindWork, ActionBugFile, `{"description":"` + strings.Repeat("é", MaxBugDescription+1) + `"}`},
		{KindWork, ActionBugFile, `{"title":"Totals","description":"off by one"}`},
		{KindWork, ActionBugFile, `{"description":"x","issue_number":3}`},
		{KindSession, ActionBugFile, `{"description":"x"}`},
		{KindWork, ActionBugStart, `{}`},
		{KindWork, ActionBugStart, `{"bug_id":""}`},
		{KindWork, ActionBugStart, `{"bug_id":" b1"}`},
		{KindWork, ActionBugStart, `{"bug_id":"b1","model":"x"}`},
		{KindWork, ActionBugStart, `{"bug_id":"b1","as":"session"}`},
		{KindWork, ActionBugStart, `{"as":"errand"}`},
		{KindWork, ActionBugReopen, `{"bug_id":"b1","as":"errand"}`},
		{KindWork, ActionBugReopen, `{"bug_id":"a\nb"}`},
		{KindWork, ActionBugDeployed, `{}`},
		{KindMachine, ActionBugDeployed, `{"bug_id":"b1"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"commission","objective":"ship","tool":"claude"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"commission","objective":"ship","model":"opus"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"commission","objective":"ship","effort":"high"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"commission","objective":"ship","branch":"main"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"commission","objective":"ship","new_branch":true}`},
		{KindMachine, ActionWorkCreate, `{"kind":"commission","objective":"ship","mode":"chat"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","tool":"cursor"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","tool":"Claude"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","mode":"tui"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","new_branch":true}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","model":" opus"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","model":"` + strings.Repeat("m", MaxOptionLen+1) + `"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","effort":"hi\ngh"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","branch":"main "}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","base":"main"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","prompt":"x"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"","tool":"claude"}`},
		{KindMachine, ActionWorkCreate, `{"kind":"errand","objective":"fix","new_branch":"yes"}`},
		{KindMachine, ActionWorkCompare, `{}`},
		{KindMachine, ActionWorkCompare, `{"objective":"  "}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","tool":"claude"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","model":"opus"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","branch":"a\tb"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","claude_model":"` + strings.Repeat("m", MaxOptionLen+1) + `"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","claude_effort":"` + strings.Repeat("m", MaxOptionLen+1) + `"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","grok_model":"` + strings.Repeat("m", MaxOptionLen+1) + `"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","grok_effort":"` + strings.Repeat("m", MaxOptionLen+1) + `"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","grok_effort":"hi\ngh"}`},
		{KindMachine, ActionWorkCompare, `{"objective":"x","claude_model":" opus"}`},
		{KindWork, ActionWorkCompare, `{"objective":"x"}`},
		{KindWork, ActionWorkPieceRoute, `{"piece":"p1"}`},
		{KindWork, ActionWorkPieceRoute, `{"piece":"p1","model":""}`},
		{KindWork, ActionWorkPieceRoute, `{"piece":"p1","model":"  "}`},
		{KindWork, ActionWorkPieceRoute, `{"model":"opus"}`},
		{KindWork, ActionWorkPieceRoute, `{"piece":"p1","model":"` + strings.Repeat("m", MaxOptionLen+1) + `"}`},
		{KindWork, ActionWorkPieceRoute, `{"piece":"p1","model":"opus","effort":" high"}`},
		{KindWork, ActionWorkPieceRoute, `{"piece":"p1","model":"opus","tool":"claude"}`},
		{KindSession, ActionWorkPieceRoute, `{"piece":"p1","model":"opus"}`},
		{KindWork, ActionWorkPieceRetry, `{}`},
		{KindWork, ActionWorkPieceRetry, `{"piece":" p1"}`},
		{KindWork, ActionWorkPieceRetry, `{"piece":"p1","model":"opus"}`},
		{KindMachine, ActionWorkPieceRetry, `{"piece":"p1"}`},
		{KindWork, ActionWorkPieceSkip, `{}`},
		{KindWork, ActionWorkPieceSkip, `{"piece":""}`},
		{KindWork, ActionWorkPieceSkip, `{"piece":"a\nb"}`},
		{KindWork, ActionWorkPieceSkip, `{"piece":"p1","confirm":true}`},
		{KindSession, ActionWorkPieceSkip, `{"piece":"p1"}`},
		{KindWork, ActionWorkRestart, `{}`},
		{KindWork, ActionWorkRestart, `{"role":"reviewer"}`},
		{KindWork, ActionWorkRestart, `{"role":"Manager"}`},
		{KindWork, ActionWorkRestart, `{"role":"manager","piece":"p1"}`},
		{KindWork, ActionWorkRestart, `{"role":"worker","piece":" p1"}`},
		{KindWork, ActionWorkRestart, `{"role":"worker","fresh":true}`},
		{KindSession, ActionWorkRestart, `{"role":"manager"}`},
		{KindWork, ActionWorkAutonomy, `{"dials":null}`},
		{KindWork, ActionWorkAutonomy, `{"level":10,"dials":{}}`},
		{KindWork, ActionWorkAutonomy, `{"level":-1,"dials":{}}`},
		{KindWork, ActionWorkAutonomy, `{"level":3,"dials":{"discovery":6}}`},
		{KindWork, ActionWorkAutonomy, `{"level":3,"dials":{"supervision":-1}}`},
		{KindWork, ActionWorkAutonomy, `{"level":3,"dials":{"test_level":9}}`},
		{KindWork, ActionWorkAutonomy, `{"level":3,"dials":{"bravery":3}}`},
		{KindWork, ActionWorkAutonomy, `{"level":3,"dials":{"discovery":2.5}}`},
		{KindWork, ActionWorkAutonomy, `{"level":3,"dials":[]}`},
		{KindWork, ActionWorkMend, `{"model":" opus"}`},
		{KindWork, ActionWorkMend, `{"model":"` + strings.Repeat("m", MaxOptionLen+1) + `"}`},
		{KindMachine, ActionMendStart, `{"pr":3,"model":"op\u0000us"}`},
		{KindSession, ActionSessionForget, `{"confirm":true}`},
		{KindWork, ActionSessionForget, `{}`},
		{KindMachine, ActionSessionForget, `{}`},
		{KindMachine, ActionMachineOptions, `{"repo":"app"}`},
		{KindMachine, ActionMachineOptions, `{"repo":"acme/app/x"}`},
		{KindMachine, ActionMachineOptions, `{"repo":"acme/a b"}`},
		{KindMachine, ActionMachineOptions, `{"branch":"main"}`},
		{KindSession, ActionMachineOptions, `{}`},
	}
	for _, tc := range bad {
		if err := CheckCommand(tc.kind, tc.action, json.RawMessage(tc.args)); err == nil {
			t.Errorf("%s on %s with %s has no error", tc.action, tc.kind, tc.args)
		}
	}
}

func TestCheckPresence(t *testing.T) {
	items := func(n int) []PresenceItem {
		out := make([]PresenceItem, n)
		for i := range out {
			out[i] = PresenceItem{Kind: KindSession, ID: fmt.Sprint("s", i)}
		}
		return out
	}
	for name, p := range map[string]PresencePut{
		"empty":        {MachineID: "m1"},
		"no items":     {MachineID: "m1", Items: []PresenceItem{}},
		"both kinds":   {MachineID: "m1", Items: []PresenceItem{{Kind: KindWork, ID: "w1", Active: true}, {Kind: KindSession, ID: "s1"}}},
		"same id":      {MachineID: "m1", Items: []PresenceItem{{Kind: KindWork, ID: "x"}, {Kind: KindSession, ID: "x"}}},
		"the most":     {MachineID: "m1", Items: items(MaxPresenceItems)},
		"chat-like id": {MachineID: "m1", Items: []PresenceItem{{Kind: KindSession, ID: "s1/12"}}},
		"a mac":        {MachineID: "m1", Device: DeviceMac, Items: items(1)},
		"a phone":      {MachineID: "8F2C-41", Device: DevicePhone, Items: items(1)},
	} {
		if err := CheckPresence(p); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, p := range map[string]PresencePut{
		"no machine":       {Items: items(1)},
		"bad machine":      {MachineID: "a b"},
		"too many":         {MachineID: "m1", Items: items(MaxPresenceItems + 1)},
		"todo kind":        {MachineID: "m1", Items: []PresenceItem{{Kind: KindTodo, ID: "t1"}}},
		"no kind":          {MachineID: "m1", Items: []PresenceItem{{ID: "t1"}}},
		"empty id":         {MachineID: "m1", Items: []PresenceItem{{Kind: KindWork}}},
		"spaced id":        {MachineID: "m1", Items: []PresenceItem{{Kind: KindWork, ID: " w1"}}},
		"duplicate":        {MachineID: "m1", Items: []PresenceItem{{Kind: KindWork, ID: "w1"}, {Kind: KindWork, ID: "w1"}}},
		"duplicate active": {MachineID: "m1", Items: []PresenceItem{{Kind: KindWork, ID: "w1"}, {Kind: KindWork, ID: "w1", Active: true}}},
		"unknown device":   {MachineID: "m1", Device: "ipad"},
		"device case":      {MachineID: "m1", Device: "Phone"},
		"phone bad id":     {MachineID: "a b", Device: DevicePhone},
	} {
		if err := CheckPresence(p); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestCheckPushDevice(t *testing.T) {
	good := PushDevice{DeviceID: "phone-1", Token: strings.Repeat("ab", 32), Environment: PushSandbox}
	with := func(change func(*PushDevice)) PushDevice {
		d := good
		change(&d)
		return d
	}
	for name, d := range map[string]PushDevice{
		"sandbox":       good,
		"production":    with(func(d *PushDevice) { d.Environment = PushProduction }),
		"teammates":     with(func(d *PushDevice) { d.Teammates = true }),
		"longest token": with(func(d *PushDevice) { d.Token = strings.Repeat("0f", 100) }),
		"upper hex":     with(func(d *PushDevice) { d.Token = strings.Repeat("AB", 32) }),
	} {
		if err := CheckPushDevice(d); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, d := range map[string]PushDevice{
		"no device id":     with(func(d *PushDevice) { d.DeviceID = "" }),
		"bad device id":    with(func(d *PushDevice) { d.DeviceID = "a/b" }),
		"long device id":   with(func(d *PushDevice) { d.DeviceID = strings.Repeat("x", MaxIDLen+1) }),
		"no token":         with(func(d *PushDevice) { d.Token = "" }),
		"short token":      with(func(d *PushDevice) { d.Token = strings.Repeat("ab", 31) }),
		"long token":       with(func(d *PushDevice) { d.Token = strings.Repeat("ab", 100) + "a" }),
		"longer token":     with(func(d *PushDevice) { d.Token = strings.Repeat("ab", 101) }),
		"odd token":        with(func(d *PushDevice) { d.Token = strings.Repeat("a", 65) }),
		"not hex":          with(func(d *PushDevice) { d.Token = strings.Repeat("zz", 32) }),
		"spaced token":     with(func(d *PushDevice) { d.Token = strings.Repeat("ab", 31) + " a" }),
		"no environment":   with(func(d *PushDevice) { d.Environment = "" }),
		"bad environment":  with(func(d *PushDevice) { d.Environment = "development" }),
		"environment case": with(func(d *PushDevice) { d.Environment = "Sandbox" }),
	} {
		if err := CheckPushDevice(d); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestCheckAnalyticsReport(t *testing.T) {
	words := func(n, size int) string {
		out := make([]string, n)
		for i := range out {
			out[i] = `"` + strings.Repeat("w", size) + `"`
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	clauses := func(n int) string {
		out := make([]string, n)
		for i := range out {
			out[i] = `{"dim":"repo","values":["acme/app"]}`
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	word := strings.Repeat("w", MaxExploreWord)
	ok := []string{
		`{"view":"overview","period":"day"}`,
		`{"view":"overview","period":"week","page":2}`,
		`{"view":"delivery","period":"month"}`,
		`{"view":"quality","period":"quarter","page":0}`,
		`{"view":"business","period":"year","page":1}`,
		`{"view":"explore","period":"month"}`,
		`{"view":"explore","period":"month","explore":{}}`,
		`{"view":"explore","period":"week","page":1,"explore":{"dataset":"sessions","by":["repo","model"],"measures":["cost"],` +
			`"where":[{"dim":"repo","values":["acme/app","acme/web"]},{"dim":"model","values":["opus"],"not":true}],` +
			`"sort":"-cost","limit":20,"facets":["model"]}}`,
		`{"view":"explore","period":"day","explore":{"by":` + words(MaxExploreList, MaxExploreWord) + `}}`,
		`{"view":"explore","period":"day","explore":{"measures":` + words(MaxExploreList, 1) + `}}`,
		`{"view":"explore","period":"day","explore":{"facets":` + words(MaxExploreList, 1) + `}}`,
		`{"view":"explore","period":"day","explore":{"where":` + clauses(MaxExploreList) + `}}`,
		`{"view":"explore","period":"day","explore":{"where":[{"dim":"repo","values":` + words(MaxExploreList, MaxExploreWord) + `}]}}`,
		`{"view":"explore","period":"day","explore":{"where":[{"dim":"` + word + `","values":["x"]}]}}`,
		`{"view":"explore","period":"day","explore":{"dataset":"` + word + `","sort":"` + word + `"}}`,
		`{"view":"explore","period":"day","explore":{"limit":` + fmt.Sprint(MaxExploreLimit) + `}}`,
		`{"view":"explore","period":"day","explore":{"limit":0}}`,
		`{"view":"schema"}`,
		`{"view":"schema","period":"month"}`,
		`{"view":"questions"}`,
		`{"view":"questions","period":"week","page":0}`,
	}
	for _, args := range ok {
		if err := CheckCommand(KindMachine, ActionAnalyticsReport, json.RawMessage(args)); err != nil {
			t.Errorf("%.120s: %v", args, err)
		}
	}
	bad := map[string]string{
		"no view":             `{"period":"day"}`,
		"unknown view":        `{"view":"costs","period":"day"}`,
		"view case":           `{"view":"Overview","period":"day"}`,
		"no period":           `{"view":"overview"}`,
		"unknown period":      `{"view":"overview","period":"decade"}`,
		"period case":         `{"view":"overview","period":"Month"}`,
		"negative page":       `{"view":"overview","period":"day","page":-1}`,
		"page on schema":      `{"view":"schema","page":1}`,
		"page on questions":   `{"view":"questions","page":1}`,
		"bad period schema":   `{"view":"schema","period":"decade"}`,
		"unknown key":         `{"view":"overview","period":"day","repo":"acme/app"}`,
		"csv":                 `{"view":"overview","period":"day","csv":"1"}`,
		"refresh":             `{"view":"overview","period":"day","refresh":"1"}`,
		"format":              `{"view":"business","period":"day","format":"csv"}`,
		"params map":          `{"view":"overview","period":"day","params":{}}`,
		"explore on overview": `{"view":"overview","period":"day","explore":{}}`,
		"explore on business": `{"view":"business","period":"day","explore":{"dataset":"x"}}`,
		"explore on schema":   `{"view":"schema","explore":{}}`,
		"unknown explore key": `{"view":"explore","period":"day","explore":{"from":"2026-01-01"}}`,
		"by too long":         `{"view":"explore","period":"day","explore":{"by":` + words(MaxExploreList+1, 1) + `}}`,
		"measures too long":   `{"view":"explore","period":"day","explore":{"measures":` + words(MaxExploreList+1, 1) + `}}`,
		"facets too long":     `{"view":"explore","period":"day","explore":{"facets":` + words(MaxExploreList+1, 1) + `}}`,
		"too many clauses":    `{"view":"explore","period":"day","explore":{"where":` + clauses(MaxExploreList+1) + `}}`,
		"too many values":     `{"view":"explore","period":"day","explore":{"where":[{"dim":"repo","values":` + words(MaxExploreList+1, 1) + `}]}}`,
		"no values":           `{"view":"explore","period":"day","explore":{"where":[{"dim":"repo","values":[]}]}}`,
		"no dim":              `{"view":"explore","period":"day","explore":{"where":[{"values":["x"]}]}}`,
		"dim with =":          `{"view":"explore","period":"day","explore":{"where":[{"dim":"a=b","values":["x"]}]}}`,
		"dim with !":          `{"view":"explore","period":"day","explore":{"where":[{"dim":"a!","values":["x"]}]}}`,
		"long dim":            `{"view":"explore","period":"day","explore":{"where":[{"dim":"` + word + `w","values":["x"]}]}}`,
		"long value":          `{"view":"explore","period":"day","explore":{"where":[{"dim":"repo","values":["` + word + `w"]}]}}`,
		"long by":             `{"view":"explore","period":"day","explore":{"by":["` + word + `w"]}}`,
		"long dataset":        `{"view":"explore","period":"day","explore":{"dataset":"` + word + `w"}}`,
		"long sort":           `{"view":"explore","period":"day","explore":{"sort":"` + word + `w"}}`,
		"empty word":          `{"view":"explore","period":"day","explore":{"by":[""]}}`,
		"comma in a word":     `{"view":"explore","period":"day","explore":{"by":["repo,model"]}}`,
		"comma in a value":    `{"view":"explore","period":"day","explore":{"where":[{"dim":"repo","values":["a,b"]}]}}`,
		"control character":   `{"view":"explore","period":"day","explore":{"measures":["co\nst"]}}`,
		"limit over the most": `{"view":"explore","period":"day","explore":{"limit":` + fmt.Sprint(MaxExploreLimit+1) + `}}`,
		"negative limit":      `{"view":"explore","period":"day","explore":{"limit":-1}}`,
	}
	for name, args := range bad {
		if err := CheckCommand(KindMachine, ActionAnalyticsReport, json.RawMessage(args)); err == nil {
			t.Errorf("%s: %.120s has no error", name, args)
		}
	}
	if err := CheckCommand(KindWork, ActionAnalyticsReport, json.RawMessage(`{"view":"overview","period":"day"}`)); err == nil {
		t.Error("analytics.report on a work item has no error")
	}
}

func TestReplyKind(t *testing.T) {
	for action, want := range map[string]string{
		ActionAnalyticsReport: ReplyAnalytics, ActionSessionShipText: ReplyShipText, ActionMachineOptions: ReplyMachineOptions,
	} {
		if got, ok := ReplyKind(action); !ok || got != want {
			t.Errorf("ReplyKind(%s) = %q, %t", action, got, ok)
		}
	}
	for _, action := range []string{ActionSessionShip, ActionWorkMessage, ActionWorkCompare, ActionSessionForget, ""} {
		if got, ok := ReplyKind(action); ok {
			t.Errorf("ReplyKind(%s) = %q, want none", action, got)
		}
	}
}

func TestCheckReply(t *testing.T) {
	good := Reply{CommandID: "c1", Kind: ReplyAnalytics, Status: ReplyOK, Body: json.RawMessage(`{"hours":1}`)}
	with := func(change func(*Reply)) Reply {
		r := good
		change(&r)
		return r
	}
	for name, r := range map[string]Reply{
		"analytics":     good,
		"ship text":     with(func(r *Reply) { r.Kind = ReplyShipText }),
		"options":       with(func(r *Reply) { r.Kind = ReplyMachineOptions }),
		"array body":    with(func(r *Reply) { r.Body = json.RawMessage(`[1]`) }),
		"error":         with(func(r *Reply) { r.Status, r.Error, r.Body = ReplyError, "The Mac could not read it.", nil }),
		"error no body": with(func(r *Reply) { r.Status, r.Error, r.Body = ReplyError, "no", json.RawMessage(`null`) }),
	} {
		if err := CheckReply("c1", r); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, r := range map[string]Reply{
		"other command":   with(func(r *Reply) { r.CommandID = "c2" }),
		"no command":      with(func(r *Reply) { r.CommandID = "" }),
		"no kind":         with(func(r *Reply) { r.Kind = "" }),
		"action as kind":  with(func(r *Reply) { r.Kind = ActionSessionShipText }),
		"no status":       with(func(r *Reply) { r.Status = "" }),
		"done status":     with(func(r *Reply) { r.Status = "done" }),
		"ok without body": with(func(r *Reply) { r.Body = nil }),
		"ok null body":    with(func(r *Reply) { r.Body = json.RawMessage(` null `) }),
		"ok with error":   with(func(r *Reply) { r.Error = "x" }),
		"error with body": with(func(r *Reply) { r.Status, r.Error = ReplyError, "x" }),
		"error no reason": with(func(r *Reply) { r.Status, r.Body = ReplyError, nil }),
		"error blank why": with(func(r *Reply) { r.Status, r.Error, r.Body = ReplyError, "  ", nil }),
	} {
		if err := CheckReply("c1", r); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestOwnerOnly(t *testing.T) {
	if !OwnerOnly(ActionWorkPieceSkip) {
		t.Error("work.piece.skip is not owner-only")
	}
	for _, action := range []string{ActionWorkPieceRoute, ActionWorkPieceRetry, ActionWorkRestart, ActionWorkCancel, "nope", ""} {
		if OwnerOnly(action) {
			t.Errorf("%q is owner-only", action)
		}
	}
}
