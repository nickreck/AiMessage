package guard

import "testing"

func TestVerifyAllowsChecksTheReadOnlyGuardRefuses(t *testing.T) {
	verify := Options{Verify: true}
	for _, cmd := range []string{
		// what a reviewer needs and the read-only guard refuses
		"go run ./cmd/guild api-schema", "./scripts/preview.sh", "bash scripts/build-app.sh", "sh ./ci.sh --fast",
		"export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer && cd apps/mac && swift test --disable-sandbox",
		"DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer swift build --disable-sandbox",
		"npm install", "npm run dev &", "npx playwright test", "make deploy-preview", "python3 -c 'print(1)'",
		"curl -s http://localhost:3000/health", "wget -qO- http://127.0.0.1:8080", "kill %1", "pkill -f 'vite'",
		"go test ./... > /tmp/out.txt 2>&1", "cat <<EOF\nhello\nEOF", "rm -rf node_modules/.cache", "mkdir -p /tmp/x",
		"go test $(go list ./internal/...)", "echo `date`", "env -u GOFLAGS go test ./...", "env FOO=1 BAR=2 ./run",
		"FOO=bar", "source .env.example && echo $FOO", "sleep 2; curl -fsS localhost:5173",
		// still fine: read-only git and gh
		"git log --oneline -5", "git diff main...HEAD", "gh pr view 12", "gh pr diff", "gh run view 99 --log", "gh --version",
	} {
		if d := verify.Classify(cmd); !d.Allow {
			t.Errorf("verify mode refused %q: %s", cmd, d.Reason)
		}
	}
}

func TestVerifyStillRefusesHistoryRemotesAndTheDaemon(t *testing.T) {
	verify := Options{Verify: true}
	for _, cmd := range []string{
		"git commit -am x", "git push", "git push origin HEAD", "git checkout -b x", "git reset --hard HEAD~1",
		"git merge main", "git rebase main", "git -c core.hooksPath=/tmp log", "go test ./... && git push",
		"bash -c 'git commit -m x'", "sh -c \"git push\"", "eval 'git push'", "env git push", "timeout 5 git push",
		"echo $(git push)", "cat <(git stash)", "ls `gh pr merge 1`",
		"gh pr create --fill", "gh pr merge 3", "gh api -X POST repos/x/y/issues", "gh pr comment 1 -b hi", "gh release create v1",
		"guild ls", "/usr/local/bin/guild hook x", "curl --unix-socket ~/.guild/guild.sock http://x/v1/sessions",
		"echo $(cat ~/.guild/guild.sock)", "sudo make install", "open -a Terminal .", "osascript -e 'beep'",
		"launchctl load x.plist", "ssh host ls", "scp a host:b", "$CMD push",
	} {
		if d := verify.Classify(cmd); d.Allow {
			t.Errorf("verify mode allowed %q", cmd)
		}
	}
}

func TestVerifyModeDoesNotLoosenTheReadOnlyGuard(t *testing.T) {
	for _, cmd := range []string{"python3 -c 'print(1)'", "/opt/x/preview.sh", "export FOO=/x", "npm install", "echo hi > f", "rm -rf node_modules/.cache"} {
		if d := Classify(cmd); d.Allow {
			t.Errorf("the read-only guard allowed %q", cmd)
		}
	}
}
