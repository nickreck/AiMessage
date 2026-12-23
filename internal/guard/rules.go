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
	for _, c := range []string{"kill", "killall", "pkill", "sudo", "su", "source", ".", "exec", "nohup", "osascript", "launchctl"} {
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
	"cut": noCheck, "tr": noCheck, "diff": noCheck, "cmp": noCheck, "stat": noCheck,
	"du": noCheck, "df": noCheck, "basename": noCheck, "dirname": noCheck, "realpath": noCheck, "readlink": noCheck,
	"pwd": noCheck, "echo": noCheck, "true": noCheck, "false": noCheck,
	"which": noCheck, "type": noCheck, "whoami": noCheck, "uname": noCheck, "date": noCheck, "id": noCheck,
	"hostname": noCheck, "column": noCheck, "fold": noCheck, "rev": noCheck, "tac": noCheck, "paste": noCheck,
	"comm": noCheck, "join": noCheck, "expand": noCheck, "unexpand": noCheck, "strings": noCheck, "od": noCheck,
	"hexdump": noCheck, "md5sum": noCheck, "md5": noCheck, "shasum": noCheck, "sha1sum": noCheck, "sha256sum": noCheck,
	"cksum": noCheck, "jq": noCheck, "ps": noCheck, "pgrep": noCheck, "lsof": noCheck, "uptime": noCheck,
	"seq": noCheck, "expr": noCheck, "nproc": noCheck, "sw_vers": noCheck, "groups": noCheck,
	"nm": noCheck, "otool": noCheck, "size": noCheck, "printenv": noCheck, "mdfind": noCheck, "locale": noCheck,
	"grep": noCheck, "egrep": noCheck, "fgrep": noCheck, "zgrep": noCheck,
	"rg": func(a []string) string {
		if hasLong(a, "pre", "hostname-bin") {
			return "rg --pre and --hostname-bin run a command"
		}
		return ""
	},
	"sort": func(a []string) string {
		if hasLong(a, "output", "compress-program") || hasShort(a, "o") {
			return "sort -o writes a file and sort --compress-program runs one"
		}
		return ""
	},
	"diff3": func(a []string) string {
		if hasLong(a, "diff-program") {
			return "diff3 --diff-program runs a command"
		}
		return ""
	},
	"file": func(a []string) string {
		if hasLong(a, "compile") || hasShort(a, "C") {
			return "file -C writes a compiled magic file"
		}
		return ""
	},
	"arch": func(a []string) string {
		if len(a) > 0 {
			return "arch with arguments runs a program; arch alone prints the architecture"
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
	"test": testCheck, "[": testCheck, "[[": doubleBracketCheck,
	"printf":       printfCheck,
	"tar":          tarCheck,
	"sqlite3":      sqliteCheck,
	"xcode-select": xcodeSelectCheck,
	"xcrun":        xcrunCheck,
}

// testCheck refuses -v, which evaluates an array subscript (a[$(cmd)]) in zsh.
func testCheck(a []string) string {
	if contains(a, "-v") {
		return "test -v evaluates a subscript, which can run a command; it is not allowed in a read-only session"
	}
	return ""
}

// arithmeticTests are the [[ ]] operators that evaluate their operands as arithmetic, where a value
// such as a[$(cmd)] runs a command.
var arithmeticTests = []string{"-eq", "-ne", "-lt", "-le", "-gt", "-ge"}

func doubleBracketCheck(a []string) string {
	for _, x := range a {
		if contains(arithmeticTests, x) {
			return "[[ ... " + x + " ... ]] evaluates its operands as arithmetic, which can run a command; use [ ... " + x + " ... ]"
		}
	}
	return testCheck(a)
}

// printfNumeric matches a printf conversion that zsh feeds through arithmetic.
var printfNumeric = regexp.MustCompile(`%[-+ #0-9.*']*[diouxXcaAeEfFgG]`)

// printfCheck refuses -v (it sets a variable, evaluating a subscript in its name) and a numeric
// conversion of an expanded argument, which zsh evaluates as arithmetic.
func printfCheck(a []string) string {
	if len(a) > 0 && strings.HasPrefix(a[0], "-v") {
		return "printf -v sets a variable, which is not allowed in a read-only session"
	}
	if len(a) > 0 && a[0] == "--" {
		a = a[1:]
	}
	if len(a) < 2 || (!printfNumeric.MatchString(a[0]) && !strings.ContainsAny(a[0], "$`")) {
		return ""
	}
	for _, x := range a[1:] {
		if strings.ContainsAny(x, "$`") {
			return "printf with a number format evaluates an expanded argument as arithmetic, which can run a command; use %s"
		}
	}
	return ""
}

const tarListOnly = "tar may only list an archive (tar -t) in a read-only session"

func tarCheck(a []string) string {
	listing := false
	for i, x := range a {
		switch {
		case x == "--list":
			listing = true
		case strings.HasPrefix(x, "--"):
			return tarListOnly
		case strings.HasPrefix(x, "-") || i == 0: // the first word may be an old-style cluster (tf)
			cluster := strings.TrimPrefix(x, "-")
			if strings.ContainsAny(cluster, "xcruAIF") {
				return tarListOnly
			}
			listing = listing || strings.Contains(cluster, "t")
		}
	}
	if !listing {
		return tarListOnly
	}
	return ""
}

// sqliteCheck allows sqlite3 only in its read-only safe mode (no writes, no .shell, no files
// outside the database), with no startup commands and no archive mode.
func sqliteCheck(a []string) string {
	flag := func(name string) bool { return contains(a, "-"+name) || contains(a, "--"+name) }
	if !flag("readonly") || !flag("safe") {
		return "sqlite3 must be run with -readonly and -safe"
	}
	for _, x := range a {
		if contains([]string{"-cmd", "--cmd", "-init", "--init"}, x) {
			return fmt.Sprintf("sqlite3 %s runs commands before the safe mode applies", x)
		}
		if strings.HasPrefix(x, "-A") || x == "-archive" || x == "--archive" {
			return "sqlite3 -A reads and writes archive files"
		}
	}
	return ""
}

func xcodeSelectCheck(a []string) string {
	if len(a) == 1 && contains([]string{"-p", "--print-path", "-v", "--version"}, a[0]) {
		return ""
	}
	return "xcode-select may only print the developer directory or its version (-p, -v) in a read-only session"
}

// xcrunQueries are the xcrun options that only print where a tool or SDK is.
var xcrunQueries = []string{"--show-sdk-path", "--show-sdk-version", "--show-sdk-platform-path"}

// xcrunCheck refuses anything but the queries: any other xcrun runs a developer tool.
func xcrunCheck(a []string) string {
	if len(a) >= 2 && a[0] == "--sdk" {
		a = a[2:]
	}
	if (len(a) == 2 && a[0] == "--find") || (len(a) == 1 && contains(xcrunQueries, a[0])) {
		return ""
	}
	return "xcrun may only find a tool or show the SDK (--find, --show-sdk-path) in a read-only session; it would run the tool"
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

// awkOption matches the awk options that only set a variable or the field separator.
var awkOption = regexp.MustCompile(`^(-[Fv].*|--|--?version)$`)

// awkCheck refuses every option that loads a file or library (-f, gawk's -i, -l, -E), a program
// that runs commands or writes files, and gawk's @ syntax (@include, @load, and @f() calling a
// function by a name built at run time, such as "sys" "tem").
func awkCheck(a []string) string {
	for _, x := range a {
		if strings.HasPrefix(x, "-") && !awkOption.MatchString(x) {
			return fmt.Sprintf("awk %s loads a program or library; only -F and -v are allowed in a read-only session", x)
		}
		prog := strings.ReplaceAll(x, "||", "")
		if strings.Contains(x, "system") || strings.Contains(x, "getline") || strings.ContainsAny(prog, ">|@") {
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
	// local refuses pkg@version, which fetches code from outside the checkout and runs it.
	local bool
	// denyText are texts no argument may contain, such as the linker options inside -ldflags.
	denyText []string
}

// swiftProgramFlags pass options to the compilers and linker, which can name the program they run.
var swiftProgramFlags = []string{"-Xswiftc", "-Xcc", "-Xcxx", "-Xlinker", "-Xbuild-tools-swiftc"}

// cargoProgramFlags set any cargo setting, such as build.rustc-wrapper, a program cargo runs.
var cargoProgramFlags = []string{"--config"}

// mvnPluginGoal is in every plugin goal (exec:exec, antrun:run), which runs more than the phase.
var mvnPluginGoal = []string{":"}

// dotnetPropertyFlags set MSBuild properties (PreBuildEvent is a command) or the test host's
// environment.
var dotnetPropertyFlags = []string{"-p", "--property", "-e", "--environment"}

// dotnetPropertySwitches are the MSBuild spellings of the property switch, in lower case: MSBuild
// ignores case and takes -, -- or / in front.
var dotnetPropertySwitches = []string{"-p:", "/p:", "-property:", "/property:"}

// goLinkerPrograms are the -ldflags options that name the program the linker runs.
var goLinkerPrograms = []string{"extld", "extar"}

// goProgramFlags choose a program the go command runs: -toolexec and -exec wrap the tools or the
// test binary, gccgo's -wrapper runs any command, and -overlay and -modfile swap the sources.
var goProgramFlags = []string{"-exec", "-toolexec", "-overlay", "-modfile", "-compiler", "-gccgoflags"}

var runners = []runner{
	{prefix: "go build", deny: goProgramFlags, denyText: goLinkerPrograms},
	{prefix: "go run", deny: goProgramFlags, denyText: goLinkerPrograms, local: true},
	{prefix: "go test", deny: goProgramFlags, denyText: goLinkerPrograms},
	{prefix: "go vet", deny: []string{"-vettool", "-toolexec"}},
	{prefix: "go list", deny: []string{"-toolexec"}},
	{prefix: "go version"}, {prefix: "go env", deny: []string{"-w", "-u"}},
	{prefix: "go mod graph"}, {prefix: "go mod why"}, {prefix: "go mod verify"},
	{prefix: "go doc"},
	{prefix: "swift build", deny: swiftProgramFlags}, {prefix: "swift test", deny: swiftProgramFlags}, {prefix: "swift --version"}, {prefix: "swift package describe"},
	{prefix: "swift package dump-package"}, {prefix: "swift package show-dependencies"},
	{prefix: "cargo test", deny: cargoProgramFlags}, {prefix: "cargo check", deny: cargoProgramFlags},
	{prefix: "cargo build", deny: cargoProgramFlags}, {prefix: "cargo clippy", deny: []string{"--fix", "--config"}},
	{prefix: "cargo metadata", deny: cargoProgramFlags}, {prefix: "cargo tree", deny: cargoProgramFlags},
	{prefix: "cargo doc", deny: cargoProgramFlags}, {prefix: "cargo --version"},
	{prefix: "cargo fmt", deny: cargoProgramFlags, require: []string{"--check"}}, {prefix: "rustfmt", require: []string{"--check"}},
	{prefix: "pytest"}, {prefix: "py.test"}, {prefix: "ctest"}, {prefix: "tox"},
	{prefix: "mvn test", denyText: mvnPluginGoal}, {prefix: "mvn verify", denyText: mvnPluginGoal},
	{prefix: "mvn compile", denyText: mvnPluginGoal}, {prefix: "mvn validate", denyText: mvnPluginGoal},
	{prefix: "gradle test"}, {prefix: "gradle build"}, {prefix: "gradle check"}, {prefix: "gradle tasks"},
	{prefix: "bundle exec rspec"}, {prefix: "rspec"}, {prefix: "rake test"}, {prefix: "rake spec"},
	{prefix: "dotnet test", deny: dotnetPropertyFlags, denyText: dotnetPropertySwitches},
	{prefix: "dotnet build", deny: dotnetPropertyFlags, denyText: dotnetPropertySwitches}, {prefix: "dotnet --info"}, {prefix: "dotnet --version"},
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
func (o Options) runnerCheck(name string, rest []token) (reason string, ok bool) {
	args := texts(rest)
	if name == "go" {
		for i, a := range args {
			args[i] = singleDash(a)
		}
	}
	if name == "make" || name == "gmake" {
		reason, ok = o.makeCheck(rest), true
	} else {
		reason, ok = runnerRule(name, args)
	}
	if !ok || reason != "" {
		return reason, ok
	}
	return o.codeArgs(rest, name == "go" && hasPrefix(args, []string{"build"})), true
}

// runnerRule judges the subcommand and flags of a run; runnerCheck then judges its arguments.
func runnerRule(name string, args []string) (reason string, ok bool) {
	switch name {
	case "npm", "pnpm", "yarn", "bun":
		return pkgManager(name, args), true
	case "python", "python3":
		return pythonCheck(args), true
	}
	all := append([]string{name}, args...)
	for _, r := range runners {
		p := strings.Fields(r.prefix)
		if !hasPrefix(all, p) {
			continue
		}
		after := all[len(p):]
		if hasFlag(after, r.deny...) {
			return fmt.Sprintf("%s with %s can write files or run other programs", r.prefix, strings.Join(r.deny, "/")), true
		}
		if text, found := containsAny(after, r.denyText); found {
			return fmt.Sprintf("%s with %s can run another program", r.prefix, text), true
		}
		if r.local && versioned(after) {
			return fmt.Sprintf("%s pkg@version fetches and runs code from outside the checkout", r.prefix), true
		}
		if len(r.require) > 0 && !hasFlag(after, r.require...) {
			return fmt.Sprintf("%s must be run with %s so it does not rewrite files", r.prefix, strings.Join(r.require, " or ")), true
		}
		return "", true
	}
	return "", false
}

// containsAny returns the first of texts (in lower case) that some argument contains, ignoring case.
func containsAny(args, texts []string) (string, bool) {
	for _, a := range args {
		for _, t := range texts {
			if strings.Contains(strings.ToLower(a), t) {
				return t, true
			}
		}
	}
	return "", false
}

func versioned(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if strings.Contains(a, "@") {
			return true
		}
	}
	return false
}

// singleDash spells a go --flag option as -flag, which the go command treats the same.
func singleDash(a string) string {
	if strings.HasPrefix(a, "--") && a != "--" {
		return a[1:]
	}
	return a
}

func pkgManager(name string, rest []string) string {
	if len(rest) == 0 {
		return fmt.Sprintf("%s with no script is not allowed in a read-only session", name)
	}
	if hasLong(rest, "node-options", "script-shell") {
		return fmt.Sprintf("%s --node-options and --script-shell choose code or a shell that runs the script", name)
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

// makeValueLetters are the make options that take a value.
const makeValueLetters = "CfIoWEjl"

// makeTakesNext reports whether the option letter takes the next word as its value: C, I, o and W
// always, j and l only a number (make -j deploy builds deploy).
func makeTakesNext(letter byte, next string) bool {
	return strings.IndexByte("CIoW", letter) >= 0 || (strings.IndexByte("jl", letter) >= 0 && isDigits(next))
}

// makeCheck allows only the known targets, and NAME=value overrides only for names a command may be
// given: an override such as GO="sh -c ..." replaces the program a recipe runs.
func (o Options) makeCheck(rest []token) string {
	targets := 0
	for i := 0; i < len(rest); i++ {
		a := rest[i].text
		switch {
		case abbreviates(a, "file", "makefile", "eval"):
			return fmt.Sprintf("make %s reads another makefile or evaluates make code", a)
		case isShort(a):
			letters, glued := shortLetters(a, makeValueLetters)
			if strings.ContainsAny(letters, "fE") {
				return fmt.Sprintf("make %s reads another makefile or evaluates make code", a)
			}
			if !glued && i+1 < len(rest) && makeTakesNext(letters[len(letters)-1], rest[i+1].text) {
				i++
			}
		case strings.HasPrefix(a, "-"):
		case strings.Contains(a, "="):
			if reason := o.assignable(rest[i]); reason != "" {
				return reason
			}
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
