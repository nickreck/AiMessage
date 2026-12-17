package guard

import (
	"fmt"
	"regexp"
	"strings"
)

// deniedWriters are commands refused with a specific reason. Anything not listed anywhere is
// refused too; this only makes the message useful.
var deniedWriters = func() map[string]string {
	m := map[string]string{}
	for _, c := range []string{"rm", "rmdir", "mv", "cp", "touch", "mkdir", "chmod", "chown", "chgrp", "ln", "install",
		"dd", "truncate", "tee", "patch", "shred", "unlink", "rsync", "ditto", "split", "mktemp"} {
		m[c] = fmt.Sprintf("%s changes files, which a read-only session must not", c)
	}
	for _, c := range []string{"vi", "vim", "nvim", "nano", "emacs", "ed", "ex", "pico", "code", "subl", "open"} {
		m[c] = "editors are not available in a read-only session"
	}
	for _, c := range []string{"curl", "wget", "nc", "ncat", "scp", "sftp", "ssh", "ftp"} {
		m[c] = "network transfers and the daemon socket are not available in a read-only session"
	}
	for _, c := range []string{"brew", "pip", "pip3", "pipx", "gem", "apt", "apt-get", "yum", "dnf", "conda", "poetry", "uv", "npx"} {
		m[c] = "installing packages is not allowed in a read-only session"
	}
	for _, c := range []string{"kill", "killall", "pkill", "sudo", "su", "export", "source", ".", "exec", "nohup", "osascript", "launchctl"} {
		m[c] = fmt.Sprintf("%s is not allowed in a read-only session", c)
	}
	return m
}()

// noCheck marks a read tool that is safe with any arguments.
var noCheck func([]string) string

// readTools are the commands that only read. The function, when set, refuses the arguments that make
// the command write or run something else.
var readTools = map[string]func([]string) string{
	"ls": noCheck, "cat": noCheck, "head": noCheck, "tail": noCheck, "wc": noCheck, "nl": noCheck,
	"cut": noCheck, "tr": noCheck, "diff": noCheck, "diff3": noCheck, "cmp": noCheck, "file": noCheck, "stat": noCheck,
	"du": noCheck, "df": noCheck, "basename": noCheck, "dirname": noCheck, "realpath": noCheck, "readlink": noCheck,
	"pwd": noCheck, "echo": noCheck, "printf": noCheck, "true": noCheck, "false": noCheck, "test": noCheck, "[": noCheck,
	"which": noCheck, "type": noCheck, "whoami": noCheck, "uname": noCheck, "date": noCheck, "id": noCheck,
	"hostname": noCheck, "column": noCheck, "fold": noCheck, "rev": noCheck, "tac": noCheck, "paste": noCheck,
	"comm": noCheck, "join": noCheck, "expand": noCheck, "unexpand": noCheck, "strings": noCheck, "od": noCheck,
	"hexdump": noCheck, "md5sum": noCheck, "md5": noCheck, "shasum": noCheck, "sha1sum": noCheck, "sha256sum": noCheck,
	"cksum": noCheck, "jq": noCheck, "ps": noCheck, "pgrep": noCheck, "lsof": noCheck, "uptime": noCheck, "cd": noCheck,
	"seq": noCheck, "expr": noCheck, "nproc": noCheck, "arch": noCheck, "sw_vers": noCheck, "groups": noCheck,
	"nm": noCheck, "otool": noCheck, "size": noCheck, "printenv": noCheck, "mdfind": noCheck, "locale": noCheck,
	"grep": noCheck, "egrep": noCheck, "fgrep": noCheck, "zgrep": noCheck,
	"rg": func(a []string) string {
		if hasFlag(a, "--pre", "--pre-glob") {
			return "rg --pre runs a command on every file"
		}
		return ""
	},
	"sort": func(a []string) string {
		if hasFlag(a, "--output", "--compress-program") || hasShort(a, "o") {
			return "sort -o writes a file"
		}
		return ""
	},
	"uniq": func(a []string) string {
		if positionals(a) > 1 {
			return "uniq with an output file writes it"
		}
		return ""
	},
	"tree": func(a []string) string {
		if hasShort(a, "o") {
			return "tree -o writes a file"
		}
		return ""
	},
	"yq": func(a []string) string {
		if hasFlag(a, "--inplace") || hasShort(a, "i") {
			return "yq -i edits the file in place"
		}
		return ""
	},
	"find": findCheck,
	"awk":  awkCheck, "gawk": awkCheck, "mawk": awkCheck,
	"sed": sedCheck, "gsed": sedCheck,
	"gofmt": func(a []string) string {
		if hasShort(a, "w") {
			return "gofmt -w rewrites files; use gofmt -l or -d"
		}
		return ""
	},
	"goimports": func(a []string) string {
		if hasShort(a, "w") {
			return "goimports -w rewrites files; use -l or -d"
		}
		return ""
	},
	"python": pythonCheck, "python3": pythonCheck,
}

func findCheck(a []string) string {
	for _, x := range a {
		switch x {
		case "-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls":
			return fmt.Sprintf("find %s changes files or runs commands", x)
		}
	}
	return ""
}

func awkCheck(a []string) string {
	for _, x := range a {
		prog := strings.ReplaceAll(x, "||", "")
		if x == "-f" || strings.HasPrefix(x, "--file") || x == "-i" || strings.Contains(x, "inplace") ||
			strings.Contains(x, "system") || strings.Contains(x, "getline") ||
			strings.Contains(prog, ">") || strings.Contains(prog, "|") {
			return "this awk program could write files or run commands"
		}
	}
	return ""
}

// pythonCheck allows only the test runners: python -m pytest|unittest|mypy|pyflakes|flake8|compileall? (no).
func pythonCheck(a []string) string {
	if len(a) >= 2 && a[0] == "-m" {
		switch a[1] {
		case "pytest", "unittest", "mypy", "pyflakes", "flake8", "pylint", "pip_audit":
			return ""
		}
	}
	if len(a) == 1 && (a[0] == "--version" || a[0] == "-V") {
		return ""
	}
	return "running python code cannot be checked; python -m pytest and python -m unittest are allowed"
}

func sedCheck(a []string) string {
	var scripts []string
	haveE := false
	var plain []string
	for i := 0; i < len(a); i++ {
		x := a[i]
		switch {
		case x == "--":
			plain = append(plain, a[i+1:]...)
			i = len(a)
		case x == "-f" || strings.HasPrefix(x, "--file") || x == "--in-place" || strings.HasPrefix(x, "--in-place="):
			return "sed -f and sed -i read a script file or edit in place"
		case x == "-e" || x == "--expression":
			if i+1 >= len(a) {
				return "sed -e needs a script"
			}
			haveE = true
			scripts = append(scripts, a[i+1])
			i++
		case strings.HasPrefix(x, "--expression="):
			haveE = true
			scripts = append(scripts, strings.TrimPrefix(x, "--expression="))
		case strings.HasPrefix(x, "--"):
		case len(x) > 1 && x[0] == '-':
			if strings.ContainsAny(x[1:], "iIf") {
				return "sed -i edits files in place and sed -f reads a script file"
			}
			if strings.HasSuffix(x, "e") && i+1 < len(a) { // -ne SCRIPT
				haveE = true
				scripts = append(scripts, a[i+1])
				i++
			}
		default:
			plain = append(plain, x)
		}
	}
	if !haveE {
		if len(plain) == 0 {
			return "sed needs a script"
		}
		scripts = append(scripts, plain[0])
	}
	for _, s := range scripts {
		if !sedScriptSafe(s) {
			return "this sed script is not one of the plain print, delete and substitute forms"
		}
	}
	return ""
}

var sedSimple = "pdqQ=nNgGhHxlDP"

// sedScriptSafe accepts a sed script made only of address, then p/d/q/=/..., s///flags or y///,
// with no w, e, r, a, i, c, b or t commands.
func sedScriptSafe(s string) bool {
	r := []rune(s)
	i := 0
	skip := func() {
		for i < len(r) && (r[i] == ' ' || r[i] == '\t' || r[i] == '\n' || r[i] == ';') {
			i++
		}
	}
	// readDelimited reads up to the next unescaped delim and returns whether it found one.
	readDelimited := func(delim rune) bool {
		for i < len(r) {
			if r[i] == '\\' {
				i += 2
				continue
			}
			if r[i] == delim {
				i++
				return true
			}
			i++
		}
		return false
	}
	address := func() bool {
		if i < len(r) && (r[i] >= '0' && r[i] <= '9') {
			for i < len(r) && r[i] >= '0' && r[i] <= '9' {
				i++
			}
			return true
		}
		if i < len(r) && r[i] == '$' {
			i++
			return true
		}
		if i < len(r) && r[i] == '/' {
			i++
			if !readDelimited('/') {
				return false
			}
			if i < len(r) && (r[i] == 'I' || r[i] == 'M') {
				i++
			}
			return true
		}
		return true // no address
	}
	for {
		skip()
		if i >= len(r) {
			return true
		}
		if r[i] == '{' || r[i] == '}' {
			i++
			continue
		}
		if !address() {
			return false
		}
		if i < len(r) && r[i] == ',' {
			i++
			if !address() {
				return false
			}
		}
		for i < len(r) && r[i] == ' ' {
			i++
		}
		if i < len(r) && r[i] == '!' {
			i++
		}
		for i < len(r) && r[i] == ' ' {
			i++
		}
		if i >= len(r) {
			return false
		}
		c := r[i]
		i++
		switch {
		case c == 's' || c == 'y':
			if i >= len(r) {
				return false
			}
			delim := r[i]
			i++
			if delim == '\\' || delim == '\n' || !readDelimited(delim) || !readDelimited(delim) {
				return false
			}
			for i < len(r) && strings.ContainsRune("gpiImM0123456789", r[i]) {
				if c == 'y' {
					return false
				}
				i++
			}
			if i < len(r) && !strings.ContainsRune(" \t\n;}", r[i]) {
				return false // w, e or anything else
			}
		case strings.ContainsRune(sedSimple, c):
			if c == 'q' || c == 'Q' {
				for i < len(r) && r[i] >= '0' && r[i] <= '9' {
					i++
				}
			}
			if i < len(r) && !strings.ContainsRune(" \t\n;}", r[i]) {
				return false
			}
		default:
			return false
		}
	}
}

// ---- test, build and diagnostic runners ----

// A runner is a command prefix that is allowed, minus the arguments that make it write or run
// something else. require, when set, needs at least one of its flags.
type runner struct {
	prefix  string
	deny    []string
	require []string
}

var runners = []runner{
	{prefix: "go build", deny: []string{"-toolexec", "-overlay", "-modfile"}},
	{prefix: "go test", deny: []string{"-exec", "-toolexec", "-overlay", "-modfile"}},
	{prefix: "go vet", deny: []string{"-vettool", "-toolexec"}},
	{prefix: "go list", deny: []string{"-toolexec"}},
	{prefix: "go version"}, {prefix: "go env", deny: []string{"-w", "-u"}},
	{prefix: "go mod graph"}, {prefix: "go mod why"}, {prefix: "go mod verify"},
	{prefix: "go doc"},
	{prefix: "swift build"}, {prefix: "swift test"}, {prefix: "swift --version"}, {prefix: "swift package describe"},
	{prefix: "swift package dump-package"}, {prefix: "swift package show-dependencies"},
	{prefix: "cargo test"}, {prefix: "cargo check"}, {prefix: "cargo build"}, {prefix: "cargo clippy", deny: []string{"--fix"}},
	{prefix: "cargo metadata"}, {prefix: "cargo tree"}, {prefix: "cargo doc"}, {prefix: "cargo --version"},
	{prefix: "cargo fmt", require: []string{"--check"}}, {prefix: "rustfmt", require: []string{"--check"}},
	{prefix: "pytest"}, {prefix: "py.test"}, {prefix: "ctest"}, {prefix: "tox"},
	{prefix: "mvn test"}, {prefix: "mvn verify"}, {prefix: "mvn compile"}, {prefix: "mvn validate"},
	{prefix: "./mvnw test"}, {prefix: "./mvnw verify"}, {prefix: "./mvnw compile"},
	{prefix: "gradle test"}, {prefix: "gradle build"}, {prefix: "gradle check"}, {prefix: "gradle tasks"},
	{prefix: "./gradlew test"}, {prefix: "./gradlew build"}, {prefix: "./gradlew check"}, {prefix: "./gradlew tasks"},
	{prefix: "bundle exec rspec"}, {prefix: "rspec"}, {prefix: "rake test"}, {prefix: "rake spec"},
	{prefix: "dotnet test"}, {prefix: "dotnet build"}, {prefix: "dotnet --info"}, {prefix: "dotnet --version"},
	{prefix: "tsc", require: []string{"--noEmit"}},
	{prefix: "eslint", deny: []string{"--fix"}}, {prefix: "ruff check", deny: []string{"--fix"}},
	{prefix: "ruff format", require: []string{"--check", "--diff"}},
	{prefix: "mypy"}, {prefix: "flake8"}, {prefix: "pylint"},
	{prefix: "black", require: []string{"--check", "--diff"}},
	{prefix: "prettier", require: []string{"--check", "-c", "--list-different", "-l"}},
	{prefix: "swiftlint", deny: []string{"--fix", "autocorrect"}},
	{prefix: "golangci-lint run", deny: []string{"--fix"}}, {prefix: "staticcheck"}, {prefix: "shellcheck"},
	{prefix: "vitest run"}, {prefix: "jest"}, {prefix: "deno test"}, {prefix: "deno check"}, {prefix: "deno lint", deny: []string{"--fix"}},
	{prefix: "phpunit"}, {prefix: "flutter test"}, {prefix: "flutter analyze"}, {prefix: "dart test"}, {prefix: "dart analyze"},
	{prefix: "bazel test"}, {prefix: "bazel build"}, {prefix: "bazel query"},
}

// makeTargets are the make targets a read-only session may build.
var makeTargets = map[string]bool{"test": true, "tests": true, "check": true, "lint": true, "vet": true, "build": true,
	"all": true, "verify": true, "ci": true, "unit": true, "compile": true, "fmt-check": true, "typecheck": true}

var pkgScript = regexp.MustCompile(`^(test|lint|build|typecheck|check|tsc|vet)([:_-][A-Za-z0-9:_-]*)?$|^(format|fmt):check$`)

// runnerCheck reports whether name and rest are a known test, build or diagnostic run. ok is false
// when the command is not one; reason is then meaningless.
func runnerCheck(name string, rest []string) (reason string, ok bool) {
	all := append([]string{name}, rest...)
	switch name {
	case "npm", "pnpm", "yarn", "bun":
		return pkgManager(name, rest), true
	case "make", "gmake":
		return makeCheck(rest), true
	}
	for _, r := range runners {
		p := strings.Fields(r.prefix)
		if !hasPrefix(all, p) {
			continue
		}
		args := all[len(p):]
		if hasFlag(args, r.deny...) {
			return fmt.Sprintf("%s with %s can write files or run other programs", r.prefix, strings.Join(r.deny, "/")), true
		}
		if name == "go" && (r.prefix == "go build") && hasFlag(args, "-o") && !hasOutputNull(args) {
			return "go build -o writes a file; use -o /dev/null or no -o", true
		}
		if len(r.require) > 0 && !hasFlag(args, r.require...) {
			return fmt.Sprintf("%s must be run with %s so it does not rewrite files", r.prefix, strings.Join(r.require, " or ")), true
		}
		return "", true
	}
	return "", false
}

func hasOutputNull(args []string) bool {
	for i, a := range args {
		if a == "-o" && i+1 < len(args) && args[i+1] == "/dev/null" {
			return true
		}
	}
	return false
}

func pkgManager(name string, rest []string) string {
	if len(rest) == 0 {
		return fmt.Sprintf("%s with no script is not allowed in a read-only session", name)
	}
	sub := rest[0]
	switch sub {
	case "test", "t", "tst", "ls", "list", "outdated", "why", "--version", "-v":
		return ""
	case "run", "run-script", "exec":
		if sub != "exec" && len(rest) >= 2 && pkgScript.MatchString(rest[1]) {
			return ""
		}
	}
	if sub != "install" && sub != "add" && sub != "i" && pkgScript.MatchString(sub) && name != "npm" {
		return "" // pnpm lint, yarn build
	}
	return fmt.Sprintf("%s %s is not an allowed test, build or diagnostic run in a read-only session", name, sub)
}

func makeCheck(rest []string) string {
	targets := 0
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "-f" || a == "--file" || a == "--makefile" || strings.HasPrefix(a, "-f"):
			return "make -f reads another makefile"
		case a == "-C" || a == "-j" || a == "-I":
			i++
		case strings.HasPrefix(a, "-"):
		case strings.Contains(a, "="):
		default:
			if !makeTargets[a] {
				return fmt.Sprintf("make %s is not an allowed test or build target (add it to readonly_allow_commands)", a)
			}
			targets++
		}
	}
	if targets == 0 {
		return "make with no target is not allowed in a read-only session"
	}
	return ""
}
