package guard

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// The session's temp directory is the one place a read-only session can write (redirects and
// go build -o). Writing there is allowed; pointing anything that runs code at it is not, nor at
// anything else outside the checkout an argument could reach through .. or an expansion.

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
			return plainPath(rest)
		}
	}
	for _, dir := range dirs {
		if rest, ok := strings.CutPrefix(target.text, dir+"/"); ok && !target.dollar && plainPath(rest) {
			return true
		}
	}
	return false
}

func (o Options) underTemp(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	p = path.Clean(p)
	for _, dir := range o.tempDirs() {
		if p == dir || strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// plainPathChars are the characters of a path that no shell expands.
var plainPathChars = regexp.MustCompile(`^[A-Za-z0-9._+@%,=:/-]+$`)

func plainPath(p string) bool { return plainPathChars.MatchString(p) && !hasDotDot(p) }

// hasDotDot also splits on : so a PATH-like list counts.
func hasDotDot(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == ':' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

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

// codeArg refuses an argument (or the value of an option=value) that could point a test, build or
// script at code outside the checkout: an expansion, a .. segment, or the temp directory.
func (o Options) codeArg(w token) string {
	if w.dollar {
		return fmt.Sprintf("%s is an expansion; tests, builds and scripts in a read-only session take only plain arguments", w.text)
	}
	values := []string{w.text}
	if _, value, ok := strings.Cut(w.text, "="); ok {
		values = append(values, value)
	}
	for _, v := range values {
		if hasDotDot(v) || o.underTemp(v) {
			return fmt.Sprintf("%s points outside the checkout or into temp; tests, builds and scripts in a read-only session run only code in the checkout", w.text)
		}
	}
	return ""
}

func (o Options) buildOutput(target token) string {
	if target.text == "/dev/null" || o.inTemp(target) {
		return ""
	}
	return "go build -o writes a file; use -o /dev/null, -o $TMPDIR/..., or no -o"
}
