package guard

import (
	"fmt"
	"strings"
)

// Verify mode is the guard of a reviewer: a session that must not change the code under review
// but has to check it end to end, so it runs the tests, the builds, scripts, `go run` and preview
// environments. The OS sandbox is what keeps its writes inside its scratch checkout, temp and the
// build caches, and git's directories unwritable. The classifier only refuses what the sandbox
// alone does not stop or what would make a refusal unclear: git and gh commands that change
// history, branches or a remote, the guild CLI and daemon socket, privilege changes, and the
// programs that launch something outside the sandbox (open, osascript, launchctl) or reach
// another machine (ssh, scp, sftp).

// verifyDenied are the programs refused in verify mode, with the reason.
var verifyDenied = func() map[string]string {
	m := map[string]string{}
	for _, c := range []string{"sudo", "su", "doas"} {
		m[c] = fmt.Sprintf("%s is not allowed for a reviewer", c)
	}
	for _, c := range []string{"open", "osascript", "launchctl"} {
		m[c] = fmt.Sprintf("%s starts programs outside the reviewer's sandbox", c)
	}
	for _, c := range []string{"ssh", "scp", "sftp", "ftp"} {
		m[c] = fmt.Sprintf("%s reaches another machine, which a reviewer must not", c)
	}
	return m
}()

// verifyWatched are the words that make a command the classifier cannot parse (a command or
// process substitution) worth refusing: what is refused on its own must not slip through hidden.
var verifyWatched = []string{"git", "gh", "guild"}

// verifyCommand judges one command in verify mode: name is the program, rest its arguments.
func (o Options) verifyCommand(name string, rest []string, depth int) string {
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
		return o.verifyEnv(rest, depth)
	case "xargs":
		return o.xargs(rest, depth)
	case "sh", "bash", "zsh", "dash":
		for i, a := range rest {
			if a == "-c" && i+1 < len(rest) {
				return o.check(rest[i+1], depth+1)
			}
		}
		return "" // a script: the sandbox bounds what it can do
	case "eval":
		return o.check(strings.Join(rest, " "), depth+1)
	case "git":
		return gitCheck(rest)
	case "gh":
		return ghCheck(rest)
	}
	if reason, ok := verifyDenied[name]; ok {
		return reason
	}
	return ""
}

// verifyEnv judges `env [options] [VAR=value...] command`: any variable may be set.
func (o Options) verifyEnv(rest []string, depth int) string {
	for len(rest) > 0 {
		a := rest[0]
		switch {
		case a == "-u" || a == "-C" || a == "-P" || a == "--unset" || a == "--chdir":
			if len(rest) < 2 {
				return ""
			}
			rest = rest[2:]
		case a == "-S" || a == "--split-string":
			if len(rest) < 2 {
				return "env -S needs a command"
			}
			return o.check(strings.Join(rest[1:], " "), depth+1)
		case strings.HasPrefix(a, "-"):
			rest = rest[1:]
		case assignment.MatchString(a):
			rest = rest[1:]
		default:
			return o.command(toTokens(rest), depth+1)
		}
	}
	return "" // env alone only prints the environment
}

// verifyUnparsed judges a command the tokenizer could not take apart (a command or process
// substitution). The sandbox bounds what it can write; it is refused only when it names a
// program the reviewer may run only in plain view.
func verifyUnparsed(command string) string {
	if mentionsDaemon(command) {
		return "the guild daemon socket and CLI are off limits for a reviewer"
	}
	words := strings.FieldsFunc(command, func(r rune) bool {
		return !(r == '-' || r == '_' || r == '.' || r == '/' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'))
	})
	for _, w := range words {
		base := w[strings.LastIndex(w, "/")+1:]
		if contains(verifyWatched, base) {
			return fmt.Sprintf("%s inside a command or process substitution cannot be checked; run it as a command of its own", base)
		}
		if _, ok := verifyDenied[base]; ok {
			return verifyDenied[base]
		}
	}
	return ""
}

// ghRead are the gh commands that only read.
var ghRead = map[string][]string{
	"pr":    {"view", "diff", "checks", "list", "status"},
	"run":   {"view", "list", "watch"},
	"issue": {"view", "list", "status"},
	"repo":  {"view"},
	"auth":  {"status"},
}

// ghCheck allows the gh commands that only read.
func ghCheck(args []string) string {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		return ""
	}
	if len(args) >= 2 && contains(ghRead[args[0]], args[1]) {
		return ""
	}
	return fmt.Sprintf("gh %s changes something on GitHub, which a reviewer must not; only gh commands that read (pr view, pr diff, pr checks, run view, ...) are allowed", strings.Join(firstN(args, 2), " "))
}

func firstN(s []string, n int) []string {
	if len(s) < n {
		return s
	}
	return s[:n]
}
