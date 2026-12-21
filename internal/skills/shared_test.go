package skills

import (
	"errors"
	"strings"
	"testing"
)

func TestSharedSecretsAreKeptApartFromTheOwners(t *testing.T) {
	f := &fakeSecurity{t: t, items: map[string]string{}}
	k := NewKeychainWith(f.run)
	if err := k.Set("github", "TOKEN", "the-owners-token"); err != nil {
		t.Fatal(err)
	}
	app := SharedSecrets(k, "acme/app", "github")
	if _, err := app.Get("github", "TOKEN"); !errors.Is(err, ErrNotSet) {
		t.Fatalf("a shared skill with the owner's skill's id read %v", err)
	}
	if err := app.Set("github", "TOKEN", "apps-token"); err != nil {
		t.Fatal(err)
	}
	if v := f.items["Guild skill shared acme/app github\x00TOKEN"]; v != "apps-token" {
		t.Fatalf("items %v", f.items)
	}
	site := SharedSecrets(k, "acme/site", "github")
	if _, err := site.Get("github", "TOKEN"); !errors.Is(err, ErrNotSet) {
		t.Fatalf("another repo's skill of that id read %v", err)
	}
	if v, err := k.Get("github", "TOKEN"); v != "the-owners-token" || err != nil {
		t.Fatalf("the owner's own: %q %v", v, err)
	}
	// Skills that are not shared keep the owner's secrets.
	if v, err := app.Get("other", "TOKEN"); !errors.Is(err, ErrNotSet) || v != "" {
		t.Fatalf("%q %v", v, err)
	}
	if err := app.Set("mine", "KEY", "v"); err != nil || f.items["Guild skill mine\x00KEY"] != "v" {
		t.Fatalf("a skill not shared: %v %v", err, f.items)
	}
	if err := app.Delete("github", "TOKEN"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.items["Guild skill shared acme/app github\x00TOKEN"]; ok {
		t.Fatal("not deleted")
	}
	if v, _ := k.Get("github", "TOKEN"); v != "the-owners-token" {
		t.Fatal("deleting the shared secret touched the owner's")
	}
}

func TestSharedKeyHasNoEarlierName(t *testing.T) {
	f := &fakeSecurity{t: t, items: map[string]string{"AiMessage skill shared acme/app db\x00K": "planted"}}
	k := NewKeychainWith(f.run)
	if _, err := k.Get(SharedSkillKey("acme/app", "db"), "K"); !errors.Is(err, ErrNotSet) {
		t.Fatalf("read %v", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls %v", f.calls)
	}
}

func TestSharedResolverNeverReadsTheEnvironmentOrTheOwnersSecrets(t *testing.T) {
	base := NewMemStore()
	_ = base.Set("gh", "TOKEN", "the-owners-token")
	_ = base.Set(SharedSkillKey("acme/app", "gh"), "TOKEN", "the-shared-token")
	getenv := func(string) string { return "the-owners-env-value" }
	r := SharedResolver(base, getenv, "acme/app", "gh")
	if _, err := r.Resolve("gh", "env:HOME_SECRET"); err == nil || !strings.Contains(err.Error(), "environment") {
		t.Fatalf("a shared skill read the environment: %v", err)
	}
	if r.IsSet("gh", "env:HOME_SECRET") {
		t.Fatal("an env: reference of a shared skill counts as set")
	}
	if v, err := r.Resolve("gh", "keychain:TOKEN"); v != "the-shared-token" || err != nil {
		t.Fatalf("keychain: resolved %q %v; want the shared namespace's", v, err)
	}
	// The owner's own skills resolve as ever, the environment too.
	if v, err := r.Resolve("mine", "env:HOME_SECRET"); v != "the-owners-env-value" || err != nil {
		t.Fatalf("the owner's skill: %q %v", v, err)
	}
	if v, err := (Resolver{Store: base, Getenv: getenv}).Resolve("gh", "keychain:TOKEN"); v != "the-owners-token" || err != nil {
		t.Fatalf("the owner's skill gh: %q %v", v, err)
	}
}
