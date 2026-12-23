package guard

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// The session's temp directory is the one place a read-only session can write (redirects and
// go build -o), so code must not run from there or from anywhere else outside the checkout: a
// test, build or script takes no expansion, no .., and an absolute path only inside CodeRoots.

// tempDirs returns the session's temp directory and, for /var and /tmp, its /private twin (macOS
// links one to the other), or nothing when TempDir is empty, relative or the root.
func (o Options) tempDirs() []string {
	dir := path.Clean(o.TempDir)
	if o.TempDir == "" || !path.IsAbs(dir) || dir == "/" {
		return nil
	}
	for _, link := range []string{"/var", "/tmp"} {
		switch private := "/private" + link; {
		case dir == link || strings.HasPrefix(dir, link+"/"):
			return []string{dir, "/private" + dir}
		case dir == private || strings.HasPrefix(dir, private+"/"):
			return []string{dir, strings.TrimPrefix(dir, "/private")}
		}
	}
	return []string{dir}
}

func (o Options) inTemp(target token) bool {
	dirs := o.tempDirs()
	if len(dirs) == 0 {
		return false
	}
	// With exactly one $ and an expansion in the word, that $ starts $TMPDIR: plainPath refuses
	// every other expansion ($, backticks, <( ) in the rest.
	expanded := target.dollar && strings.Count(target.text, "$") == 1
	for _, prefix := range []string{"$TMPDIR/", "${TMPDIR}/"} {
		if rest, ok := strings.CutPrefix(target.text, prefix); ok && expanded {
			return scratchPath(rest)
		}
	}
	for _, dir := range dirs {
		if rest, ok := strings.CutPrefix(target.text, dir+"/"); ok && !target.dollar && scratchPath(rest) {
			return true
		}
	}
	return false
}

// scratchPath reports whether p, below the temp directory, is a plain path to a scratch file and
// not to git's own files: a .git folder or file, or a config, would make git run a program
// (core.fsmonitor, a pager) when a later git -C reads a repository left in temp.
func scratchPath(p string) bool {
	if !plainPath(p) {
		return false
	}
	segments := strings.Split(p, "/")
	return !slices.ContainsFunc(segments, func(s string) bool { return strings.EqualFold(s, ".git") }) &&
		!strings.EqualFold(segments[len(segments)-1], "config")
}

func (o Options) underTemp(p string) bool {
	return strings.HasPrefix(p, "/") && slices.ContainsFunc(o.tempDirs(), func(dir string) bool { return within(p, dir) })
}

// inCodeRoot ignores a root that is not an absolute folder below /, so a bad setting allows nothing.
func (o Options) inCodeRoot(p string) bool {
	return slices.ContainsFunc(o.CodeRoots, func(root string) bool {
		root = path.Clean(root)
		return path.IsAbs(root) && root != "/" && within(p, root)
	})
}

// within compares segment by segment and ignores case, as macOS file systems do, so /VAR/x is in
// /var.
func within(p, dir string) bool {
	ps, ds := strings.Split(path.Clean(p), "/"), strings.Split(path.Clean(dir), "/")
	if len(ps) < len(ds) {
		return false
	}
	for i, d := range ds {
		if !strings.EqualFold(ps[i], d) {
			return false
		}
	}
	return true
}

// plainPathChars are the characters of a path that no shell expands.
var plainPathChars = regexp.MustCompile(`^[A-Za-z0-9._+@%,=:/-]+$`)

func plainPath(p string) bool { return plainPathChars.MatchString(p) && !hasDotDot(p) }

// dotDot finds a .. that climbs a directory wherever a path can start or end in a word: after =,
// glued to an option (-C../x), or in a :- or ,-list. ./... (every Go package) is not one.
var dotDot = regexp.MustCompile(`(^|[^.])\.\.($|[/:,])`)

func hasDotDot(p string) bool { return dotDot.MatchString(p) }

func repoPath(t token) bool {
	return !t.dollar && !strings.HasPrefix(t.text, "/") && plainPath(t.text)
}

// cdCheck lets the working directory only go deeper into the checkout, so that a later command,
// even in another Bash call, still runs in it.
func cdCheck(rest []token) string {
	if len(rest) == 1 && repoPath(rest[0]) && !strings.HasPrefix(rest[0].text, "-") && !strings.HasPrefix(rest[0].text, "+") {
		return ""
	}
	return "cd may only go deeper into the checkout (cd apps/mac) in a read-only session; use git -C, go -C or --package-path for other places"
}

// codeArgs judges the arguments of a test, build or script with codeArg. With output set (go
// build), a -o target may instead be /dev/null or a file in temp.
func (o Options) codeArgs(words []token, output bool) string {
	for i := 0; i < len(words); i++ {
		w := words[i]
		if output {
			flag := singleDash(w.text)
			if flag == "-o" && i+1 < len(words) {
				if reason := o.buildOutput(words[i+1]); reason != "" {
					return reason
				}
				i++
				continue
			}
			if target, ok := strings.CutPrefix(flag, "-o="); ok {
				if reason := o.buildOutput(token{text: target, dollar: w.dollar}); reason != "" {
					return reason
				}
				continue
			}
		}
		if reason := o.codeArg(w); reason != "" {
			return reason
		}
	}
	return ""
}

// codeArg refuses an argument that could point a test, build or script at code outside the
// checkout.
func (o Options) codeArg(w token) string {
	if w.dollar {
		return fmt.Sprintf("%s is an expansion; tests, builds and scripts in a read-only session take only plain arguments", w.text)
	}
	if hasDotDot(w.text) {
		return fmt.Sprintf("%s climbs out of the checkout with ..; tests, builds and scripts in a read-only session run only code in the checkout", w.text)
	}
	for _, p := range absolutePaths(w.text) {
		if p != "/dev/null" && !o.inCodeRoot(p) {
			return fmt.Sprintf("%s: absolute paths to code must be inside Guild's worktrees in a read-only session", w.text)
		}
	}
	return ""
}

// gluedOption matches a short option with a path glued to it (-C/x).
var gluedOption = regexp.MustCompile(`^-[A-Za-z0-9]+/`)

// absolutePaths returns the absolute paths an argument can name: the word itself, the value after
// its first =, the value glued to a short option, or what follows any character a plain path
// does not have, each split at , and :.
func absolutePaths(text string) []string {
	starts := []string{text}
	if _, value, ok := strings.Cut(text, "="); ok {
		starts = append(starts, value)
	}
	if gluedOption.MatchString(text) {
		starts = append(starts, text[strings.IndexByte(text, '/'):])
	}
	for i := 1; i < len(text); i++ {
		if text[i] == '/' && !plainPathChars.MatchString(text[i-1:i]) {
			starts = append(starts, text[i:]) // after a quote or brace, as in a JSON config
		}
	}
	var paths []string
	for _, start := range starts {
		for _, item := range strings.Split(start, ",") {
			for i, p := range strings.Split(item, ":") {
				// After a :, // starts the host of a URL (http://localhost), not a path.
				if strings.HasPrefix(p, "/") && (i == 0 || !strings.HasPrefix(p, "//")) {
					paths = append(paths, p)
				}
			}
		}
	}
	return paths
}

func (o Options) buildOutput(target token) string {
	if target.text == "/dev/null" || o.inTemp(target) {
		return ""
	}
	return "go build -o writes a file; use -o /dev/null, -o $TMPDIR/..., or no -o"
}
