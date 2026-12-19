package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteDocCreatesAPluginWithFrontMatter(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	if err := WriteDoc("dbtips", "query-style", "", "# How to query\nUse read replicas."); err != nil {
		t.Fatal(err)
	}
	if !HasPlugin("dbtips") {
		t.Fatal("a written skill has a plugin manifest, which Resolve needs")
	}
	docs, err := Docs("dbtips")
	if err != nil || len(docs) != 1 || docs[0].Name != "query-style" {
		t.Fatalf("%+v %v", docs, err)
	}
	md := docs[0].Markdown
	if !strings.HasPrefix(md, "---\nname: \"query-style\"\ndescription: \"How to query\"\n---") || !strings.Contains(md, "Use read replicas.") {
		t.Fatalf("front matter added: %q", md)
	}
	if got := skillName(filepath.Dir(docPath("dbtips", "query-style"))); got != "query-style" {
		t.Fatalf("the import reader finds the name: %q", got)
	}
	// Markdown that has its own front matter is kept as written, and a rewrite replaces the file.
	own := "---\nname: query-style\ndescription: mine\n---\nbody"
	if err := WriteDoc("dbtips", "query-style", "ignored", own); err != nil {
		t.Fatal(err)
	}
	docs, _ = Docs("dbtips")
	if docs[0].Markdown != own {
		t.Fatalf("%q", docs[0].Markdown)
	}
	// Another file in the skill's folder survives a rewrite; a quote in the description cannot break the front matter.
	extra := filepath.Join(filepath.Dir(docPath("dbtips", "query-style")), "run.sh")
	if err := os.WriteFile(extra, []byte("echo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteDoc("dbtips", "query-style", `say "hi"`+"\nname: evil", "text"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatal("a rewrite removed another file")
	}
	docs, _ = Docs("dbtips")
	if strings.Count(docs[0].Markdown, "\nname:") != 1 {
		t.Fatalf("injection: %q", docs[0].Markdown)
	}
	if err := WriteDoc("dbtips", "second", "", "two"); err != nil {
		t.Fatal(err)
	}
	if docs, _ = Docs("dbtips"); len(docs) != 2 {
		t.Fatalf("%+v", docs)
	}
	if err := RemoveDoc("dbtips", "second"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveDoc("dbtips", "second"); err == nil {
		t.Fatal("removing twice must say it is gone")
	}
	if docs, _ = Docs("dbtips"); len(docs) != 1 || !HasPlugin("dbtips") {
		t.Fatalf("%+v", docs)
	}
}

func TestWriteDocRefusesBadInput(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	for name, args := range map[string][3]string{
		"bad name":  {"s", "../x", "text"},
		"upper":     {"s", "Name", "text"},
		"empty":     {"s", "ok", "  "},
		"bad id":    {"../s", "ok", "text"},
		"too large": {"s", "ok", strings.Repeat("a", MaxDocBytes+1)},
	} {
		if err := WriteDoc(args[0], args[1], "", args[2]); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := os.Stat(SkillDir("s")); err == nil {
		t.Error("a refused write created files")
	}
}
