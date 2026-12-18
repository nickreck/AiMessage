package guard

import (
	"strings"
	"testing"
)

func TestClassifyAllowed(t *testing.T) {
	allowed := []string{
		"ls", "ls -la internal/", "cat README.md", "head -n 20 file.go", "tail -n 5 log.txt",
		"grep -rn 'foo bar' internal", `grep -rn "a|b" .`, "rg --files", "rg -n TODO | head -5",
		"find . -name '*.go' -not -path './vendor/*'", "find . -type f -print",
		"git log --oneline -20", "git diff HEAD~1", "git diff --stat", "git show HEAD:README.md", "git status --short",
		"git blame -L1,5 file.go", "git rev-parse --git-common-dir", "git ls-files", "git branch --list", "git branch -a",
		"git branch --show-current", "git branch --contains abc123", "git tag --list", "git tag", "git stash list",
		"git -C /tmp/repo log -1", "git --no-pager log -3", "git remote -v", "git config --get user.name",
		"git worktree list", "git grep -n foo", "git merge-base main HEAD", "git for-each-ref --format='%(refname)'",
		"wc -l *.go", "sort -u names.txt", "uniq -c", "jq .name package.json", "cat package.json | jq '.scripts'",
		"echo hello", "echo 'a > b'", `echo "x;y && z"`, "printf '%s\\n' a b", "pwd", "which go", "date +%s",
		"ls 2>/dev/null", "ls > /dev/null 2>&1", "go test ./... 2>&1", "go test ./... 2>&1 | tail -20", "ls &>/dev/null",
		"cat < README.md", "diff a b",
		"go build ./...", "go build -o /dev/null ./cmd/x", "go test -race -count=1 ./internal/...", "go vet ./...",
		"go list ./...", "go version", "go env GOPATH", "go mod graph", "gofmt -l .", "gofmt -d main.go",
		"swift build", "swift test --filter Foo", "npm test", "npm run test:unit", "npm run lint", "pnpm test", "pnpm build",
		"yarn test", "pytest -x tests/", "python -m pytest", "python3 -m unittest discover", "cargo test", "cargo check",
		"cargo fmt --check", "make test", "make -j4 lint", "make build", "tsc --noEmit", "eslint src", "ruff check .",
		"golangci-lint run ./...", "dotnet test", "mvn test", "./gradlew test", "bundle exec rspec",
		"cd internal && go test ./...", "cd /tmp/x; ls", "ls && git status", "ls || true", "false || echo failed",
		"CI=1 go test ./...", "GOOS=linux GOARCH=amd64 go build ./...", "CGO_ENABLED=0 go build ./...",
		"time go test ./...", "timeout 60 go test ./...", "timeout -k 5 60 go test ./...", "env CI=1 go test ./...",
		"nice -n 10 go build ./...", "env", "/usr/bin/grep foo bar", "/opt/homebrew/bin/rg foo",
		"(cd internal && ls)", "{ ls; pwd; }", "! git diff --quiet", "ls\ngit status\n", "ls # a comment",
		"git status; git diff", "sed -n '1,20p' file.go", "sed -n '/foo/p' f", "sed 's/a/b/g' f", "sed -e 's/a/b/' -e 's/c/d/' f",
		"cat f | sed 's/x/y/'", "sed -n -e '5p;7p' f", "awk '{print $1}' f", "awk -F: '$3 == 0 {print $1}' /etc/passwd",
		"cat f | awk '{s += $1} END {print s}'", "xargs grep foo", "git ls-files | xargs wc -l", "find . -name '*.go' | xargs grep -l TODO",
		"bash -c 'ls && git status'", "sh -c \"go test ./...\"", "eval 'ls -la'", "zsh -c 'cd internal; go vet ./...'",
		"echo $HOME", "ls \"$PWD\"", "grep -n \"$PATTERN\" f", "cat 'file with spaces.txt'", "git log --format=%H",
		"git diff -- '*.go'", "go test ./... -run 'TestA|TestB'",
	}
	for _, cmd := range allowed {
		if d := Classify(cmd); !d.Allow {
			t.Errorf("Classify(%q) denied: %s", cmd, d.Reason)
		}
	}
}

func TestClassifyDenied(t *testing.T) {
	denied := []string{
		// redirects and writers
		"echo hi > file", "echo hi >> file", "cat a > b", "ls 2> err.txt", "ls &> out", "echo x >| f", "cat <<EOF\nhi\nEOF",
		"cat <<< hi", "ls >& file", "ls > /tmp/x", "echo hi |& tee f", "tee file", "ls | tee out", "cat f | tee -a g",
		"sed -i 's/a/b/' f", "sed -i.bak s/a/b/ f", "sed -ni 's/a/b/p' f", "sed --in-place s/a/b/ f", "sed 's/a/b/w out' f",
		"sed -e 's/a/b/e' f", "sed '1w out' f", "sed -f script.sed f", "sed 'a\\text' f", "sed '/x/r other' f",
		"awk '{print > \"out\"}' f", "awk 'BEGIN{system(\"rm x\")}'", "awk -f prog.awk f", "awk '{print | \"sh\"}'",
		"rm -rf x", "rm file", "mv a b", "cp a b", "touch f", "mkdir d", "chmod +x f", "chown me f", "ln -s a b", "dd if=a of=b",
		"truncate -s0 f", "patch -p1 < x.diff", "rsync -a a b", "install a b",
		"vim f", "nano f", "emacs f", "ed f", "code f", "open f",
		"sort -o out in", "sort --output=out in", "uniq in out", "yq -i '.a=1' f", "tree -o out",
		"find . -delete", "find . -exec rm {} ;", "find . -execdir cat {} ;", "find . -ok rm {} ;", "find . -fprint out",
		"xargs rm", "ls | xargs rm -f", "xargs -I{} mv {} x", "xargs", "rg --pre cat foo",
		// package installs
		"npm install", "npm i left-pad", "pnpm add x", "yarn add x", "pip install x", "pip3 install x", "brew install x",
		"gem install x", "go install ./...", "go get x", "go mod tidy", "go generate ./...", "go run main.go", "go fmt ./...",
		"go clean -cache", "cargo install x", "cargo add x", "npx something", "swift package resolve", "swift package update",
		// git
		"git add .", "git add -A", "git commit -m x", "git commit --amend", "git push", "git push origin HEAD", "git checkout main",
		"git checkout -b x", "git switch main", "git reset --hard", "git reset HEAD~1", "git restore f", "git stash",
		"git stash pop", "git stash push", "git merge x", "git rebase main", "git cherry-pick abc", "git apply p.diff",
		"git clean -fd", "git tag v1", "git tag -a v1 -m x", "git tag -d v1", "git branch newbranch", "git branch -d x",
		"git branch -D x", "git branch -m old new", "git branch -c a b", "git branch --set-upstream-to=o/m", "git pull", "git fetch",
		"git rm f", "git mv a b", "git init", "git clone x", "git remote add o url", "git remote set-url o x", "git config user.name x",
		"git config --unset user.name", "git config --add a b", "git worktree add x", "git worktree remove x", "git reflog expire --all",
		"git submodule update", "git gc", "git filter-branch", "git update-ref -d refs/heads/x", "git symbolic-ref HEAD x",
		"git -c core.pager=sh log", "git --git-dir=/x log", "git diff --output=out", "git log --output=out", "git grep -Osh foo",
		"git commit", "git format-patch -1", "git am p", "git revert HEAD", "git bisect start", "git notes add -m x",
		// daemon and CLI
		"aimessage new foo", "aimessage", "/usr/local/bin/aimessage ls", "curl --unix-socket ~/.aimessage/aimessage.sock http://x/v1/sessions",
		"curl http://x", "wget http://x", "ls ~/.aimessage/aimessage.sock", "cat /x/aimessage.sock", "echo $AIMESSAGE_SOCK",
		"nc -U sock", "xargs aimessage", "bash -c 'aimessage ls'", "env aimessage ls", "time aimessage ls", "go test ./... && aimessage ls",
		// shells and interpreters
		"sh -c 'rm x'", "bash -c 'echo hi > f'", "bash -c", "sh script.sh", "bash script.sh", "bash", "sh", "bash -s", "zsh -c 'git commit -m x'",
		"eval 'rm x'", "eval \"$X\"", "python -c 'print(1)'", "python3 -c 'open(\"f\",\"w\")'", "python script.py", "python", "node -e '1'",
		"node script.js", "perl -e 1", "ruby -e 1", "php -r 1", "./script.sh", "./run", "source env.sh", ". env.sh", "exec ls", "nohup ls",
		"bash -c 'ls; rm x'", "sh -c \"echo $(rm x)\"", "python -m http.server", "python -m pip install x", "python -m venv x",
		// substitution and expansion
		"echo $(rm x)", "echo `rm x`", "ls $(pwd)", "echo \"$(rm x)\"", "echo \"`id`\"", "cat <(ls)", "ls >(tee f)", "echo $((1+2))",
		"$CMD", "$CMD arg", "X=1 ls", "PATH=/x ls", "LD_PRELOAD=x ls", "GIT_DIR=/x git status", "GOFLAGS=-toolexec=x go build ./...",
		"NODE_OPTIONS=--require=x npm test", "FOO=bar", "CI=1", "env PATH=/x ls", "env -u X ls", "env FOO=1 sh",
		// chaining with a writer
		"ls && rm x", "ls; rm x", "ls | rm x", "ls || touch x", "ls & rm x", "ls\nrm x", "(ls; rm x)", "{ ls; rm x; }", "! rm x",
		"cd x && git commit -m y", "git log && git push", "go test ./... ; git add .", "cat f | sh", "cat f | bash", "cat f | python",
		"time rm x", "timeout 5 rm x", "nice rm x", "xargs -n1 rm", "ls | xargs -I{} sh -c 'rm {}'",
		// build/test with write flags
		"go build -o bin/app ./cmd", "go test -exec sh ./...", "go test -toolexec x ./...", "go vet -vettool=x ./...",
		"cargo fmt", "cargo clippy --fix", "tsc", "eslint --fix src", "ruff check --fix .", "ruff format .", "black .", "prettier --write .",
		"prettier .", "gofmt -w .", "gofmt -l -w .", "goimports -w .", "swiftlint --fix", "golangci-lint run --fix", "make", "make install",
		"make clean", "make -f other.mk test", "make deploy", "npm run deploy", "npm run build:publish-dev; npm publish", "npm publish",
		"npm run", "pnpm", "yarn", "yarn install", "pnpm install", "pnpm exec rm", "npm exec rm", "pip", "rake db:drop",
		// unknown and unparsable
		"", "   ", "\n", "ls 'unterminated", "ls \"unterminated", "ls \\", "ls >", "ls <", "foo", "somecmd --flag", "for f in *; do rm $f; done",
		"if true; then rm x; fi", "while true; do ls; done", "function f { rm x; }; f", "f() { rm x; }; f", "kill 1", "pkill x", "sudo ls",
		"export A=1", "osascript -e 'x'", "launchctl list", "xcodebuild", "docker run x", "kubectl delete x", "lsblk", "sleep 1000 && rm x",
	}
	for _, cmd := range denied {
		if d := Classify(cmd); d.Allow {
			t.Errorf("Classify(%q) allowed; want denied", cmd)
		} else if d.Reason == "" {
			t.Errorf("Classify(%q) denied without a reason", cmd)
		}
	}
}

func TestClassifyReasonsName(t *testing.T) {
	for cmd, want := range map[string]string{
		"rm x":                   "rm changes files",
		"git commit":             "git commit",
		"echo a > b":             "redirecting output",
		"aimessage ls":           "aimessage",
		"echo $(id)":             "substitution",
		"python -c 'x'":          "python",
		"npm install":            "npm install",
		"bash script.sh":         "script",
		"scripts/demo-env.sh up": "readonly_allow_commands",
		"bash x.sh":              "readonly_allow_commands",
		"curl http://x/y":        "network",
	} {
		d := Classify(cmd)
		if d.Allow {
			t.Errorf("%q allowed", cmd)
			continue
		}
		if !strings.Contains(strings.ToLower(d.Reason), strings.ToLower(want)) {
			t.Errorf("%q: reason %q should mention %q", cmd, d.Reason, want)
		}
	}
}

func TestExtraRunners(t *testing.T) {
	o := Options{ExtraRunners: []string{"make deploy-preview", "./scripts/ci"}}
	if d := o.Classify("make deploy-preview ENV=x"); !d.Allow {
		t.Errorf("extra runner denied: %s", d.Reason)
	}
	if d := o.Classify("./scripts/ci --fast && ls"); !d.Allow {
		t.Errorf("extra runner denied: %s", d.Reason)
	}
	if d := o.Classify("make deploy-preview > out"); d.Allow {
		t.Error("an extra runner must still obey the redirect rule")
	}
	if d := o.Classify("make deploy"); d.Allow {
		t.Error("an extra runner is a prefix match on whole words")
	}
	if d := Classify("./scripts/ci"); d.Allow {
		t.Error("the default rules must not allow an unlisted script")
	}
}

func TestNestingIsBounded(t *testing.T) {
	cmd := "ls"
	for i := 0; i < 8; i++ {
		cmd = "sh -c '" + escapeSingle(cmd) + "'"
	}
	if d := Classify(cmd); d.Allow {
		t.Error("deeply nested shells must be refused")
	}
}

func escapeSingle(s string) string {
	out := ""
	for _, c := range s {
		if c == '\'' {
			out += `'\''`
		} else {
			out += string(c)
		}
	}
	return out
}
