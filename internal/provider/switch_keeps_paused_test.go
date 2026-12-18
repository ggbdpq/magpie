package provider

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ReneXiong on GitHub (#10602): pausing the account the agent is signed in
// to, then making another one first, turned the paused one back on — the
// switch saved the account it replaces with the one taking over's state.
// A paused account stays paused, and one stopped for a while keeps its own
// time.
func TestSwitchKeepsAPausedLoginPaused(t *testing.T) {
	home := signIn(t)
	meAuth, err := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	codexSignIn(t, home, "b@example.com", "r-b")
	bAuth, err := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	signMeIn := func() {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), meAuth, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// me@ signed in and paused till re-enabled, b@ on beside: the
	// reporter's accounts A and B
	signMeIn()
	saveLogins(t,
		savedLogin{Agent: "codex", User: "me@example.com", Auth: meAuth},
		savedLogin{Agent: "codex", User: "b@example.com", Auth: bAuth, On: true},
	)
	if err := SetLoginOn("codex", "me@example.com", false); err != nil {
		t.Fatal(err)
	}
	if l := savedOf(t, "codex", "me@example.com"); !l.Paused || l.On || l.OffUntil != "" {
		t.Fatalf("me@example.com not paused until re-enabled: %+v", l)
	}
	if _, err := switchSavedLogin("codex", "b@example.com"); err != nil {
		t.Fatal(err)
	}
	if l := savedOf(t, "codex", "me@example.com"); l.On || !l.Paused || l.OffUntil != "" {
		t.Fatalf("the switch didn't keep paused me@example.com paused: on=%v paused=%v offUntil=%q", l.On, l.Paused, l.OffUntil)
	}
	for _, r := range Logins("codex") {
		if r.User == "me@example.com" && (r.On || r.Active) {
			t.Fatalf("the paused account came back in use: %+v", r)
		}
		if r.User == "b@example.com" && !r.Active {
			t.Fatalf("b@example.com not the account signed in to: %+v", r)
		}
	}

	// one paused that is on beside too comes out of use all the same
	signMeIn()
	saveLogins(t,
		savedLogin{Agent: "codex", User: "me@example.com", Auth: meAuth, On: true, Paused: true},
		savedLogin{Agent: "codex", User: "b@example.com", Auth: bAuth, On: true},
	)
	if _, err := switchSavedLogin("codex", "b@example.com"); err != nil {
		t.Fatal(err)
	}
	if l := savedOf(t, "codex", "me@example.com"); l.On || !l.Paused {
		t.Fatalf("the switch didn't take a paused me@example.com out of use: on=%v paused=%v", l.On, l.Paused)
	}

	// and a stop for a while keeps its own time, never the other's
	until := time.Now().Add(time.Hour).Truncate(time.Second).UTC()
	signMeIn()
	saveLogins(t,
		savedLogin{Agent: "codex", User: "me@example.com", Auth: meAuth, Paused: true, OffUntil: until.Format(time.RFC3339)},
		savedLogin{Agent: "codex", User: "b@example.com", Auth: bAuth, On: true},
	)
	if _, err := switchSavedLogin("codex", "b@example.com"); err != nil {
		t.Fatal(err)
	}
	if l := savedOf(t, "codex", "me@example.com"); l.On || !l.Paused || l.OffUntil != until.Format(time.RFC3339) {
		t.Fatalf("the switch didn't keep me@example.com's stop: on=%v paused=%v offUntil=%q", l.On, l.Paused, l.OffUntil)
	}
	if live, ok := liveLogin("codex"); !ok || live.User != "b@example.com" {
		t.Fatalf("codex not signed in to b@example.com: %+v %v", live, ok)
	}
}
