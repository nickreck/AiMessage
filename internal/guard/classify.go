// Package guard decides whether a shell command is safe to run in a read-only session: a read, a
// search, a test, a build or a diagnostic, and nothing that writes to the repository, changes git
// history, reaches the guild daemon or hides another command from the analysis. It is the
// classifier behind `guild hook guard-readonly`. It fails closed: a command it cannot parse
// or does not recognise is denied.
package guard

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Decision is the verdict on one command.
type Decision struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason,omitempty"`
}

// Options tunes the classifier.
type Options struct {
	// ExtraRunners are more commands to allow, each a command prefix such as "make lint" or
	// "./scripts/ci" (words separated by spaces). They are allowed with any further arguments.
	ExtraRunners []string
	// Verify is the reviewer's mode: anything may run except what changes git history, branches
	// or a remote, reaches the guild daemon, or starts something outside the sandbox. The OS
	// sandbox bounds what it can write. See verify.go.
	Verify bool
}

// Classify judges command with the default rules.
func Classify(command string) Decision { return Options{}.Classify(command) }

// Classify judges command: Allow when every command in it is a read, a test, a build or a diagnostic.
func (o Options) Classify(command string) Decision {
	if reason := o.check(command, 0); reason != "" {
		return Decision{Reason: reason}
	}
	return Decision{Allow: true}
}

const maxDepth = 4

// check returns why command is refused, or "" when it is allowed.
func (o Options) check(command string, depth int) string {
	if depth > maxDepth {
		return "commands nested too deeply to check"
	}
	if strings.TrimSpace(command) == "" {
		return "empty command"
	}
	toks, err := tokenize(command)
	if err != nil && o.Verify {
		return verifyUnparsed(command)
	}
	if err != nil {
		return fmt.Sprintf("%v: it is not allowed in a read-only session", err)
	}
	var cmd []token
	checked := 0
	finish := func() string {
		if len(cmd) == 0 {
			return ""
		}
		checked++
		reason := o.simple(cmd, depth)
		cmd = cmd[:0]
		return reason
	}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.kind {
		case tokSep:
			if reason := finish(); reason != "" {
				return reason
			}
		case tokRedir:
			if i+1 >= len(toks) || toks[i+1].kind != tokWord {
				return "a redirection with no target"
			}
			if reason := redirect(t.text, toks[i+1]); reason != "" && !o.Verify {
				return reason
			}
			i++ // the target is not a command word
		default:
			cmd = append(cmd, t)
		}
	}
	if reason := finish(); reason != "" {
		return reason
	}
	if checked == 0 {
		return "no command to run"
	}
	return ""
}

// redirect judges one redirection. Reading from a file and duplicating a file descriptor are fine;
// writing anywhere but /dev/null is not.
func redirect(op string, target token) string {
	op = strings.TrimLeft(op, "0123456789")
	switch op {
	case "<":
		return ""
	case ">&", "<&":
		if target.text == "-" || isDigits(target.text) || target.text == "/dev/null" {
			return ""
		}
	case ">", ">>", "&>", "&>>", ">|":
		if target.text == "/dev/null" {
			return ""
		}
	case "<<", "<<<", "<>":
		return "here-documents and read-write redirections are not allowed in a read-only session"
	}
	return "redirecting output to a file is not allowed in a read-only session"
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

var assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=`)

// safeEnv are the variables a command may be given in front of it (`CI=1 go test ./...`).
// Anything else (PATH, LD_*, GIT_*, GOFLAGS, NODE_OPTIONS, ...) can change what runs.
var safeEnv = map[string]bool{
	"CI": true, "NO_COLOR": true, "FORCE_COLOR": true, "TERM": true, "LANG": true, "LC_ALL": true,
	"TZ": true, "GOOS": true, "GOARCH": true, "CGO_ENABLED": true, "GOMAXPROCS": true,
	"RUST_BACKTRACE": true, "RUST_LOG": true, "NODE_ENV": true, "PYTHONDONTWRITEBYTECODE": true,
}

// systemDirs are where a command may be named by path and still count as the tool of that name.
var systemDirs = []string{"/bin/", "/usr/bin/", "/usr/local/bin/", "/opt/homebrew/bin/", "/sbin/", "/usr/sbin/"}

// simple judges one simple command: its words with the redirections already removed.
func (o Options) simple(words []token, depth int) string {
	// Group syntax and negation do not change what runs.
	for len(words) > 0 && (words[0].text == "!" || words[0].text == "{") && !words[0].dollar {
		words = words[1:]
	}
	for len(words) > 0 && words[len(words)-1].text == "}" {
		words = words[:len(words)-1]
	}
	if len(words) == 0 {
		return "" // only group syntax: nothing runs
	}
	// Leading VAR=value words.
	for len(words) > 0 {
		m := assignment.FindStringSubmatch(words[0].text)
		if m == nil {
			break
		}
		if !o.Verify && (!safeEnv[m[1]] || words[0].dollar) {
			return fmt.Sprintf("setting %s in front of a command is not allowed in a read-only session", m[1])
		}
		words = words[1:]
	}
	if len(words) == 0 {
		if o.Verify {
			return ""
		}
		return "a bare variable assignment is not allowed in a read-only session"
	}
	return o.command(words, depth)
}

// command judges a command whose first word is the program.
func (o Options) command(words []token, depth int) string {
	args := make([]string, len(words))
	for i, w := range words {
		args[i] = w.text
	}
	if words[0].dollar {
		return "a command built from a variable cannot be checked"
	}
	for _, a := range args {
		if mentionsDaemon(a) {
			return "the guild daemon socket and CLI are off limits in a read-only session"
		}
	}
	name := args[0]
	for _, d := range systemDirs {
		if strings.HasPrefix(name, d) {
			name = strings.TrimPrefix(name, d)
			break
		}
	}
	if path.Base(name) == "guild" {
		return "the guild daemon socket and CLI are off limits in a read-only session"
	}
	rest := args[1:]
	if o.Verify {
		return o.verifyCommand(name, rest, depth)
	}
	for _, extra := range o.ExtraRunners {
		if p := strings.Fields(extra); len(p) > 0 && hasPrefix(append([]string{name}, rest...), p) {
			return ""
		}
	}
	switch name {
	case "time", "command", "builtin":
		return o.wrapped(rest, depth, "-p", "-v", "-V", "-l", "-h")
	case "nice":
		if len(rest) >= 2 && rest[0] == "-n" {
			rest = rest[2:]
		}
		return o.wrapped(rest, depth)
	case "timeout":
		return o.timeout(rest, depth)
	case "env":
		return o.env(rest, depth)
	case "xargs":
		return o.xargs(rest, depth)
	case "sh", "bash", "zsh", "dash":
		return o.shell(rest, depth)
	case "eval":
		return o.check(strings.Join(rest, " "), depth+1)
	case "git":
		return gitCheck(rest)
	}
	if reason, ok := deniedWriters[name]; ok {
		return reason
	}
	if check, ok := readTools[name]; ok {
		if check == nil {
			return ""
		}
		return check(rest)
	}
	if reason, ok := runnerCheck(name, rest); ok {
		return reason
	}
	return fmt.Sprintf("%q is not a recognised read-only, test, build or diagnostic command (the owner can allow it with the readonly_allow_commands setting)", name)
}

// mentionsDaemon spots the daemon socket and the environment variable that names it.
func mentionsDaemon(a string) bool {
	l := strings.ToLower(a)
	return strings.Contains(l, "guild.sock") || strings.Contains(l, "guild_sock") ||
		strings.HasSuffix(l, ".sock") || a == "--unix-socket" || strings.HasPrefix(a, "--unix-socket=")
}

// wrapped judges a command run by a wrapper such as `time`, after the wrapper's own flags.
func (o Options) wrapped(rest []string, depth int, flags ...string) string {
	for len(rest) > 0 && contains(flags, rest[0]) {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return ""
	}
	return o.command(toTokens(rest), depth+1)
}

func (o Options) timeout(rest []string, depth int) string {
	for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
		switch rest[0] {
		case "-k", "-s", "--kill-after", "--signal":
			if len(rest) < 2 {
				return "timeout needs a duration and a command"
			}
			rest = rest[2:]
		default:
			rest = rest[1:]
		}
	}
	if len(rest) < 2 {
		return "timeout needs a duration and a command"
	}
	return o.command(toTokens(rest[1:]), depth+1)
}

func (o Options) env(rest []string, depth int) string {
	for len(rest) > 0 {
		a := rest[0]
		if a == "-i" || a == "-0" {
			rest = rest[1:]
			continue
		}
		if m := assignment.FindStringSubmatch(a); m != nil {
			if !safeEnv[m[1]] {
				return fmt.Sprintf("setting %s is not allowed in a read-only session", m[1])
			}
			rest = rest[1:]
			continue
		}
		break
	}
	if len(rest) == 0 {
		return "" // env alone only prints the environment
	}
	if strings.HasPrefix(rest[0], "-") {
		return "env options are not allowed in a read-only session"
	}
	return o.command(toTokens(rest), depth+1)
}

// xargsValueFlags are the xargs options that take a value in the next word.
var xargsValueFlags = []string{"-n", "-P", "-I", "-L", "-d", "-E", "-s", "-J"}

func (o Options) xargs(rest []string, depth int) string {
	for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
		if contains(xargsValueFlags, rest[0]) && len(rest) >= 2 {
			rest = rest[2:]
			continue
		}
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return "xargs without a command runs echo; name the command"
	}
	return o.command(toTokens(rest), depth+1)
}

// shell judges `sh -c "..."`: allowed when the inner command is. A shell reading a script or its
// input cannot be checked.
func (o Options) shell(rest []string, depth int) string {
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "-c" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "c") && !strings.ContainsAny(a, "ilsr")) {
			if i+1 >= len(rest) {
				return "a shell with -c and no command"
			}
			return o.check(rest[i+1], depth+1)
		}
		if !strings.HasPrefix(a, "-") {
			break
		}
	}
	return "a shell running a script or its input cannot be checked; give the command directly, or the owner can allow it with the readonly_allow_commands setting"
}

func toTokens(words []string) []token {
	out := make([]token, len(words))
	for i, w := range words {
		out[i] = token{kind: tokWord, text: w, dollar: strings.Contains(w, "$")}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// hasPrefix reports whether words begins with prefix.
func hasPrefix(words, prefix []string) bool {
	if len(words) < len(prefix) {
		return false
	}
	for i, p := range prefix {
		if words[i] != p {
			return false
		}
	}
	return true
}

// hasFlag reports whether any argument is one of flags, or one of them with =value, before a "--".
func hasFlag(args []string, flags ...string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		for _, f := range flags {
			if a == f || strings.HasPrefix(a, f+"=") {
				return true
			}
		}
	}
	return false
}

// hasShort reports whether a short-option cluster such as -ro contains the letter.
func hasShort(args []string, letters string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.ContainsAny(a[1:], letters) {
			return true
		}
	}
	return false
}

// positionals counts the arguments that are not options.
func positionals(args []string) int {
	n := 0
	for _, a := range args {
		if !strings.HasPrefix(a, "-") || a == "-" {
			n++
		}
	}
	return n
}
