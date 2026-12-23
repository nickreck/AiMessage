package guard

import (
	"strings"
	"testing"
)

// testTemp stands in for the session's $TMPDIR; macOS spells it with a trailing slash.
const testTemp = "/var/folders/ab/xyz/T/"

// testRoot stands in for Guild's worktrees folder, the code root the hook passes.
const testRoot = "/Users/me/.guild/worktrees"

// session is a read-only session's options as the hook builds them.
var session = Options{TempDir: testTemp, CodeRoots: []string{testRoot}}

// TestEvidenceCommandsAreAllowed holds the commands masters were refused while doing their job.
func TestEvidenceCommandsAreAllowed(t *testing.T) {
	for _, cmd := range []string{
		"cd apps/mac && export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer && swift build --disable-sandbox",
		"go run ./cmd/guild api-schema > $TMPDIR/o.json && diff $TMPDIR/o.json api/openapi.json",
		"grep -n x $(git diff master...HEAD --name-only -- '*.go')",
		"for f in a b; do git log --format=%s -- $f; done",
		"gh pr checks 187 -R o/r",
		`sqlite3 -readonly -safe "file:x.db?mode=ro" 'select 1'`,
		"bash scripts/record/test-demo-env.sh",
		"git archive HEAD | tar -t",
		"DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer swift test --disable-sandbox",
		"xcode-select -p", "xcrun --find swift",
	} {
		if d := session.Classify(cmd); !d.Allow {
			t.Errorf("%q refused: %s", cmd, d.Reason)
		}
	}
}

func TestReadOnlyRules(t *testing.T) {
	for rule, c := range map[string]struct{ allowed, refused []string }{
		"here-documents": {
			allowed: []string{"cat <<EOF\nhi\nEOF", "cat <<-EOF\n\thi\n\tEOF", "cat <<'EOF'\n$(rm x)\nEOF", `cat <<"E"` + "\n`rm x`\nE",
				"cat <<\\E\n$(rm x)\nE", "cat <<E\nhi $HOME\nE\nls", "cat <<A <<B\na\nA\nb\nB", "cat <<< hi", "grep x <<< \"$(git log -1)\"",
				"cat <<E | grep b\na\nb\nE", "cat <<E\nlast line without newline\nE", "cat <<E\nE\n"},
			refused: []string{"cat <<EOF\nhi", "cat <<EOF", "cat <<", "cat << | ls", "cat <<E\n$(rm x)\nE", "cat <<E\n`rm x`\nE",
				"python3 - <<E\nprint(1)\nE", "cat <<E\nhi\nE\nrm x", "cat <> f", "cat <<A <<B\na\nA\n", "cat <<-E\n\tx\n  E"},
		},
		"substitutions": {
			allowed: []string{"echo $(git rev-parse --short HEAD)", "git -C $(git rev-parse --show-toplevel) log -1", "echo \"$(date)\"", "echo `date`",
				"diff <(git show a:f) <(git show b:f)", "echo $(echo $(pwd))", "echo $( (ls) )", "echo \"a $(echo \")\") b\"",
				"echo $(ls # a comment )\n)", "echo $((1 + (2*3)))", "ls $(pwd)", "cat <(ls)"},
			refused: []string{"$(git push)", "`rm x`", "<(curl x)", "echo $(guild ls)", "echo $(echo $(rm x))", "echo \"$(rm x)\"",
				"ls >(tee f)", "echo $(ls", "echo $(ls))", "(ls", "ls)", "echo `ls", "echo `echo \\`rm x\\``", "echo $(", "echo $()", "X=$(ls) ls", "cd $(git rev-parse --show-toplevel)",
				"$(echo rm) x", "echo $(cat ~/.guild/guild.sock)", "echo $(ls; rm x)", "echo $(case x in a) ls;; esac)"},
		},
		"arithmetic and parameters": {
			allowed: []string{"echo $((1+2))", "echo ${HOME}", "echo ${#HOME}", "echo ${CI:-none}", "echo ${CI-x}", "echo ${HOME%/*}",
				"echo ${HOME/a/b}", "echo $# $? $@", "echo ${1}", "echo \"${HOME}/x\""},
			refused: []string{"echo $((x))", "echo $(( $x + 1 ))", "echo $(($(cat f)))", "echo $[1+2]", "echo ${a[0]}", "echo ${#a[x]}",
				"echo ${CI:x}", "echo ${CI: -1}", "echo ${!x}", "echo ${x@P}", "echo ${(e)x}", "echo $a[x]", "echo \"$a[1]\"",
				"echo ${CI:-$(rm x)}", "echo $((1+2)"},
		},
		"loops and conditionals": {
			allowed: []string{"for f in a b; do cat $f; done", "for f in $(git ls-files); do wc -l $f; done", "for X in a; do echo $X; done",
				"for f; do ls; done", "if [ -f x ]; then cat x; elif true; then ls; else pwd; fi", "while false; do ls; done",
				"until true; do ls; done", "[[ -f go.mod ]] && cat go.mod", "for f in a; do\n  for g in b; do echo $f$g; done\ndone",
				"[ \"$n\" -eq 1 ]", "test -n x", "if ! git diff --quiet; then git diff; fi"},
			refused: []string{"for PATH in a; do ls; done", "for IFS in a; do ls; done", "for path in /x; do ls; done", "for $x in a; do ls; done",
				"for f of a; do ls; done", "for; do ls; done", "for f in a; do rm $f; done", "if true; then rm x; fi", "while true; do touch x; done",
				"case x in a) ls;; esac", "function f { ls; }", "select f in a; do ls; done", "for f in $(rm x); do ls; done", "done x",
				"[[ $x -eq 1 ]]", "[[ -v x ]]", "test -v x", "[ -v x ]"},
		},
		"environment": {
			allowed: []string{"export DEVELOPER_DIR=/x", "export CI", "export CI=1 LANG=C", "export", "DEVELOPER_DIR=/x; swift build",
				"CI=1", "env DEVELOPER_DIR=/x swift build"},
			refused: []string{"export PATH=/x", "export FOO=1", "export -n CI", "export $X", "export CI=$(id)", "export TMPDIR=/repo",
				"W=/path; git -C $W log", "TMPDIR=/x ls", "CI=$X ls", "env CI=$X ls", "env GIT_DIR=/x git log", "export BASH_ENV=/x"},
		},
		"temp redirects": {
			allowed: []string{"echo hi > $TMPDIR/x", "echo hi >> ${TMPDIR}/x.log", "go test ./... &> \"$TMPDIR/out.txt\"",
				"ls &>> $TMPDIR/a/b", "echo x >| $TMPDIR/x", "echo x > " + testTemp + "x.json", "echo x 2> /var/folders/ab/xyz/T/err", "echo x > $TMPDIR/a b"},
			refused: []string{"echo hi > $TMPDIR/../x", "echo hi > /etc/x", "echo hi > $TMPDIR/", "echo hi > '$TMPDIR/x'", "echo hi > \\$TMPDIR/x",
				"echo hi > $TMPDIR/$f", "echo hi > $TMPDIR/$(ls)", "echo hi > $TMPDIR/`ls`", "echo hi > $TMPDIR/*", "echo hi > $TMPDIRX/x",
				"echo hi > $HOME/x", "echo x > " + testTemp + "../x", "echo x > /var/folders/ab/xyz/Tx/y", "echo hi > x",
				"echo x > \"$TMPDIR/a b\""},
		},
		"runners": {
			allowed: []string{"go run ./cmd/guild --help", "go run . -v", "go build -o $TMPDIR/guild ./cmd/guild", "go build -o=$TMPDIR/g .",
				"go build -o /dev/null ./...", "go build --o " + testTemp + "g .", "xcode-select --print-path", "xcode-select -v",
				"xcrun --sdk macosx --show-sdk-path", "xcrun --show-sdk-version", "xcrun --show-sdk-platform-path", "xcrun --find clang"},
			refused: []string{"go run -exec x .", "go run --exec=x .", "go run -toolexec x .", "go run -overlay o.json .", "go run -modfile x.mod .",
				"go build --toolexec=x .", "go build -o bin/x .", "go build --o=bin/x .", "go build -o $TMPDIR/../x .", "go build -o '$TMPDIR/x' .",
				"xcrun swift build", "xcrun clang x.c", "xcrun --sdk macosx swift build", "xcrun --find", "xcrun", "xcode-select -s /x",
				"xcode-select --install", "xcode-select -p -s /x"},
		},
		"git archive": {
			allowed: []string{"git archive HEAD", "git archive --format=tar HEAD | tar -tv", "git archive HEAD > $TMPDIR/a.tar",
				"git archive --prefix=x/ HEAD | tar -t"},
			refused: []string{"git archive --remote=x HEAD", "git archive --remote x HEAD", "git archive --exec=x --remote=y HEAD",
				"git archive --out=x HEAD", "git archive --rem=x HEAD", "git archive --o=x HEAD", "git archive --r x HEAD", "git archive --ex=x HEAD",
				"git archive -o x.tar HEAD", "git archive --output=x.tar HEAD", "git archive HEAD | tar -x", "git archive HEAD > a.tar"},
		},
		"tar": {
			allowed: []string{"tar -tf x.tar", "tar tzf x.tgz", "tar --list -f x.tar", "tar -tvf x.tar a/b"},
			refused: []string{"tar -xf x.tar", "tar xf x.tar", "tar -cf x.tar .", "tar -tf x.tar --to-command=sh", "tar -tf x.tar -I gzip",
				"tar -rf x.tar f", "tar", "tar -f x.tar", "tar --extract -f x.tar"},
		},
		"gh": {
			allowed: []string{"gh pr view 12", "gh pr diff", "gh run view 99 --log", "gh issue list", "gh --version"},
			refused: []string{"gh pr merge 1", "gh pr create --fill", "gh api repos/o/r", "gh pr comment 1 -b x", "gh", "gh auth token"},
		},
		"repo scripts": {
			allowed: []string{"bash scripts/x.sh", "sh ./ci.sh --fast", "bash -e scripts/x.sh", "bash -eo pipefail scripts/x.sh a",
				"zsh -x x.sh", "bash -- x.sh", "bash --norc x.sh", "./scripts/preview.sh up", "./gradlew build", "dash +x x.sh",
				"bash -c 'ls && pwd'", "bash -lc 'ls'"},
			refused: []string{"bash /etc/x.sh", "bash ../x.sh", "bash a/../../x.sh", "bash ~/x.sh", "bash $X", "bash \"$(pwd)/x.sh\"", "bash -s",
				"bash -i", "bash -is x.sh", "bash", "bash -o", "bash -o pipefail", "bash --rcfile x x.sh", "bash -", "./../x.sh",
				"./a/../../x", "./$X", "./x/`ls`", "bash -c 'rm x'", "sh -c", "cat x.sh | bash"},
		},
		"sqlite3": {
			allowed: []string{"sqlite3 -readonly -safe x.db 'select 1'", "sqlite3 --readonly --safe -json x.db .tables",
				"sqlite3 -safe -readonly :memory: 'select 1'"},
			refused: []string{"sqlite3 -readonly x.db 'select 1'", "sqlite3 -safe x.db 'select 1'", "sqlite3 x.db",
				"sqlite3 -readonly -safe -cmd '.shell ls' x.db", "sqlite3 -readonly -safe -init x.sql x.db", "sqlite3 -readonly -safe --cmd x x.db",
				"sqlite3 -readonly -safe -Ax ar.db", "sqlite3 -readonly -safe -archive ar.db"},
		},
		"zsh blocks": {
			allowed: []string{"grep '{' f", "grep \"}\" f", "echo '}'", "echo \\{ x", "[ -n x ]", "[[ -n x ]]", "if [[ -n x ]]; then cat f; fi", "{ ls }", "{ ls; }", "for x in a; cat $x",
				"for x (ls) cat f", "if true; cat f", "[ -n x ] && cat f", "echo {} x", "jq '{a: .b}' f", "echo '{}'"},
			refused: []string{"if [[ -n x ]] cat f", "while [[ -z $d ]] { cat f }", "[[ -n x ]] cat f", "[ -n x ] cat f", "if [ -n x ] cat f",
				"if test -n x { cat f }", "{ ls } always { cat f }", "[[ -n x ]] ]] cat f", "[ -n x ] ] cat f", "[", "[[", "[ -n x",
				"if (( 1 )) cat f", "(( x ))", "repeat 1 cat f", "foreach x (a)\ncat f\nend", "f() rm x; f", "for x (a) rm f",
				"for x in a; rm x", "ls { cat f }", "ls { rm x }"},
		},
		"code only from the checkout": {
			allowed: []string{"go test -C " + testRoot + "/agent-build-x ./...", "go test -C " + strings.ToUpper(testRoot) + "/agent-build-x ./...",
				"go test -C" + testRoot + "/x ./...", "make -C apps test", "go test -run=Foo/Bar ./...", "go test ./... -coverprofile=/dev/null",
				"npm test -- --url=http://localhost:3000", "go run ./cmd/x -- user@host", "./x.sh main..HEAD", "go build -o $TMPDIR/g ./cmd/x", "go build -o " + testTemp + "g .",
				"git ls-files | xargs wc -l", "git ls-files | xargs git log -1 --", "cd apps/mac && swift build", "make -C sub test",
				"export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer", "bash scripts/x.sh --out=build/x", "./x.sh a/b",
				"swift build --package-path apps/mac", "go test ./... -run TestA"},
			refused: []string{"cat > $TMPDIR/x.go <<'E' && go run $TMPDIR/x.go\npackage main\nE", "cd $TMPDIR && bash x.sh",
				"ls $TMPDIR/x.go | xargs go run", "go test $TMPDIR/x_test.go", "make -C $TMPDIR test", "python3 -m pytest $TMPDIR/t.py",
				"DEVELOPER_DIR=" + testTemp + "x swift build", `go run "$(printf %s/x.go x)"`, "cd .. && ./x.sh", "cd /tmp",
				"go run " + testTemp + "x.go", "go run /private" + testTemp + "x.go", "swift build --package-path=" + testTemp + "p",
				"go test ../...", "go vet ./../x", "bash scripts/x.sh $TMPDIR/a", "bash scripts/x.sh ../y", "./x.sh ../y",
				"./x.sh " + testTemp + "y", "make test DIR=../x", "npm test -- " + testTemp + "t.js", "cargo test --manifest-path=../x/Cargo.toml",
				"go build -o $TMPDIR/g $TMPDIR/x.go", "go test $(go list ./...)", "cd", "cd -", "cd ~", "cd /", "cd a b", "cd +1",
				`cd "$HOME"`, "export DEVELOPER_DIR=../x", "env DEVELOPER_DIR=/private" + testTemp + "x swift build",
				"DEVELOPER_DIR=/a:" + testTemp + "b swift build", "xargs bash", "xargs ./x.sh", "xargs python3 -m pytest",
				"xargs make test", "xargs go test", "xargs sh -c 'ls'",
				"go run " + strings.ToUpper(testTemp) + "x.go", "go run /PRIVATE" + testTemp + "x.go", "make -C" + testTemp + " test",
				"python3 -m pytest -c" + testTemp + "p.ini", "go test -C /Users/someone/elsewhere ./...",
				"DEVELOPER_DIR=" + strings.ToUpper(testTemp) + " swift build", "go test -C " + testRoot + "x/y ./...", "go run /etc/x.go",
				"go test -C " + testRoot + "/../x ./...", "./x.sh -C../y", "make test DIR=a:../b", "go test --flag=/etc/x ./...",
				"cargo build -I/etc", "npm test -- --dirs=apps,/etc", "go test ./... -coverprofile=/etc/c.out", "bash x.sh /etc/passwd",
				"go run golang.org/x/tools/cmd/stringer@latest", "go run x@v1 .", "go run -mod=mod x@latest", "time go run $TMPDIR/x.go", "timeout 5 go test " + testTemp + "x"},
		},
		"xargs replace flags": {
			allowed: []string{"xargs -I{} cat {}", "xargs -I {} grep -n x {}", "xargs -n1 git log -1 --", "xargs -n 1 git log -1 --",
				"xargs -0tn1 git log -1 --", "xargs -- cat", "xargs -J % cat %"},
			refused: []string{"git ls-files | xargs -I{} git grep -e x {} --", "xargs -J % git log % --", "xargs -i git log {} --",
				"xargs --replace=@ git show @ --", "xargs -I {} git log {} --", "xargs -tI{} git log {} --", "xargs -0I{} git log {} --",
				"xargs -ix git log x --", "xargs --rep git log {} --", "xargs -R 1 -I x git log x --", "xargs -"},
		},
		"make overrides and options": {
			allowed: []string{"make test CI=1", "make test LANG=C GOOS=linux", "make -j4 test", "make -j 4 test", "make -k -C apps test",
				"make -sj4 lint", "make -l 2 test"},
			refused: []string{`make test GO="sh -c 'git push' x"`, "make test CC=/tmp/x", "make test GO:=sh", "make test CI=$X",
				"make test DEVELOPER_DIR=../x", "make test TMPDIR=/x", "make test SHELL=/bin/sh", "make test MAKEFLAGS=-f",
				"make -j deploy test", "make -l deploy test", "make --eval='x:' test", "make --ev=x test", "make -E 'x:' test",
				"make --file=x.mk test", "make --makef=x test", "make -sf x.mk test", "make -fx.mk test"},
		},
		"git transport programs, pagers and diff drivers": {
			allowed: []string{"git ls-remote --heads origin", "git ls-remote --tags -q origin", "git log --output-indicator-new=+",
				"git grep -n x", "git help log", "git log -w", "git log -u", "git diff --exit-code", "git diff --no-ext-diff"},
			refused: []string{"git ls-remote --upload-pack='sh -c x' .", "git ls-remote --upl=x .", "git ls-remote -u x .",
				"git ls-remote -qux .", "git ls-remote --upload-pack x .", "git log --receive-pack=x", "git ls-remote --exec=x .",
				"git grep --open x", "git grep --open-files=less x", "git grep -nO x", "git diff --out=x", "git diff --ext",
				"git help -w log", "git help --web log", "git help --we log", "git archive -vo x HEAD"},
		},
		"readers that run a program": {
			allowed: []string{"arch", "rg --pretty x", "rg -p x", "sort -r f", "diff3 a b c", "file x", "file -b x",
				"awk -F, '{print $1}' f", "awk -F , '{print $1}' f", "awk -v n=1 '{print n}' f", "awk 'a || b' f", "awk --version"},
			refused: []string{"arch -x86_64 sh -c 'git push'", "arch git push", "xargs arch", "rg --hostname-bin=sh --hyperlink-format='{host}' x .",
				"rg --hostname-bin sh x", "rg --pre=sh x", "rg --pr sh x", "sort --compress=sh -S1 f", "sort --compress-program=sh f",
				"sort --out=f x", "diff3 --diff-program=sh a b c", "diff3 --diff=sh a b c", "xargs diff3", "file -C -m x", "file --compile x",
				"file -bC x", "awk -l x 'BEGIN{}'", "awk --load=x 'BEGIN{}'", "awk --include=x.awk 'BEGIN{}'", "awk -i x 'BEGIN{}'",
				"awk -E x.awk", "awk -f x.awk", `awk '@include "x.awk"'`, `awk 'BEGIN{f="sys" "tem"; @f("ls")}'`, "awk -e 'BEGIN{}'"},
		},
		"programs chosen by runner options": {
			allowed: []string{"go build -ldflags='-s -w' ./...", `go build -ldflags "-X main.version=1" .`, "cargo test --release",
				"swift build --disable-sandbox", "swift test --disable-sandbox --filter X", "mvn test -Dtest=FooTest", "./mvnw test",
				"dotnet test --no-build", "npm test --silent", "pnpm test -- --node-options=x", "jest --config '{\"rootDir\":\"src\"}'",
				`jest --config '{"rootDir":"` + testRoot + `/x"}'`},
			refused: []string{"go build -ldflags='-linkmode=external -extld=sh' .", "go test -ldflags=-extldflags=-x ./...",
				"go run -ldflags '-extar=sh' .", "go build -compiler=gccgo -gccgoflags='-wrapper sh,-c,x' .", "go test --gccgoflags=x ./...",
				"go build -compiler gccgo .", "mvn test exec:exec -Dexec.executable=git", "mvn verify antrun:run", "./mvnw test exec:exec",
				"./mvnw deploy", `dotnet build -p:PreBuildEvent="git push"`, "dotnet build /p:X=1", "dotnet build -P:X=1",
				"dotnet build --property:X=1", "dotnet build -property:X=1", "dotnet test -p X=1", "dotnet test -e X=1",
				"dotnet test --environment X=1", "cargo test --config build.rustc-wrapper=sh", "cargo build --config=x",
				"cargo clippy --config x", `npm test --node-options="--import=data:text/javascript,x"`, "npm test --node-opt=x",
				"pnpm run test --script-shell=sh", "yarn test --script=sh", "swift build -Xswiftc -driver-use-frontend-path -Xswiftc sh",
				"swift build -Xcc --ld-path=sh", "swift test -Xcxx x", "swift build -Xlinker x", "swift build -Xbuild-tools-swiftc x",
				`jest --config '{"globalSetup":"` + testTemp + `x.js"}'`, `jest --config '{"globalSetup":"/etc/x.js"}'`},
		},
		"temp is not git's": {
			allowed: []string{"echo x > $TMPDIR/configs.txt", "echo x > $TMPDIR/git/x", "echo x > $TMPDIR/a.git.txt"},
			refused: []string{"echo x >> $TMPDIR/r/.git/config", "echo x > $TMPDIR/r/.GIT/HEAD", "echo 'gitdir: /x' > $TMPDIR/r/.git",
				"echo x > $TMPDIR/b.git/config", "echo x > " + testTemp + "r/.git/config", "go build -o $TMPDIR/r/.git/config .",
				"echo x > $TMPDIR/CONFIG"},
		},
		"printf": {
			allowed: []string{"printf '%s\\n' $(git ls-files)", "printf '%d\\n' 5", "printf 'hi\\n'", "printf -- '%s' $HOME"},
			refused: []string{"printf -v x 1", "printf '%d' $x", "printf '%05.1f' \"$(cat f)\"", "printf \"$f\" $x", "printf -- '%d' `cat f`"},
		},
	} {
		for _, cmd := range c.allowed {
			if d := session.Classify(cmd); !d.Allow {
				t.Errorf("%s: %q refused: %s", rule, cmd, d.Reason)
			}
		}
		for _, cmd := range c.refused {
			if d := session.Classify(cmd); d.Allow {
				t.Errorf("%s: %q allowed; want refused", rule, cmd)
			} else if d.Reason == "" {
				t.Errorf("%s: %q refused without a reason", rule, cmd)
			}
		}
	}
}

func TestNewRulesExplainTheirRefusal(t *testing.T) {
	for cmd, want := range map[string]string{
		"export PATH=/x":                      "setting PATH is not allowed",
		"W=/x; ls":                            "readonly_allow_env",
		"for PATH in a; do ls; done":          "lower-case variable name",
		"sqlite3 -readonly x.db 'select 1'":   "sqlite3 must be run with -readonly and -safe",
		"echo hi > /etc/x":                    "$TMPDIR",
		"cat <<EOF\nhi":                       "here-document",
		"echo $(ls":                           "unbalanced",
		"echo $((x))":                         "arithmetic",
		"echo ${a[0]}":                        "parameter expansion",
		"xcrun swift build":                   "run the tool",
		"git archive --remote=x HEAD":         "--remote",
		"gh pr merge 1":                       "read-only session must not",
		"bash ../x.sh":                        "inside the repository",
		"go build -o bin/x .":                 "$TMPDIR",
		"[[ $x -gt 1 ]]":                      "use [ ... -gt ... ]",
		"export CI=$(id)":                     "from an expansion",
		"tar -xf x.tar":                       "tar -t",
		"xcode-select -s /Applications/X.app": "xcode-select may only print",
		"if [[ -n x ]] cat f":                 "must end with ]]",
		"{ ls } always { cat f }":             "a { or } inside a command",
		"cd /tmp":                             "use git -C",
		"go run $TMPDIR/x.go":                 "plain arguments",
		"go test " + testTemp + "x_test.go":   "absolute paths to code must be inside Guild's worktrees",
		"go test ../x":                        "climbs out of the checkout",
		"go run x@latest":                     "fetches and runs code",
		"ls x | xargs go run":                 "run tests, builds and scripts directly",
		"DEVELOPER_DIR=../x swift build":      "path with .. or in the temp directory",
		"make test GO=\"sh -c 'git push' x\"": "setting GO is not allowed",
		"make -j deploy test":                 "make deploy is not an allowed",
		"xargs -I{} git log {} --":            "without -I or -J",
		"git ls-remote --upload-pack=x .":     "runs a program",
		"arch git push":                       "arch with arguments runs a program",
		"go build -ldflags=-extld=sh .":       "with extld can run another program",
		"./mvnw deploy":                       "./mvnw runs mvn",
		"echo x > $TMPDIR/r/.git/config":      "$TMPDIR",
	} {
		d := session.Classify(cmd)
		if d.Allow {
			t.Errorf("%q allowed", cmd)
			continue
		}
		if !strings.Contains(d.Reason, want) {
			t.Errorf("%q: reason %q should mention %q", cmd, d.Reason, want)
		}
	}
}

func TestExtraEnvAllowsTheOwnersNames(t *testing.T) {
	o := Options{ExtraEnv: []string{"W", "GOFLAGS"}, TempDir: testTemp}
	for _, cmd := range []string{"W=/path; git -C $W log", "export W=/x", "GOFLAGS=-mod=mod go test ./...", "env W=1 ls"} {
		if d := o.Classify(cmd); !d.Allow {
			t.Errorf("%q refused with ExtraEnv: %s", cmd, d.Reason)
		}
		if d := session.Classify(cmd); d.Allow {
			t.Errorf("%q allowed without ExtraEnv", cmd)
		}
	}
	if d := (Options{ExtraEnv: []string{"TMPDIR"}, TempDir: testTemp}).Classify("export TMPDIR=/repo; echo x > $TMPDIR/f"); d.Allow {
		t.Error("TMPDIR decides where redirects write; no setting may make it assignable")
	}
}

func TestTempNeedsAUsableTempDir(t *testing.T) {
	for _, dir := range []string{"", "/", "relative/T", "//"} {
		o := Options{TempDir: dir}
		for _, cmd := range []string{"echo x > $TMPDIR/x", "echo x > /x", "go build -o $TMPDIR/g ."} {
			if d := o.Classify(cmd); d.Allow {
				t.Errorf("TempDir %q: %q allowed", dir, cmd)
			}
		}
	}
	if d := (Options{TempDir: "/tmp/s"}).Classify("echo x > /tmp/s/x"); !d.Allow {
		t.Errorf("a TempDir without a trailing slash: %s", d.Reason)
	}
}

func TestVerifyModeSharesTheNewParsing(t *testing.T) {
	verify := Options{Verify: true}
	for _, cmd := range []string{
		"go run ./cmd/guild --help > $TMPDIR/h.txt; python3 - <<'E'\nimport json; json.load(open('x'))\nE",
		"cat <<'E'\nopen the guild\nE",
		"cat <<E\ngit push and guild ls are only words here\nE",
		"for f in a; do git log -- $f; done", "gh pr checks 1",
	} {
		if d := verify.Classify(cmd); !d.Allow {
			t.Errorf("verify mode refused %q: %s", cmd, d.Reason)
		}
	}
	for _, cmd := range []string{
		"cat <<E\n$(git push)\nE", "echo $(echo $(git push))", "diff <(gh pr merge 1) x", "cat <<E\n`guild ls`\nE",
		"echo $(( $(git push) ))", "for f in $(git push); do ls; done", "echo ${CI:-$(git push)}",
	} {
		if d := verify.Classify(cmd); d.Allow {
			t.Errorf("verify mode allowed %q", cmd)
		}
	}
}

func TestTokenizeCollectsSubstitutionBodies(t *testing.T) {
	for cmd, want := range map[string][]string{
		"echo $(a $(b)) `c` <(d) >(e)": {"a $(b)", "c", "d", "e"},
		"echo \"x $(f \")\") y\"":      {`f ")"`},
		"cat <<E\n$(g)\nE\necho $(h)":  {"g", "h"},
		"cat <<'E'\n$(g)\nE":           nil,
		"echo $((1+2)) ${HOME}":        nil,
		"echo '$(no)' \\$(no)":         nil,
	} {
		_, subs, err := tokenize(cmd)
		if err != nil {
			t.Errorf("%q: %v", cmd, err)
			continue
		}
		if strings.Join(subs, "|") != strings.Join(want, "|") {
			t.Errorf("%q: bodies %q, want %q", cmd, subs, want)
		}
	}
}

func TestTokenizeKeepsHeredocBodiesOutOfTheWords(t *testing.T) {
	toks, _, err := tokenize("cat <<E\nrm -rf /\nE\nls")
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	for _, tk := range toks {
		words = append(words, tk.text)
	}
	if got := strings.Join(words, " "); got != "cat << E \n ls" {
		t.Errorf("tokens %q", got)
	}
}

func TestSubstitutionNestingIsBounded(t *testing.T) {
	cmd := "ls"
	for i := 0; i < maxDepth; i++ {
		cmd = "echo $(" + cmd + ")"
	}
	if d := session.Classify(cmd); !d.Allow {
		t.Errorf("%d nested substitutions refused: %s", maxDepth, d.Reason)
	}
	deep := strings.Repeat("$(", 100000) + strings.Repeat(")", 100000)
	for _, c := range []string{"echo $(" + cmd + ")", deep} {
		if d := session.Classify(c); d.Allow || !strings.Contains(d.Reason, "nested too deeply") {
			t.Errorf("deep nesting: %v", d)
		}
	}
}

func TestTempHasAPrivateTwin(t *testing.T) {
	for dir, twin := range map[string]string{
		"/var/folders/ab/T/":        "/private/var/folders/ab/T/x",
		"/private/var/folders/ab/T": "/var/folders/ab/T/x",
		"/tmp/s":                    "/private/tmp/s/x",
		"/private/tmp/s":            "/tmp/s/x",
	} {
		o := Options{TempDir: dir}
		if d := o.Classify("DEVELOPER_DIR=" + twin + " swift build"); d.Allow {
			t.Errorf("TempDir %q: DEVELOPER_DIR in its twin %q allowed", dir, twin)
		}
		if d := o.Classify("echo x > " + twin); !d.Allow {
			t.Errorf("TempDir %q: writing to its twin %q refused: %s", dir, twin, d.Reason)
		}
	}
	if d := (Options{TempDir: "/Users/me/tmp"}).Classify("DEVELOPER_DIR=/private/Users/me/tmp/x swift build"); !d.Allow {
		t.Errorf("only /var and /tmp have a /private twin: %s", d.Reason)
	}
}

func TestCodeRootsAreTheOnlyAbsolutePlacesForCode(t *testing.T) {
	inRoot := "go test -C " + testRoot + "/agent-build-x ./..."
	for _, roots := range [][]string{nil, {"/"}, {"relative/wt"}, {""}} {
		if d := (Options{TempDir: testTemp, CodeRoots: roots}).Classify(inRoot); d.Allow {
			t.Errorf("CodeRoots %q allowed %q", roots, inRoot)
		}
	}
	o := Options{CodeRoots: []string{"/elsewhere", testRoot + "/"}}
	if d := o.Classify(inRoot); !d.Allow {
		t.Errorf("a root with a trailing slash: %s", d.Reason)
	}
	if d := o.Classify("go test " + testRoot + "/x_test.go"); !d.Allow {
		t.Errorf("a file in a root: %s", d.Reason)
	}
	if d := o.Classify("cat /etc/hosts && grep -r x /usr/include"); !d.Allow {
		t.Errorf("tools that read are not limited to the roots: %s", d.Reason)
	}
}

func TestXargsRunsOnlyPlainReaders(t *testing.T) {
	for _, cmd := range []string{"xargs cat", "xargs grep -n x", "ls | xargs wc -l", "xargs git log -1 --", "xargs /usr/bin/head -1"} {
		if d := session.Classify(cmd); !d.Allow {
			t.Errorf("%q refused: %s", cmd, d.Reason)
		}
	}
	for _, cmd := range []string{"xargs git", "printf push | xargs git", "xargs git log", "xargs git push --", "xargs git --",
		"xargs find", "xargs awk", "xargs rg", "xargs sort", "xargs gh", "xargs sed", "xargs uniq", "xargs tree", "xargs yq", "xargs tar",
		"xargs printf", "xargs test"} {
		if d := session.Classify(cmd); d.Allow {
			t.Errorf("%q allowed", cmd)
		}
	}
}

func TestVerifyModeRefusesZshBlocksHidingGit(t *testing.T) {
	verify := Options{Verify: true}
	for _, cmd := range []string{"if [[ -n x ]] git push", "{ ls } always { git push }", "while [[ -z $d ]] { gh pr merge 1 }"} {
		if d := verify.Classify(cmd); d.Allow {
			t.Errorf("verify mode allowed %q", cmd)
		}
	}
	for _, cmd := range []string{"cd $TMPDIR && bash x.sh", "go run $TMPDIR/x.go", "ls | xargs go run"} {
		if d := verify.Classify(cmd); !d.Allow {
			t.Errorf("verify mode is unchanged for temp; refused %q: %s", cmd, d.Reason)
		}
	}
}

func TestShortLettersStopAtTheFirstValue(t *testing.T) {
	for word, want := range map[string]struct {
		letters string
		glued   bool
	}{
		"-t": {"t", false}, "-0tn1": {"0tn", true}, "-tI": {"tI", false}, "-I{}": {"I", true}, "-nIx": {"n", true},
	} {
		letters, glued := shortLetters(word, "nI")
		if letters != want.letters || glued != want.glued {
			t.Errorf("%q: %q %v, want %q %v", word, letters, glued, want.letters, want.glued)
		}
	}
}

func TestAbbreviationsOfLongOptions(t *testing.T) {
	for _, a := range []string{"--upload-pack", "--upl", "--u=x", "--upload-pack=sh"} {
		if !abbreviates(a, "upload-pack") {
			t.Errorf("%q should abbreviate --upload-pack", a)
		}
	}
	for _, a := range []string{"--", "-u", "--upload-packs", "--unified", "upload-pack"} {
		if abbreviates(a, "upload-pack") {
			t.Errorf("%q does not abbreviate --upload-pack", a)
		}
	}
	if hasLong([]string{"--", "--upl"}, "upload-pack") {
		t.Error("an option after -- is an operand")
	}
}

func TestVerifyModeRefusesGitTransportPrograms(t *testing.T) {
	verify := Options{Verify: true}
	for _, cmd := range []string{"git ls-remote --upload-pack='sh -c x' .", "git ls-remote --upl=x .", "git grep --open x"} {
		if d := verify.Classify(cmd); d.Allow {
			t.Errorf("verify mode allowed %q", cmd)
		}
	}
}
