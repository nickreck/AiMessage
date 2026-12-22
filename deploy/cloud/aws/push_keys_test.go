package aws

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// fakeAWS is an aws command that logs its arguments, keeps what put-parameter reads from its
// standard input, and answers get-parameters with FAKE_<name> from its environment, or None.
// FAKE_AWS_DELETE=denied or =broken makes delete-parameters fail.
const fakeAWS = `#!/bin/bash
printf '%s\n' "$*" >>"$FAKE_AWS_LOG"
case $2 in
put-parameter) cat >>"$FAKE_AWS_STDIN" ;;
delete-parameters)
	case ${FAKE_AWS_DELETE:-} in
	denied) echo "An error occurred (AccessDeniedException) when calling the DeleteParameters operation" >&2; exit 254 ;;
	broken) echo "Could not connect to the endpoint URL" >&2; exit 255 ;;
	esac
	;;
get-parameters)
	while [ $# -gt 0 ]; do
		[ "$1" = --names ] && name=$2
		shift
	done
	var=FAKE_${name##*/}
	printf '%s\n' "${!var:-None}"
	;;
esac
`

// keysRun is one run of push-keys.sh against the fake aws.
type keysRun struct {
	out, args, stdin string
	err              error
}

func runPushKeys(t *testing.T, env []string, args ...string) keysRun {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "aws"), []byte(fakeAWS), 0o755); err != nil {
		t.Fatal(err)
	}
	log, stdin := filepath.Join(dir, "args"), filepath.Join(dir, "stdin")
	cmd := exec.Command("bash", append([]string{"./push-keys.sh"}, args...)...)
	cmd.Env = append([]string{"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + dir, "AWS_REGION=us-east-2",
		"FAKE_AWS_LOG=" + log, "FAKE_AWS_STDIN=" + stdin}, env...)
	out, err := cmd.CombinedOutput()
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(b)
	}
	return keysRun{string(out), read(log), read(stdin), err}
}

const testP8 = "-----BEGIN PRIVATE KEY-----\nMIGTAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBHkwdwIBAQQg\n-----END PRIVATE KEY-----"

// The secrets go to Parameter Store as SecureStrings through aws's standard input, never its
// command line or the output.
func TestPushKeysStore(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	r := runPushKeys(t, []string{"GUILD_CLOUD_APNS_KEY=" + testP8, "GUILD_CLOUD_APNS_KEY_ID=KEYID12345", "GUILD_CLOUD_APNS_TEAM_ID=TEAMID6789"}, "store")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.out)
	}
	for _, secret := range []string{"MIGTAgEA", "KEYID12345", "TEAMID6789"} {
		if strings.Contains(r.args, secret) || strings.Contains(r.out, secret) {
			t.Errorf("%s is on a command line or in the output:\n%s\n%s", secret, r.args, r.out)
		}
	}
	if got := strings.Count(r.args, "ssm put-parameter --region us-east-2 --cli-input-json file:///dev/stdin"); got != 3 {
		t.Errorf("%d put-parameter calls, want 3:\n%s", got, r.args)
	}
	for _, want := range []string{
		`"Name": "/guild-cloud/apns/GUILD_CLOUD_APNS_KEY"`,
		`"Value": "-----BEGIN PRIVATE KEY-----\nMIGTAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBHkwdwIBAQQg\n-----END PRIVATE KEY-----"`,
		`"Name": "/guild-cloud/apns/GUILD_CLOUD_APNS_TEAM_ID"`, `"Value": "TEAMID6789"`,
		`"Type": "SecureString"`, `"Overwrite": true`,
	} {
		if !strings.Contains(r.stdin, want) {
			t.Errorf("put-parameter input lacks %s:\n%s", want, r.stdin)
		}
	}
	if !strings.Contains(r.out, "Push notifications are on.") {
		t.Errorf("output %q", r.out)
	}
}

// With no secret set the deploy calls nothing, so it needs no Parameter Store access while push
// is off.
func TestPushKeysStoreWithNoSecrets(t *testing.T) {
	r := runPushKeys(t, []string{"GUILD_CLOUD_APNS_KEY=", "GUILD_CLOUD_APNS_KEY_ID="}, "store")
	if r.err != nil || r.args != "" || !strings.Contains(r.out, "Push secrets not set, push stays off.") {
		t.Errorf("%v, aws called with %q, output %q", r.err, r.args, r.out)
	}
}

// With some secrets set, an empty one deletes its parameter, which keeps push off. Credentials
// that may not delete are a warning; any other failure fails the deploy.
func TestPushKeysStoreWithSomeSecrets(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	some := []string{"GUILD_CLOUD_APNS_KEY=" + testP8, "GUILD_CLOUD_APNS_KEY_ID="}
	r := runPushKeys(t, some, "store")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.out)
	}
	for _, want := range []string{
		"ssm delete-parameters --region us-east-2 --names /guild-cloud/apns/GUILD_CLOUD_APNS_KEY_ID\n",
		"ssm delete-parameters --region us-east-2 --names /guild-cloud/apns/GUILD_CLOUD_APNS_TEAM_ID\n",
	} {
		if !strings.Contains(r.args, want) {
			t.Errorf("no %q in:\n%s", want, r.args)
		}
	}
	if strings.Count(r.args, "put-parameter") != 1 || !strings.Contains(r.out, "Push notifications are off.") {
		t.Errorf("args:\n%s\noutput: %s", r.args, r.out)
	}

	r = runPushKeys(t, append(some, "FAKE_AWS_DELETE=denied"), "store")
	if r.err != nil || !strings.Contains(r.out, "warning: not allowed to delete /guild-cloud/apns/GUILD_CLOUD_APNS_KEY_ID") {
		t.Errorf("denied delete: %v\n%s", r.err, r.out)
	}
	r = runPushKeys(t, append(some, "FAKE_AWS_DELETE=broken"), "store")
	if r.err == nil || !strings.Contains(r.out, "Could not connect") {
		t.Errorf("broken delete: %v\n%s", r.err, r.out)
	}
}

// envFileRun runs env-file into a fresh folder as the current user, and returns the folder.
func envFileRun(t *testing.T, env ...string) (string, keysRun) {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	return dir, runPushKeys(t, env, "env-file", dir, u.Username)
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func checkMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
		t.Errorf("%s: mode %v, %v; want %v", path, st.Mode(), err, want)
	}
}

// The host writes the key to its own file and names it in the environment file beside the key id
// and team id, so no environment value spans lines. Both files are private.
func TestPushKeysEnvFile(t *testing.T) {
	dir, r := envFileRun(t, "FAKE_GUILD_CLOUD_APNS_KEY="+testP8, "FAKE_GUILD_CLOUD_APNS_KEY_ID=KEYID12345",
		"FAKE_GUILD_CLOUD_APNS_TEAM_ID=TEAMID6789")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.out)
	}
	keyFile := filepath.Join(dir, "apns.p8")
	want := "GUILD_CLOUD_APNS_KEY_FILE=" + keyFile + "\nGUILD_CLOUD_APNS_KEY_ID=KEYID12345\nGUILD_CLOUD_APNS_TEAM_ID=TEAMID6789\n"
	if got := readText(t, filepath.Join(dir, "push.env")); got != want {
		t.Errorf("push.env\n%s\nwant\n%s", got, want)
	}
	if got := readText(t, keyFile); got != testP8+"\n" {
		t.Errorf("apns.p8 = %q", got)
	}
	checkMode(t, filepath.Join(dir, "push.env"), 0o600)
	checkMode(t, keyFile, 0o600)
	if strings.Contains(r.out, "MIGTAgEA") || strings.Contains(r.out, "TEAMID6789") {
		t.Errorf("the output holds a secret: %s", r.out)
	}
	if !strings.Contains(r.args, "ssm get-parameters --region us-east-2 --with-decryption --names /guild-cloud/apns/GUILD_CLOUD_APNS_KEY_ID") {
		t.Errorf("args:\n%s", r.args)
	}
}

// A key no longer in Parameter Store is removed from the host, and push.env no longer names it.
func TestPushKeysEnvFileWithoutAKey(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "apns.p8"), []byte("old key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runPushKeys(t, []string{"FAKE_GUILD_CLOUD_APNS_TEAM_ID=TEAMID6789"}, "env-file", dir, u.Username)
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.out)
	}
	if got := readText(t, filepath.Join(dir, "push.env")); got != "GUILD_CLOUD_APNS_TEAM_ID=TEAMID6789\n" {
		t.Errorf("push.env = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "apns.p8")); !os.IsNotExist(err) {
		t.Errorf("the old key file is still there: %v", err)
	}
}

// An id that is not letters and digits is refused, and the files stay as they were.
func TestPushKeysEnvFileRefusesOddIds(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"it's", `back\slash`, "two words", "line\nbreak"} {
		dir := t.TempDir()
		for name, text := range map[string]string{"push.env": "before\n", "apns.p8": "old key\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r := runPushKeys(t, []string{"FAKE_GUILD_CLOUD_APNS_KEY=" + testP8, "FAKE_GUILD_CLOUD_APNS_KEY_ID=" + value},
			"env-file", dir, u.Username)
		if r.err == nil || !strings.Contains(r.out, "is not only letters and digits") {
			t.Errorf("%q: %v %s", value, r.err, r.out)
		}
		for name, text := range map[string]string{"push.env": "before\n", "apns.p8": "old key\n"} {
			if got := readText(t, filepath.Join(dir, name)); got != text {
				t.Errorf("%q: %s became %q", value, name, got)
			}
		}
		if left, _ := filepath.Glob(filepath.Join(dir, "*.*.*")); len(left) > 0 {
			t.Errorf("%q: left %v behind", value, left)
		}
	}
}

func TestPushKeysUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"load"}, {"env-file"}, {"env-file", t.TempDir()}} {
		if r := runPushKeys(t, nil, args...); r.err == nil || r.args != "" {
			t.Errorf("%v: %v, aws called with %q", args, r.err, r.args)
		}
	}
}

// The deploy carries the keys end to end: the deploy jobs alone get the secrets, deploy.sh stores
// them and ships push-keys.sh, host-setup.sh writes the file the service unit reads.
func TestPushKeysAreWiredThrough(t *testing.T) {
	byName := jobs(t, string(readFile(t, workflowPath)))
	for name, job := range byName {
		has := strings.Contains(job, "GUILD_CLOUD_APNS_KEY: ${{ secrets.GUILD_CLOUD_APNS_KEY }}\n") &&
			strings.Contains(job, "GUILD_CLOUD_APNS_KEY_ID: ${{ secrets.GUILD_CLOUD_APNS_KEY_ID }}\n") &&
			strings.Contains(job, "GUILD_CLOUD_APNS_TEAM_ID: ${{ secrets.GUILD_CLOUD_APNS_TEAM_ID }}\n")
		if deploy := strings.HasPrefix(name, "deploy-"); has != deploy || !deploy && strings.Contains(job, "APNS") {
			t.Errorf("%s: gets the push secrets = %v, want %v", name, has, deploy)
		}
	}
	deploy := string(readFile(t, "deploy.sh"))
	for _, want := range []string{`"$here/push-keys.sh" store`, `"$here/host-setup.sh" "$here/push-keys.sh"`,
		"host-setup.sh push-keys.sh; do", `\($volume) \($region)`} {
		if !strings.Contains(deploy, want) {
			t.Errorf("deploy.sh lacks %s", want)
		}
	}
	if strings.Index(deploy, `push-keys.sh" store`) < strings.Index(deploy, "tofu_here apply") ||
		strings.Index(deploy, `push-keys.sh" store`) > strings.Index(deploy, "aws ssm send-command") {
		t.Error("deploy.sh must store the keys after applying and before the host installs the release")
	}
	host := string(readFile(t, "host-setup.sh"))
	write := strings.Index(host, `AWS_REGION=$region bash "$src/push-keys.sh" env-file /etc/guild-cloud "$user"`)
	if write < 0 || write > strings.Index(host, `point_at "$release"`) {
		t.Error("host-setup.sh must write the push keys into /etc/guild-cloud before the release goes live")
	}
	if !strings.Contains(host, `install -d -m 750 -o root -g "$user" /etc/guild-cloud`) {
		t.Error("/etc/guild-cloud must be root's, with the service's group able to reach its key file")
	}
	if unit := string(readFile(t, "guild-cloud.service")); !strings.Contains(unit, "\nEnvironmentFile=-/etc/guild-cloud/push.env\n") {
		t.Error("guild-cloud.service does not read /etc/guild-cloud/push.env")
	}
}

func TestHostSetupRefusesABadRegion(t *testing.T) {
	cmd := exec.Command("bash", "./host-setup.sh", t.TempDir(), strings.Repeat("a1", 20), "vol-0abc", "us-east-2; reboot")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "not a region") {
		t.Errorf("%v: %s", err, out)
	}
}
