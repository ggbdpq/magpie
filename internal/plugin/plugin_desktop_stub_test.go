package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A desktop app's sign-in kept as a marker ({source: "desktop"}, no tokens
// of its own) that shares a uid with a sign-in made after it goes: the
// tokenless stub is superseded, and one account is what the file holds, so
// a plugin that takes one key as one account (and finds the stub first) no
// longer sees two rows for one uid (#8145). The account keeps the name the
// desktop app gave it, as one renamed keeps its account id (#4473).
func TestPluginDesktopStubYieldsToSignInOfSameUID(t *testing.T) {
	sandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("testdata/fake/index.js")
	if _, err := Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	// the desktop app's sign-in, as the built-in moving to the plugin
	// keeps it: a marker with no tokens, named as the desktop app names
	// the account, uid beside it
	stub := map[string]any{
		"fakeco": map[string]any{
			"type":      "oauth",
			"source":    "desktop",
			"access":    "",
			"refresh":   "",
			"expires":   0,
			"accountId": "Foo@fake",
			"uid":       "u1",
		},
	}
	b, _ := json.Marshal(stub)
	if err := os.MkdirAll(filepath.Dir(AuthPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(AuthPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Authorize(ctx, "fakeco", 1, map[string]string{"where": "work", "team": "foo/u1"}, NewAccount)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Finish(ctx, a.Session, "good"); err != nil {
		t.Fatal(err)
	}
	saved := func() map[string]map[string]any {
		t.Helper()
		var m map[string]map[string]any
		b, err := os.ReadFile(AuthPath())
		if err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(b, &m)
		return m
	}
	m := saved()
	// one key for one account: the tokenless desktop stub went
	if len(m) != 1 {
		t.Errorf("plugin-auth.json holds %d accounts for one uid: the tokenless desktop stub stayed beside the signed-in account: %v", len(m), m)
		return
	}
	r := m["fakeco"]
	if r == nil {
		t.Errorf("the signed-in account is not kept at the provider's own key: %v", m)
		return
	}
	if r["refresh"] != "r-foo/u1" || r["uid"] != "u1" {
		t.Errorf("the signed-in account's tokens were not kept: %v", r)
	}
	if r["accountId"] != "Foo@fake" {
		t.Errorf("the account lost the name the desktop app gave it: %v", r)
	}
}

// A desktop stub of another uid stays: only the stub the sign-in
// supersedes (the same account) goes. And a desktop stub that somehow
// carries tokens is nobody's to drop: it stays too.
func TestPluginDesktopStubOfOtherUIDStays(t *testing.T) {
	sandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("testdata/fake/index.js")
	if _, err := Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	stub := map[string]any{
		"fakeco": map[string]any{
			"type":      "oauth",
			"source":    "desktop",
			"access":    "",
			"refresh":   "",
			"expires":   0,
			"accountId": "Foo@fake",
			"uid":       "other",
		},
	}
	b, _ := json.Marshal(stub)
	if err := os.MkdirAll(filepath.Dir(AuthPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(AuthPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Authorize(ctx, "fakeco", 1, map[string]string{"where": "work", "team": "foo/u1"}, NewAccount)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Finish(ctx, a.Session, "good"); err != nil {
		t.Fatal(err)
	}
	var m map[string]map[string]any
	b, err = os.ReadFile(AuthPath())
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(b, &m)
	if len(m) != 2 {
		t.Errorf("the desktop stub of another uid went: %v", m)
	}
}
