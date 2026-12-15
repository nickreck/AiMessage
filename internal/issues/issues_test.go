package issues

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/config"
)

func stub(t *testing.T) *[]string {
	t.Helper()
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	var got []string
	old := ghRun
	ghRun = func(args ...string) (string, error) { got = args; return "https://github.com/x/y/issues/1\n", nil }
	t.Cleanup(func() { ghRun = old })
	return &got
}

func TestLabelAndNoTitlePrefix(t *testing.T) {
	got := stub(t)
	res, err := Create("x/y", config.Default(), Request{Kind: "feature", Title: "Add it", Body: "please"})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(*got, "\x00")
	if !strings.Contains(args, "--label\x00enhancement") || !strings.Contains(args, "--title\x00Add it\x00") {
		t.Fatalf("args %q", *got)
	}
	if res.Label != "enhancement" || res.URL == "" || Label("bug") != "bug" || Label("") != "bug" {
		t.Fatalf("%+v", res)
	}
}

func TestBodyRequiredUnlessTemplate(t *testing.T) {
	got := stub(t)
	if _, err := Create("x/y", config.Default(), Request{Title: "t", Body: "  "}); err == nil {
		t.Fatal("empty body must fail")
	}
	if _, err := Create("x/y", config.Default(), Request{Title: "t", Template: "bug"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(*got, " "), "Steps to reproduce") {
		t.Fatalf("template missing: %q", *got)
	}
	if _, err := Create("x/y", config.Default(), Request{Title: "t", Template: "nope"}); err == nil {
		t.Fatal("unknown template must fail")
	}
}

var (
	pngBytes  = append([]byte("\x89PNG\r\n\x1a\n"), []byte("data")...)
	jpegBytes = []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2}
)

func TestImagesUploadedAndLinked(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	var calls [][]string
	var body string
	old := ghRun
	ghRun = func(args ...string) (string, error) {
		calls = append(calls, args)
		if args[0] == "issue" {
			for i, a := range args {
				if a == "--body" {
					body = args[i+1]
				}
			}
			return "https://github.com/x/y/issues/1\n", nil
		}
		if args[1] == "view" {
			return "not found", os.ErrNotExist
		}
		return "", nil
	}
	t.Cleanup(func() { ghRun = old })
	src := filepath.Join(t.TempDir(), "shot.png")
	os.WriteFile(src, pngBytes, 0o600)
	res, err := Create("x/y", config.Default(), Request{Title: "t", Body: "b",
		Images:    []string{src, "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpegBytes)},
		ImageData: []ImageData{{Name: "a.png", Data: base64.StdEncoding.EncodeToString(pngBytes)}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 3 || len(res.Uploaded) != 3 || res.Warning != "" {
		t.Fatalf("%+v", res)
	}
	for _, p := range res.Images {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	creates, uploads := 0, 0
	for _, c := range calls {
		if c[0] == "release" && c[1] == "create" {
			creates++
		}
		if c[0] == "release" && c[1] == "upload" {
			uploads++
			if strings.Contains(c[3], "shot") {
				t.Fatalf("asset name leaks the file name: %v", c)
			}
		}
	}
	if creates != 1 || uploads != 3 {
		t.Fatalf("creates=%d uploads=%d", creates, uploads)
	}
	if strings.Count(body, "![screenshot](https://github.com/x/y/releases/download/feedback-attachments/") != 3 {
		t.Fatalf("body %q", body)
	}
}

func TestImageUploadFailureFallsBackToPaths(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	var body string
	old := ghRun
	ghRun = func(args ...string) (string, error) {
		if args[0] == "issue" {
			body = strings.Join(args, " ")
			return "https://github.com/x/y/issues/2\n", nil
		}
		return "denied", os.ErrPermission
	}
	t.Cleanup(func() { ghRun = old })
	src := filepath.Join(t.TempDir(), "shot.png")
	os.WriteFile(src, pngBytes, 0o600)
	res, err := Create("x/y", config.Default(), Request{Title: "t", Body: "b", Images: []string{src}})
	if err != nil || res.Warning == "" || len(res.Uploaded) != 0 || !strings.Contains(body, "Saved on the reporter's machine") {
		t.Fatalf("%+v %v %q", res, err, body)
	}
}

func TestImageValidation(t *testing.T) {
	stub(t)
	dir := t.TempDir()
	bad := filepath.Join(dir, "notes.png")
	os.WriteFile(bad, []byte("<svg/>"), 0o600)
	svg := filepath.Join(dir, "a.svg")
	os.WriteFile(svg, []byte("<svg xmlns='x'/>"), 0o600)
	for _, p := range []string{bad, svg, "/nope/missing.png"} {
		if _, err := Create("x/y", config.Default(), Request{Title: "t", Body: "b", Images: []string{p}}); err == nil {
			t.Fatalf("%s must fail", p)
		}
	}
	var six []string
	good := filepath.Join(dir, "g.png")
	os.WriteFile(good, pngBytes, 0o600)
	for i := 0; i < 6; i++ {
		six = append(six, good)
	}
	if _, err := Create("x/y", config.Default(), Request{Title: "t", Body: "b", Images: six}); err == nil {
		t.Fatal("six images must fail")
	}
	big := filepath.Join(dir, "big.png")
	os.WriteFile(big, append(append([]byte{}, pngBytes...), make([]byte, ImageMax)...), 0o600)
	if _, err := Create("x/y", config.Default(), Request{Title: "t", Body: "b", Images: []string{big}}); err == nil {
		t.Fatal("oversized image must fail")
	}
}

func TestEnvBlock(t *testing.T) {
	e := EnvBlock(config.Default())
	if !strings.Contains(e, "aimessage: ") || !strings.Contains(e, "claude:") {
		t.Fatal(e)
	}
}
