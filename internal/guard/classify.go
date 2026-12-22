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
	"slices"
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
	// ExtraEnv are more variable names a command may be given in front of it, with env or with
	// export, besides the built-in safe ones (CI, LANG, DEVELOPER_DIR, ...).
	ExtraEnv []string
	// TempDir is the session's temp directory ($TMPDIR). Output may be redirected to a file under
	// it, written $TMPDIR/..., ${TMPDIR}/... or as an absolute path. When it is empty, or not an
	// absolute directory below the root, nothing counts as temp.
	TempDir string
	// CodeRoots are the absolute folders (Guild's worktrees) a test, build or script may be given an
	// absolute path into. Any other absolute path to code is refused; relative paths stay in the
	// checkout, which cd cannot leave.
	CodeRoots []string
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
	toks, subs, err := tokenize(command)
	if err != nil && o.Verify {
		return verifyUnparsed(command)
	}
	if err != nil {
		return fmt.Sprintf("%v: it is not allowed in a read-only session", err)
	}
	for _, body := range subs {
		if reason := o.check(body, depth+1); reason != "" {
			return reason
		}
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
			if reason := o.redirect(t.text, toks[i+1]); reason != "" && !o.Verify {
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

// redirect judges one redirection. Reading, here-documents and duplicating a file descriptor are
// fine; writing anywhere but /dev/null or the session's temp directory is not.
func (o Options) redirect(op string, target token) string {
	op = strings.TrimLeft(op, "0123456789")
	switch op {
	case "<", "<<", "<<-", "<<<":
		return ""
	case ">&", "<&":
		if target.text == "-" || isDigits(target.text) || target.text == "/dev/null" {
			return ""
		}
	case ">", ">>", "&>", "&>>", ">|":
		if target.text == "/dev/null" || o.inTemp(target) {
			return ""
		}
	case "<>":
		return "read-write redirections are not allowed in a read-only session"
	}
	return "redirecting output to a file is not allowed in a read-only session; write scratch files to $TMPDIR/..."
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

var (
	assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=`)
	envName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// loopVar is the variable a for loop may set: lower case, or one letter, so it cannot be one of
	// the upper-case variables (PATH, IFS, ...) that change what a later command runs.
	loopVar = regexp.MustCompile(`^([a-z_][a-z0-9_]*|[A-Za-z])$`)
)

// zshTied are the lower-case names zsh ties to PATH-like settings or the positional parameters.
var zshTied = map[string]bool{"path": true, "cdpath": true, "fpath": true, "manpath": true, "module_path": true,
	"mailpath": true, "argv": true, "histchars": true}

// safeEnv are the variables a command may be given in front of it (`CI=1 go test ./...`).
// Anything else (PATH, LD_*, GIT_*, GOFLAGS, NODE_OPTIONS, ...) can change what runs.
var safeEnv = map[string]bool{
	"CI": true, "NO_COLOR": true, "FORCE_COLOR": true, "TERM": true, "LANG": true, "LC_ALL": true,
	"TZ": true, "GOOS": true, "GOARCH": true, "CGO_ENABLED": true, "GOMAXPROCS": true,
	"RUST_BACKTRACE": true, "RUST_LOG": true, "NODE_ENV": true, "PYTHONDONTWRITEBYTECODE": true,
	"DEVELOPER_DIR": true,
}

// assignable judges `NAME` or `NAME=value` set for the commands that follow (in front of them, with
// env or with export).
func (o Options) assignable(w token) string {
	name, value, _ := strings.Cut(w.text, "=")
	// TMPDIR decides where redirects may write, so no setting makes it assignable.
	if name == "TMPDIR" || (!safeEnv[name] && !contains(o.ExtraEnv, name)) {
		return fmt.Sprintf("setting %s is not allowed in a read-only session (the owner can allow it with the readonly_allow_env setting)", name)
	}
	if w.dollar {
		return fmt.Sprintf("setting %s from an expansion is not allowed in a read-only session", name)
	}
	if hasDotDot(value) || slices.ContainsFunc(strings.Split(value, ":"), o.underTemp) {
		return fmt.Sprintf("setting %s to a path with .. or in the temp directory is not allowed in a read-only session", name)
	}
	return ""
}

// systemDirs are where a command may be named by path and still count as the tool of that name.
var systemDirs = []string{"/bin/", "/usr/bin/", "/usr/local/bin/", "/opt/homebrew/bin/", "/sbin/", "/usr/sbin/"}

// openingWords start or continue a compound command; what follows them is the command that runs.
var openingWords = map[string]bool{"!": true, "{": true, "if": true, "then": true, "elif": true, "else": true,
	"while": true, "until": true, "do": true}

// testClosers are the words that must end a test: zsh runs what follows them (if [[ -n x ]] cmd).
var testClosers = map[string]string{"[": "]", "[[": "]]"}

// simple judges one simple command: its words with the redirections already removed.
func (o Options) simple(words []token, depth int) string {
	for len(words) > 0 && openingWords[words[0].text] && !words[0].dollar {
		words = words[1:]
	}
	for len(words) > 0 && words[len(words)-1].text == "}" && !words[len(words)-1].quoted {
		words = words[:len(words)-1]
	}
	if len(words) == 0 || (len(words) == 1 && (words[0].text == "fi" || words[0].text == "done")) {
		return "" // only compound-command syntax: nothing runs
	}
	if reason := blockSyntax(words); reason != "" {
		return reason
	}
	if words[0].text == "for" && !words[0].dollar {
		return forLoop(words[1:])
	}
	for len(words) > 0 && assignment.MatchString(words[0].text) {
		if !o.Verify {
			if reason := o.assignable(words[0]); reason != "" {
				return reason
			}
		}
		words = words[1:]
	}
	if len(words) == 0 {
		return ""
	}
	return o.command(words, depth)
}

// blockSyntax refuses the zsh forms that run a block from inside what looks like one command: a {
// or } word in its middle ({ ls } always { cmd }, while [[ ... ]] { cmd }) and words after the
// closer of a test (if [[ -n x ]] cmd).
func blockSyntax(words []token) string {
	for _, w := range words {
		if (w.text == "{" || w.text == "}") && !w.dollar && !w.quoted {
			return "a { or } inside a command starts a block zsh would run; put each command on its own"
		}
	}
	closer, ok := testClosers[words[0].text]
	if !ok {
		return ""
	}
	last := len(words) - 1
	if last == 0 || words[last].text != closer || slices.ContainsFunc(words[1:last], func(w token) bool { return w.text == closer }) {
		return fmt.Sprintf("a %s test must end with %s and have nothing after it", words[0].text, closer)
	}
	return ""
}

// forLoop judges the head of `for NAME in WORDS`, which runs nothing: its words were checked with
// the command line.
func forLoop(words []token) string {
	if len(words) == 0 || words[0].dollar || !loopVar.MatchString(words[0].text) || zshTied[words[0].text] {
		return "a for loop in a read-only session needs a lower-case variable name (for f in ...)"
	}
	if len(words) > 1 && words[1].text != "in" {
		return "only for NAME in WORDS loops can be checked"
	}
	return ""
}

// command judges a command whose first word is the program.
func (o Options) command(words []token, depth int) string {
	if words[0].dollar {
		return "a command built from a variable cannot be checked"
	}
	args := texts(words)
	for _, a := range args {
		if mentionsDaemon(a) {
			return "the guild daemon socket and CLI are off limits in a read-only session"
		}
	}
	name := programName(args[0])
	if path.Base(name) == "guild" {
		return "the guild daemon socket and CLI are off limits in a read-only session"
	}
	rest := words[1:]
	if !o.Verify && o.extraRunner(append([]string{name}, args[1:]...)) {
		return ""
	}
	switch name {
	case "time", "command", "builtin":
		return o.wrapped(rest, depth, "-p", "-v", "-V", "-l", "-h")
	case "nice":
		if len(rest) >= 2 && rest[0].text == "-n" {
			rest = rest[2:]
		}
		return o.wrapped(rest, depth)
	case "timeout":
		return o.timeout(rest, depth)
	case "xargs":
		return o.xargs(rest, depth)
	case "eval":
		return o.check(strings.Join(args[1:], " "), depth+1)
	case "git":
		return gitCheck(args[1:])
	case "gh":
		return ghCheck(args[1:])
	}
	if o.Verify {
		return o.verifyCommand(name, rest, depth)
	}
	return o.strictCommand(name, rest, depth)
}

func programName(word string) string {
	for _, d := range systemDirs {
		if name, ok := strings.CutPrefix(word, d); ok {
			return name
		}
	}
	return word
}

// strictCommand judges, in a read-only session, a command the wrappers, git and gh did not take.
func (o Options) strictCommand(name string, rest []token, depth int) string {
	switch name {
	case "env":
		return o.env(rest, depth)
	case "export":
		return o.export(rest)
	case "sh", "bash", "zsh", "dash":
		return o.shell(rest, depth)
	case "cd":
		return cdCheck(rest)
	}
	if strings.HasPrefix(name, "./") {
		if !repoPath(token{text: name}) {
			return "a script may only be run from inside the repository, by a relative path without .."
		}
		if tool, ok := toolWrappers[path.Base(name)]; ok {
			return o.wrappedTool(name, tool, rest)
		}
		return o.codeArgs(rest, false)
	}
	if reason, ok := deniedWriters[name]; ok {
		return reason
	}
	if check, ok := readTools[name]; ok {
		if check == nil {
			return ""
		}
		return check(texts(rest))
	}
	if reason, ok := o.runnerCheck(name, rest); ok {
		return reason
	}
	return fmt.Sprintf("%q is not a recognised read-only, test, build or diagnostic command (the owner can allow it with the readonly_allow_commands setting)", name)
}

// toolWrappers are the repository scripts that run a build tool (./mvnw runs mvn), judged as that
// tool.
var toolWrappers = map[string]string{"mvnw": "mvn"}

func (o Options) wrappedTool(name, tool string, rest []token) string {
	if reason, ok := o.runnerCheck(tool, rest); ok {
		return reason
	}
	return fmt.Sprintf("%s runs %s, and this is not an allowed %s test, build or diagnostic run", name, tool, tool)
}

func (o Options) extraRunner(args []string) bool {
	for _, extra := range o.ExtraRunners {
		if p := strings.Fields(extra); len(p) > 0 && hasPrefix(args, p) {
			return true
		}
	}
	return false
}

// mentionsDaemon spots the daemon socket and the environment variable that names it.
func mentionsDaemon(a string) bool {
	l := strings.ToLower(a)
	return strings.Contains(l, "guild.sock") || strings.Contains(l, "guild_sock") ||
		strings.HasSuffix(l, ".sock") || a == "--unix-socket" || strings.HasPrefix(a, "--unix-socket=")
}

// wrapped judges a command run by a wrapper such as `time`, after the wrapper's own flags.
func (o Options) wrapped(rest []token, depth int, flags ...string) string {
	for len(rest) > 0 && contains(flags, rest[0].text) {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return ""
	}
	return o.command(rest, depth+1)
}

func (o Options) timeout(rest []token, depth int) string {
	for len(rest) > 0 && strings.HasPrefix(rest[0].text, "-") {
		switch rest[0].text {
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
	return o.command(rest[1:], depth+1)
}

func (o Options) env(rest []token, depth int) string {
	for len(rest) > 0 {
		a := rest[0]
		if a.text == "-i" || a.text == "-0" {
			rest = rest[1:]
			continue
		}
		if assignment.MatchString(a.text) {
			if reason := o.assignable(a); reason != "" {
				return reason
			}
			rest = rest[1:]
			continue
		}
		break
	}
	if len(rest) == 0 {
		return "" // env alone only prints the environment
	}
	if strings.HasPrefix(rest[0].text, "-") {
		return "env options are not allowed in a read-only session"
	}
	return o.command(rest, depth+1)
}

// export judges `export NAME[=value]...`: allowed when every name may be set.
func (o Options) export(rest []token) string {
	for _, a := range rest {
		name, _, isAssignment := strings.Cut(a.text, "=")
		if (a.dollar && !isAssignment) || !envName.MatchString(name) {
			return "export may only set variables by name (export NAME=value) in a read-only session"
		}
		if reason := o.assignable(a); reason != "" {
			return reason
		}
	}
	return ""
}

// xargsValueLetters are the xargs options that take a value, glued to them or in the next word.
const xargsValueLetters = "nPILdEsJRS"

// xargsReplaceLetters put each input line in place of a word of the command instead of after its
// last word; -i is GNU's, with an optional glued value.
const xargsReplaceLetters = "IJRi"

func (o Options) xargs(rest []token, depth int) string {
	cmd, replace := xargsCommand(rest)
	if len(cmd) == 0 {
		return "xargs without a command runs echo; name the command"
	}
	if !o.Verify && !xargsMayRun(cmd, replace) {
		return "xargs may only run plain readers (cat, grep, wc) or, without -I or -J, git log ... -- in a read-only session; run tests, builds and scripts directly"
	}
	return o.command(cmd, depth+1)
}

// xargsCommand returns the command xargs runs, after its options, and whether an option puts the
// input lines in place of a word of it.
func xargsCommand(rest []token) (cmd []token, replace bool) {
	for len(rest) > 0 && (isShort(rest[0].text) || strings.HasPrefix(rest[0].text, "--")) {
		a := rest[0].text
		rest = rest[1:]
		switch {
		case a == "--":
			return rest, replace
		case strings.HasPrefix(a, "--"):
			replace = replace || abbreviates(a, "replace")
		default:
			letters, glued := shortLetters(a, xargsValueLetters+"i")
			replace = replace || strings.ContainsAny(letters, xargsReplaceLetters)
			if last := letters[len(letters)-1:]; !glued && strings.Contains(xargsValueLetters, last) && len(rest) > 0 {
				rest = rest[1:]
			}
		}
	}
	return rest, replace
}

// xargsMayRun reports whether xargs may hand its input to the command in rest: only a tool that
// reads with any arguments, or a read-only git subcommand ending in -- with the input appended
// after it, so the input stays paths.
func xargsMayRun(rest []token, replace bool) bool {
	name := programName(rest[0].text)
	if check, ok := readTools[name]; ok {
		return check == nil
	}
	args := texts(rest[1:])
	return !replace && name == "git" && len(args) >= 2 && gitReadOnly[args[0]] && args[len(args)-1] == "--"
}

// shellLongFlags are the long shell options a script may be run with.
var shellLongFlags = []string{"--norc", "--noprofile", "--posix"}

const shellNoScript = "a shell reading its input cannot be checked; give the command with -c or run a script in the repository, or the owner can allow it with the readonly_allow_commands setting"

// shell judges `sh -c "..."` (allowed when the inner command is) and `sh [flags] SCRIPT [args]`
// (allowed when SCRIPT is in the repository). A shell reading its input cannot be checked.
func (o Options) shell(rest []token, depth int) string {
	for i := 0; i < len(rest); i++ {
		a := rest[i].text
		switch {
		case a == "--" || a == "-":
			return o.shellScript(rest[i+1:])
		case !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "+"):
			return o.shellScript(rest[i:])
		case strings.HasPrefix(a, "--"):
			if !contains(shellLongFlags, a) {
				return fmt.Sprintf("the shell option %s is not allowed in a read-only session", a)
			}
		case strings.ContainsAny(a[1:], "si"):
			return shellNoScript
		case strings.Contains(a[1:], "c"):
			if i+1 >= len(rest) {
				return "a shell with -c and no command"
			}
			return o.check(rest[i+1].text, depth+1)
		case strings.ContainsAny(a[1:], "oO"):
			i++ // the option's name
		}
	}
	return shellNoScript
}

func (o Options) shellScript(rest []token) string {
	if len(rest) == 0 {
		return shellNoScript
	}
	if !repoPath(rest[0]) {
		return "a shell may only run a script inside the repository, named by a relative path without .."
	}
	return o.codeArgs(rest[1:], false)
}

func texts(words []token) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = w.text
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
		if isShort(a) && strings.ContainsAny(a[1:], letters) {
			return true
		}
	}
	return false
}

// hasLong reports whether any argument before a "--" is one of the long options names, in any
// abbreviation, as getopt_long and git accept them.
func hasLong(args []string, names ...string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if abbreviates(a, names...) {
			return true
		}
	}
	return false
}

// abbreviates reports whether a is --NAME or --NAME=value for one of options or any prefix of it:
// git and getopt_long expand even --o to --output.
func abbreviates(a string, options ...string) bool {
	name, _, _ := strings.Cut(strings.TrimPrefix(a, "--"), "=")
	if !strings.HasPrefix(a, "--") || name == "" {
		return false
	}
	for _, opt := range options {
		if strings.HasPrefix(opt, name) {
			return true
		}
	}
	return false
}

func isShort(a string) bool { return len(a) > 1 && a[0] == '-' && a[1] != '-' }

// shortLetters returns the option letters of a short-option cluster such as -tn1: each letter up to
// and including the first one in valued, whose value is the rest of the word. glued reports whether
// that value is there; when it is not, the value is the next word.
func shortLetters(a, valued string) (letters string, glued bool) {
	for i := 1; i < len(a); i++ {
		if strings.IndexByte(valued, a[i]) >= 0 {
			return a[1 : i+1], i+1 < len(a)
		}
	}
	return a[1:], false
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
