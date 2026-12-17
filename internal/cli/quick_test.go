package cli

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/nickreck/aimessage/internal/sessions"
)

func TestNewQuickMakesABackgroundQuickChatSession(t *testing.T) {
	na, err := parseNewArgs([]string{"--quick", "--attach", "a.png", "--attach", "b.log", "-m", "opus", "fix", "the", "button"})
	if err != nil {
		t.Fatal(err)
	}
	if na.req.Role != sessions.RoleQuick || na.req.Mode != sessions.ModeChat || !na.detach || na.req.Prompt != "fix the button" || na.req.Model != "opus" {
		t.Fatalf("%+v", na)
	}
	if len(na.attach) != 2 || na.attach[0] != "a.png" || na.attach[1] != "b.log" {
		t.Fatalf("attach %v", na.attach)
	}
	// without --quick the session is the old terminal one
	plain, err := parseNewArgs([]string{"hello"})
	if err != nil || plain.req.Role != "" || plain.req.Mode != sessions.ModeTerminal || plain.detach {
		t.Fatalf("%+v %v", plain, err)
	}
	for _, bad := range [][]string{{"--attach", "a.png", "x"}, {"--quick"}, {"--quick", "--compare", "x"}, {"--quick", "--attach"}} {
		if _, err := parseNewArgs(bad); err == nil {
			t.Errorf("%v should be refused", bad)
		}
	}
}

func TestQuickAttachmentsReadTheFiles(t *testing.T) {
	dir := t.TempDir()
	png := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(png, []byte("png bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := quickAttachments([]string{png})
	if err != nil || len(got) != 1 || got[0].Name != "shot.png" || got[0].MediaType != "image/png" {
		t.Fatalf("%+v %v", got, err)
	}
	if b, _ := base64.StdEncoding.DecodeString(got[0].Data); string(b) != "png bytes" {
		t.Errorf("data %q", b)
	}
	if _, err := quickAttachments([]string{filepath.Join(dir, "missing.png")}); err == nil {
		t.Error("a missing file must fail")
	}
}
