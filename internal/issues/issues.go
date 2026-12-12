// Package issues files a GitHub issue through gh.
package issues

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nickreck/agentctl/internal/agents"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/headless"
	"github.com/nickreck/agentctl/internal/paths"
	"github.com/nickreck/agentctl/internal/version"
)

// ImageData is an image sent inline (for example pasted into the Mac app).
type ImageData struct {
	Name string `json:"name"`
	Data string `json:"data"` // base64, optionally a data: URI
}

// Request is a bug or feature report.
//
// Images entries are local file paths or data: URIs. ImageData carries raw
// base64 with a file name. Every image is validated (PNG, JPEG, GIF or WebP,
// at most 10 MB, at most 5 per issue), copied under ~/.agentctl/issues/, and
// uploaded as an asset of the repo's "feedback-attachments" prerelease so the
// issue body can show it. Nothing is uploaded unless the caller files an issue
// with images; if the upload fails the issue is still filed and lists the
// local paths instead.
type Request struct {
	Kind       string      `json:"kind"` // bug (default) or feature
	Title      string      `json:"title"`
	Body       string      `json:"body"`
	Template   string      `json:"template,omitempty"` // "bug" or "feature": use that skeleton when body is empty
	Images     []string    `json:"images,omitempty"`
	ImageData  []ImageData `json:"image_data,omitempty"`
	IncludeEnv bool        `json:"include_env"`
}

// Result is what Create returns.
type Result struct {
	URL    string   `json:"url"`
	Label  string   `json:"label"`
	Images []string `json:"images,omitempty"` // local copies
	// Uploaded lists the asset URLs shown in the issue body.
	Uploaded []string `json:"uploaded,omitempty"`
	// Warning explains an upload that fell back to local paths.
	Warning string `json:"warning,omitempty"`
}

const (
	// ImageMax is the biggest image accepted, in bytes.
	ImageMax = 10 << 20
	// ImagesMax is how many images one issue takes.
	ImagesMax = 5
	// AttachTag is the release that holds every feedback image.
	AttachTag = "feedback-attachments"
)

// ghRun runs gh; tests replace it.
var ghRun = func(args ...string) (string, error) {
	out, err := exec.Command("gh", args...).CombinedOutput()
	return string(out), err
}

// Label maps a kind onto the GitHub label gh should apply.
func Label(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "feature", "enhancement", "idea":
		return "enhancement"
	}
	return "bug"
}

// Template is the skeleton body for a kind.
func Template(kind string) string {
	if Label(kind) == "enhancement" {
		return "## Problem\n\n(what are you trying to do?)\n\n## Proposal\n\n(what would you like to happen?)\n"
	}
	return "## What happened\n\n(describe the problem)\n\n## Steps to reproduce\n\n1. \n\n## Expected\n\n"
}

// Create opens an issue and returns its URL.
func Create(repo string, cfg config.Config, req Request) (Result, error) {
	if strings.TrimSpace(req.Title) == "" {
		return Result{}, fmt.Errorf("title is required")
	}
	if repo == "" {
		repo = "nickreck/agentctl"
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		switch strings.ToLower(req.Template) {
		case "bug", "feature":
			body = Template(req.Template)
		case "":
			return Result{}, fmt.Errorf("a body is required (or set template to bug|feature)")
		default:
			return Result{}, fmt.Errorf("unknown template %q", req.Template)
		}
	}
	saved, err := saveImages(req)
	if err != nil {
		return Result{}, err
	}
	var uploaded []string
	warning := ""
	if len(saved) > 0 {
		var uerr error
		uploaded, uerr = upload(repo, saved)
		if uerr != nil {
			warning = "images were not uploaded: " + uerr.Error()
			body += "\n\n## Attachments\n\nSaved on the reporter's machine (upload failed; attach by hand if needed):\n"
			for _, p := range saved {
				body += "\n- `" + redact(p) + "`"
			}
			body += "\n"
		} else {
			body += "\n\n## Screenshots\n\n"
			for _, u := range uploaded {
				body += "![screenshot](" + u + ")\n\n"
			}
		}
	}
	if req.IncludeEnv {
		body += "\n\n---\n" + EnvBlock(cfg)
	}
	label := Label(req.Kind)
	out, err := ghRun("issue", "create", "--repo", repo, "--title", req.Title, "--body", body, "--label", label)
	if err != nil {
		return Result{}, fmt.Errorf("%s", strings.TrimSpace(out))
	}
	return Result{URL: strings.TrimSpace(out), Label: label, Images: saved, Uploaded: uploaded, Warning: warning}, nil
}

// sniffExt returns the file extension for an allowed image type, judged by
// content (never the file name). SVG and everything else is refused.
func sniffExt(data []byte) (string, bool) {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return ".png", true
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return ".jpg", true
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return ".gif", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp", true
	}
	return "", false
}

// ValidateImage checks that data is an allowed image and returns its extension.
func ValidateImage(name string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("image %s is empty", name)
	}
	if len(data) > ImageMax {
		return "", fmt.Errorf("image %s is larger than %d MB", name, ImageMax>>20)
	}
	ext, ok := sniffExt(data)
	if !ok {
		return "", fmt.Errorf("image %s is not a PNG, JPEG, GIF or WebP file", name)
	}
	return ext, nil
}

// upload sends each saved image to the repo's feedback-attachments prerelease
// under a random name and returns the download URLs, in order.
func upload(repo string, saved []string) ([]string, error) {
	if out, err := ghRun("release", "view", AttachTag, "--repo", repo); err != nil {
		if out, err = ghRun("release", "create", AttachTag, "--repo", repo, "--prerelease",
			"--title", "Feedback attachments", "--notes", "Images attached to issues. Do not delete."); err != nil {
			return nil, fmt.Errorf("%s", strings.TrimSpace(out))
		}
	}
	tmp, err := os.MkdirTemp("", "agentctl-issue-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	var urls []string
	for _, p := range saved {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		ext, _ := sniffExt(data)
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return nil, err
		}
		name := hex.EncodeToString(rnd[:]) + ext
		tmpPath := filepath.Join(tmp, name)
		if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
			return nil, err
		}
		if out, err := ghRun("release", "upload", AttachTag, tmpPath, "--repo", repo); err != nil {
			return nil, fmt.Errorf("%s", strings.TrimSpace(out))
		}
		urls = append(urls, "https://github.com/"+repo+"/releases/download/"+AttachTag+"/"+name)
	}
	return urls, nil
}

func saveImages(req Request) ([]string, error) {
	if n := len(req.Images) + len(req.ImageData); n > ImagesMax {
		return nil, fmt.Errorf("an issue takes at most %d images, got %d", ImagesMax, n)
	}
	dir := filepath.Join(paths.Home(), "issues", time.Now().Format("20060102-150405"))
	var saved []string
	put := func(name string, data []byte) error {
		ext, err := ValidateImage(name, data)
		if err != nil {
			return err
		}
		name = filepath.Base(strings.TrimSpace(name))
		if name == "." || name == "/" || name == "" {
			name = "image" + ext
		}
		path, err := SaveImage(dir, fmt.Sprintf("%d-%s", len(saved)+1, name), data)
		if err != nil {
			return err
		}
		saved = append(saved, path)
		return nil
	}
	for _, img := range req.Images {
		img = strings.TrimSpace(img)
		if img == "" {
			continue
		}
		if strings.HasPrefix(img, "data:") {
			data, ext, err := decodeDataURI(img)
			if err != nil {
				return nil, err
			}
			if err := put("pasted"+ext, data); err != nil {
				return nil, err
			}
			continue
		}
		if fi, err := os.Stat(img); err == nil && fi.Size() > ImageMax {
			return nil, fmt.Errorf("image %s is larger than %d MB", filepath.Base(img), ImageMax>>20)
		}
		data, err := os.ReadFile(img)
		if err != nil {
			return nil, fmt.Errorf("image: %w", err)
		}
		if err := put(filepath.Base(img), data); err != nil {
			return nil, err
		}
	}
	for _, d := range req.ImageData {
		raw := d.Data
		ext := ".png"
		if strings.HasPrefix(raw, "data:") {
			data, e, err := decodeDataURI(raw)
			if err != nil {
				return nil, err
			}
			ext = e
			name := d.Name
			if name == "" {
				name = "pasted" + ext
			}
			if err := put(name, data); err != nil {
				return nil, err
			}
			continue
		}
		data, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, fmt.Errorf("image_data %q: %w", d.Name, err)
		}
		name := d.Name
		if name == "" {
			name = "pasted" + ext
		}
		if err := put(name, data); err != nil {
			return nil, err
		}
	}
	return saved, nil
}

func decodeDataURI(uri string) ([]byte, string, error) {
	head, payload, ok := strings.Cut(uri, ",")
	if !ok {
		return nil, "", fmt.Errorf("malformed data URI")
	}
	ext := ".png"
	switch {
	case strings.Contains(head, "jpeg"), strings.Contains(head, "jpg"):
		ext = ".jpg"
	case strings.Contains(head, "gif"):
		ext = ".gif"
	case strings.Contains(head, "webp"):
		ext = ".webp"
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, "", fmt.Errorf("data URI: %w", err)
	}
	return data, ext, nil
}

// EnvBlock describes the install for a bug report: version, OS and the tools
// with their paths and sign-in state. The home directory is redacted.
func EnvBlock(cfg config.Config) string {
	var b strings.Builder
	fmt.Fprintf(&b, "agentctl: %s\nos: %s/%s\ngo: %s\n", version.Version, runtime.GOOS, runtime.GOARCH, runtime.Version())
	if v := strings.TrimSpace(run("uname", "-sr")); v != "" {
		fmt.Fprintf(&b, "kernel: %s\n", v)
	}
	for _, t := range []struct{ name, bin string }{{"git", ""}, {"gh", ""}} {
		p, err := exec.LookPath(t.name)
		if err != nil {
			fmt.Fprintf(&b, "%s: missing\n", t.name)
			continue
		}
		fmt.Fprintf(&b, "%s: %s\n", t.name, redact(p))
	}
	for _, tool := range []string{agents.Claude, agents.Grok} {
		configured := cfg.ClaudePath
		if tool == agents.Grok {
			configured = cfg.GrokPath
		}
		info, err := agents.Find(tool, configured)
		if err != nil {
			fmt.Fprintf(&b, "%s: not found\n", tool)
			continue
		}
		auth := "signed out"
		if ok, aerr := agents.Authenticated(tool, info.Path); aerr != nil {
			auth = "auth unknown"
		} else if ok {
			auth = "signed in"
		}
		fmt.Fprintf(&b, "%s: %s (%s)\n", tool, redact(info.Path), auth)
	}
	return b.String()
}

func redact(s string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		s = strings.ReplaceAll(s, home, "~")
	}
	return s
}

func run(name string, args ...string) string {
	out, _ := exec.Command(name, args...).Output()
	return string(out)
}

// HeadlessJSON asks an agent for a short answer.
func HeadlessJSON(tool, bin, prompt string) (string, error) {
	return headless.Run(tool, bin, prompt, 0)
}

// SaveImage writes a pasted image into the state directory and returns the path.
func SaveImage(dir string, name string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, data, 0o600)
}
