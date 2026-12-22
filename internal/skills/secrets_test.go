package skills

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// fakeSecurity stands in for /usr/bin/security: it keeps items by service and account and
// records every call's arguments and standard input.
type fakeSecurity struct {
	t      *testing.T
	items  map[string]string // service + "\x00" + account → value
	calls  [][]string
	stdins []string
}

func (f *fakeSecurity) run(stdin, name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	f.stdins = append(f.stdins, stdin)
	if name != securityBin {
		f.t.Errorf("ran %s", name)
	}
	notFound := errors.New("exit status 44: The specified item could not be found in the keychain.")
	switch args[0] {
	case "-i": // add-generic-password -U -s "svc" -a "acct" -X hex
		service, account, value := parseAdd(f.t, stdin)
		f.items[service+"\x00"+account] = value
		return "", nil
	case "find-generic-password":
		if v, ok := f.items[args[2]+"\x00"+args[4]]; ok {
			return v + "\n", nil
		}
		return "", notFound
	case "delete-generic-password":
		key := args[2] + "\x00" + args[4]
		if _, ok := f.items[key]; !ok {
			return "", notFound
		}
		delete(f.items, key)
		return "", nil
	}
	f.t.Errorf("unexpected security call %v", args)
	return "", nil
}

// parseAdd reads the service, account and value of an add-generic-password line.
func parseAdd(t *testing.T, line string) (service, account, value string) {
	t.Helper()
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), "add-generic-password -U -s ")
	if !ok {
		t.Fatalf("unexpected security input %q", line)
	}
	quoted := func() string {
		end := strings.Index(rest[1:], `"`) + 1
		v := rest[1:end]
		rest = strings.TrimSpace(rest[end+1:])
		return v
	}
	service = quoted()
	rest = strings.TrimPrefix(rest, "-a ")
	account = quoted()
	raw, err := hex.DecodeString(strings.TrimPrefix(rest, "-X "))
	if err != nil {
		t.Fatalf("value not hex: %q", line)
	}
	return service, account, string(raw)
}

func TestServiceKeychainUsesItsServiceForEveryCall(t *testing.T) {
	f := &fakeSecurity{t: t, items: map[string]string{}}
	k := NewKeychainServiceWith("Guild cloud", f.run)
	const value = `{"token":"ghu_supersecretvalue","refresh":"ghr_alsosecret"}`

	if _, err := k.Get("token"); !errors.Is(err, ErrNotSet) {
		t.Fatalf("missing item: %v", err)
	}
	if err := k.Set("token", value); err != nil {
		t.Fatal(err)
	}
	if got, err := k.Get("token"); err != nil || got != value {
		t.Fatalf("get %q %v", got, err)
	}
	if _, ok := f.items["Guild cloud\x00token"]; !ok || len(f.items) != 1 {
		t.Fatalf("items %v, want one under service Guild cloud", f.items)
	}
	if err := k.Delete("token"); err != nil {
		t.Fatal(err)
	}
	if err := k.Delete("token"); err != nil {
		t.Errorf("deleting a missing item: %v", err)
	}
	if len(f.items) != 0 {
		t.Errorf("items left: %v", f.items)
	}

	for i, call := range f.calls {
		args := strings.Join(call, " ")
		if strings.Contains(args, "ghu_") || strings.Contains(args, "ghr_") {
			t.Errorf("call %d carries the value in its arguments: %v", i, call)
		}
		if call[1] == "-i" {
			continue // the service of a write is checked through f.items above
		}
		if call[2] != "-s" || call[3] != "Guild cloud" {
			t.Errorf("call %d does not name service Guild cloud: %v", i, call)
		}
	}
	for _, in := range f.stdins {
		if strings.Contains(in, "ghu_") {
			t.Errorf("the value went to security unencoded: %q", in)
		}
	}
}

func TestServiceKeychainNeverReadsTheEarlierServiceName(t *testing.T) {
	f := &fakeSecurity{t: t, items: map[string]string{
		"AiMessage skill Guild cloud\x00token": "old",
		"AiMessage skill \x00token":            "old",
		"Guild skill \x00token":                "skill",
	}}
	k := NewKeychainServiceWith("Guild cloud", f.run)
	if _, err := k.Get("token"); !errors.Is(err, ErrNotSet) {
		t.Fatalf("get: %v, want ErrNotSet", err)
	}
	if len(f.calls) != 1 {
		t.Errorf("calls %v, want only the one lookup", f.calls)
	}
	if len(f.items) != 3 {
		t.Errorf("a lookup changed the items: %v", f.items)
	}
}

func TestServiceKeychainRefusesAMultiLineValue(t *testing.T) {
	f := &fakeSecurity{t: t, items: map[string]string{}}
	k := NewKeychainServiceWith("Guild cloud", f.run)
	if err := k.Set("token", "a\nb"); err == nil {
		t.Fatal("a value over two lines was stored")
	}
	if len(f.calls) != 0 {
		t.Errorf("security ran for a refused value: %v", f.calls)
	}
}
