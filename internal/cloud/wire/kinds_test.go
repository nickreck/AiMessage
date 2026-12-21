package wire

import (
	"encoding/json"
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
	}
	for _, tc := range bad {
		if err := CheckCommand(tc.kind, tc.action, json.RawMessage(tc.args)); err == nil {
			t.Errorf("%s on %s with %s has no error", tc.action, tc.kind, tc.args)
		}
	}
}
