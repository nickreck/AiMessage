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
		{KindWork, ActionWorkAutonomy, `{"level":5,"dials":{}}`},
		{KindMachine, ActionTodoCreate, `{}`},
		{KindMachine, ActionTodoCreate, `{"title":"  "}`},
		{KindMachine, ActionTodoCreate, `{"title":"x","done":true}`},
		{KindTodo, ActionTodoCreate, `{"title":"x"}`},
		{KindTodo, ActionTodoRun, `{}`},
		{KindTodo, ActionTodoRun, `{"as":"job"}`},
		{KindTodo, ActionTodoRun, `{"as":"Errand"}`},
		{KindTodo, ActionTodoRun, `{"as":"errand","model":"x"}`},
		{KindWork, ActionTodoRun, `{"as":"errand"}`},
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
