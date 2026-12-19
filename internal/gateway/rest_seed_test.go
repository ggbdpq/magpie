package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

// #10497: a restart asked the account whose kept reading says its window
// is used up, and says when it starts again, first once more, paying the
// vendor's refusal, before the first reading of its own came back and
// moved it. The kept readings rest it (loadRests) as its own refusal
// would have, and the ways any such rest is lifted lift it. The account
// here is a plugin's, as the reporter's was: no window used up stops a
// plugin's account (the vendor goes on past one on the balance it holds),
// so without the rest its turn came first whatever the readings said.
func TestSeededRestsSkipAUsedUpAccountAfterRestart(t *testing.T) {
	bun := testenv.Bun(t)
	fresh(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)
	// the plugin's readings, as it tells them now (FAKE_WINDOWS)
	windows := filepath.Join(t.TempDir(), "windows.json")
	t.Setenv("FAKE_WINDOWS", windows)
	old := allowances
	allowances = provider.Allowances
	t.Cleanup(func() { allowances = old })

	var mu sync.Mutex
	var tried []string
	up := testenv.FakeVendor(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer fresh-r-")
		mu.Lock()
		tried = append(tried, who)
		mu.Unlock()
		if who == "full" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":{"message":"usage limit reached: your plan's allowance is used up"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{"role":"assistant","content":"from `+who+`"},"finish_reason":null}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer up.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	// two accounts signed in, the used-up one first in the user's order,
	// as the reporter's was: its month's window used up, with room left
	// in the next account's
	for _, team := range []string{"full", "a"} {
		st, err := provider.StartPluginSignIn("fakeco", 1, map[string]string{"where": "work", "team": team})
		if err != nil {
			t.Fatal(err)
		}
		if err := provider.SubmitSignInCallback(st.ID, "good"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	// the used-up account the agent is signed in to, the other one on
	// beside it: the user's order puts it first, as the reporter's was
	if err := provider.SwitchLogin("fakeco", "full@fake"); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetLoginOn("fakeco", "a@fake", true); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetRouting("fakeco", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	// the readings the restart kept (keepLast): the month used up at one,
	// room at the other, the reset it names weeks away
	said(t, windows, map[string]float64{"full@fake": 100, "a@fake": 20}, 20*24*time.Hour)

	// the restart: no rest in memory, and what the readings said, kept on
	// disk, is all the seed knows
	noRests()
	loadRests()
	if r, ok := restOf("fakeco@full@fake"); !ok || r.Why != failQuota || r.By != "window" {
		t.Fatalf("the kept reading of the used-up account rested nobody: %+v, ok=%v", r, ok)
	}

	s := New()
	ask := func() (int, string, []string) {
		mu.Lock()
		tried = nil
		mu.Unlock()
		code, body := postAs(t, s, "", `{"model":"fakeco/fake-1","stream":true,"messages":[{"role":"user","content":"hello"}]}`)
		mu.Lock()
		defer mu.Unlock()
		return code, body, append([]string(nil), tried...)
	}
	code, body, seen := ask()
	if code != 200 || !strings.Contains(body, `"from a"`) {
		t.Fatalf("%d %s (tried %v)", code, body, seen)
	}
	if strings.Join(seen, " ") != "a" {
		t.Fatalf("tried %v, want just a: the used-up account was asked first after the restart", seen)
	}
	// the next request is served as the first, the rest standing
	code, body, seen = ask()
	if code != 200 || !strings.Contains(body, `"from a"`) || strings.Join(seen, " ") != "a" {
		t.Fatalf("the rest didn't stand: %d %s (tried %v)", code, body, seen)
	}
}

// said writes what the plugin says of each account's windows, and waits
// for routing to have read it: each account's share, read at back's reset.
func said(t *testing.T, windows string, used map[string]float64, back time.Duration) {
	t.Helper()
	at := time.Now().Add(back).Truncate(time.Second).UTC().Format(time.RFC3339)
	ws := map[string]any{}
	for u, share := range used {
		ws[u] = []map[string]any{{"name": "Month", "used": share, "span": 30 * 86400, "resetsAt": at}}
	}
	raw, _ := json.Marshal(ws)
	if err := os.WriteFile(windows+".tmp", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(windows+".tmp", windows); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	for {
		got := provider.Allowances("plugin:fakeco")
		seen := true
		for u, share := range used {
			if f := got[u]; len(f) == 0 || f[0].Used != share {
				seen = false
			}
		}
		if seen {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("routing never read the windows: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// seedRestForTest sets the kept readings the seed goes by, clears what
// rests in memory, and answers the rest the seed took, zero when it took
// none. The account is Codex's, set not to spend its credits: one that
// spends them is benched by no window used up, so the seed rests none of
// those, whatever its readings say.
func seedRestForTest(t *testing.T, windows provider.Allowance) time.Time {
	t.Helper()
	codexSignedIn(t)
	if err := provider.SetCodexCredits("me@example.com", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { provider.SetCodexCredits("me@example.com", true) })
	old := allowances
	t.Cleanup(func() { allowances = old })
	kept := map[string]provider.Allowance{}
	if windows != nil {
		kept["me@example.com"] = windows
	}
	allowances = func(string) map[string]provider.Allowance { return kept }
	noRests()
	loadRests()
	r, ok := restOf("codex@me@example.com")
	if !ok {
		return time.Time{}
	}
	if r.Why != failQuota || r.By != "window" || r.agent != "codex" || r.user != "me@example.com" || r.Key != "codex@me@example.com" || r.Model != "" {
		t.Fatalf("the seeded rest: %+v", r)
	}
	return r.Until
}

func TestSeedRestsHoldsItsBounds(t *testing.T) {
	t.Run("not used up", func(t *testing.T) {
		if until := seedRestForTest(t, provider.Allowance{{Used: 99, Resets: time.Now().Add(time.Hour), Span: 5 * time.Hour}}); !until.IsZero() {
			t.Fatalf("an account all but used up was rested until %v", until)
		}
	})
	t.Run("reset passed", func(t *testing.T) {
		if until := seedRestForTest(t, provider.Allowance{{Used: 100, Resets: time.Now().Add(-time.Hour), Span: 5 * time.Hour}}); !until.IsZero() {
			t.Fatalf("a window that started again since was rested until %v", until)
		}
	})
	t.Run("one model's window alone", func(t *testing.T) {
		if until := seedRestForTest(t, provider.Allowance{{Used: 100, Resets: time.Now().Add(time.Hour), Span: 5 * time.Hour, Model: "opus"}}); !until.IsZero() {
			t.Fatalf("a window of single models only rested the account whole until %v", until)
		}
	})
	t.Run("nothing kept", func(t *testing.T) {
		if until := seedRestForTest(t, nil); !until.IsZero() {
			t.Fatalf("an account nothing was kept of was rested until %v", until)
		}
	})
	t.Run("the longest a quota sits out", func(t *testing.T) {
		until := seedRestForTest(t, provider.Allowance{{Used: 100, Resets: time.Now().Add(30 * 24 * time.Hour), Span: 30 * 24 * time.Hour}})
		if d := time.Until(until); d > longestQuota+2*time.Second || d < longestQuota-time.Minute {
			t.Fatalf("a reset a month away rested it %v, want about %v", d, longestQuota)
		}
	})
	t.Run("the user's own cap", func(t *testing.T) {
		codexSignedIn(t)
		if err := provider.SetCodexCredits("me@example.com", false); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { provider.SetCodexCredits("me@example.com", true) })
		if err := provider.SetLimitRestCap("codex", 30); err != nil {
			t.Fatal(err)
		}
		old := allowances
		t.Cleanup(func() { allowances = old })
		allowances = func(string) map[string]provider.Allowance {
			return map[string]provider.Allowance{"me@example.com": {{Used: 100, Resets: time.Now().Add(3 * time.Hour), Span: 5 * time.Hour}}}
		}
		noRests()
		loadRests()
		r, ok := restOf("codex@me@example.com")
		if !ok {
			t.Fatal("the used-up account was rested nobody")
		}
		if d := time.Until(r.Until); d > 30*time.Minute+2*time.Second || d < 25*time.Minute {
			t.Fatalf("a cap of half an hour ignored: rests %v", d)
		}
	})
	t.Run("a rest kept from before", func(t *testing.T) {
		codexSignedIn(t)
		if err := provider.SetCodexCredits("me@example.com", false); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { provider.SetCodexCredits("me@example.com", true) })
		old := allowances
		t.Cleanup(func() { allowances = old })
		allowances = func(string) map[string]provider.Allowance {
			return map[string]provider.Allowance{"me@example.com": {{Used: 100, Resets: time.Now().Add(3 * time.Hour), Span: 5 * time.Hour}}}
		}
		held := time.Now().Add(time.Hour)
		k := "codex@me@example.com"
		restingUntil.Lock()
		restingUntil.m[k] = held
		restingUntil.note[k] = Rest{Why: failCredit, By: "credit", Failures: 2, Until: held, Key: k}
		restingUntil.Unlock()
		loadRests()
		restingUntil.Lock()
		until := restingUntil.m[k]
		note := restingUntil.note[k]
		restingUntil.Unlock()
		if !until.Equal(held) || note.Why != failCredit || note.Failures != 2 {
			t.Fatalf("the rest kept from before was replaced: until %v, %+v", until, note)
		}
	})
	t.Run("an account turned off", func(t *testing.T) {
		codexSignedIn(t, "spare@example.com")
		if err := provider.SetLoginOn("codex", "spare@example.com", false); err != nil {
			t.Fatal(err)
		}
		old := allowances
		t.Cleanup(func() { allowances = old })
		allowances = func(string) map[string]provider.Allowance {
			reset := time.Now().Add(3 * time.Hour)
			return map[string]provider.Allowance{
				"me@example.com":    {{Used: 20, Resets: reset, Span: 5 * time.Hour}},
				"spare@example.com": {{Used: 100, Resets: reset, Span: 5 * time.Hour}},
			}
		}
		noRests()
		loadRests()
		if r, ok := restOf("codex@spare@example.com"); ok {
			t.Fatalf("an account turned off was rested: %+v", r)
		}
		if _, ok := restOf("codex@me@example.com"); ok {
			t.Fatal("an account with room was rested")
		}
	})
	t.Run("a codex account on its credits", func(t *testing.T) {
		codexSignedIn(t) // credits on, the default: a window used up doesn't stop it
		old := allowances
		t.Cleanup(func() { allowances = old })
		allowances = func(string) map[string]provider.Allowance {
			return map[string]provider.Allowance{"me@example.com": {{Used: 100, Resets: time.Now().Add(time.Hour), Span: 5 * time.Hour}}}
		}
		noRests()
		loadRests()
		if r, ok := restOf("codex@me@example.com"); ok {
			t.Fatalf("an account the user lets spend its credits was rested: %+v", r)
		}
	})
	t.Run("a reading that says it goes on credits", func(t *testing.T) {
		if until := seedRestForTest(t, provider.Allowance{{Used: 100, Resets: time.Now().Add(time.Hour), Span: 5 * time.Hour, Credits: true}}); !until.IsZero() {
			t.Fatalf("an account its reading says goes on credits was rested until %v", until)
		}
	})
	t.Run("a claude account on its extra usage", func(t *testing.T) {
		fresh(t)
		claudeInCatalog(t)
		old := allowances
		t.Cleanup(func() { allowances = old })
		allowances = func(string) map[string]provider.Allowance {
			return map[string]provider.Allowance{"a@example.com": {{Used: 100, Resets: time.Now().Add(time.Hour), Span: 5 * time.Hour}}}
		}
		noRests()
		loadRests()
		if r, ok := restOf("claude@a@example.com"); ok {
			t.Fatalf("a claude account Anthropic serves past its plan was rested: %+v", r)
		}
		// with Extra usage off, the readings hold it where its own refusal
		// would: the seed takes the rest
		if err := settings.Save(settings.Settings{ClaudeNoExtraUsage: true}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = settings.Save(settings.Settings{}) })
		noRests()
		// loadRests reads once for each file: this home's is read again
		restsLoaded.Lock()
		restsLoaded.from = map[string]bool{}
		restsLoaded.Unlock()
		loadRests()
		if r, ok := restOf("claude@a@example.com"); !ok || r.Why != failQuota || r.By != "window" {
			t.Fatalf("a claude account set not to spend extra usage rested nobody: %+v, ok=%v", r, ok)
		}
	})
}

// claudeInCatalog signs a Claude account in under the test's home, the
// way Claude Code's own files do, with a stand-in CLI that answers auth.
func claudeInCatalog(t *testing.T) {
	t.Helper()
	home := os.Getenv("HOME")
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), mustJSON(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": "tok-a", "refreshToken": "r", "expiresAt": time.Now().Add(8 * time.Hour).UnixMilli(), "subscriptionType": "max"}}), 0o600)
	os.WriteFile(filepath.Join(home, ".claude.json"), mustJSON(map[string]any{
		"oauthAccount": map[string]any{"emailAddress": "a@example.com", "accountUuid": "u-a"}}), 0o600)
	bin := t.TempDir()
	testenv.Program(t, filepath.Join(bin, "claude"), `#!/bin/sh
case "$1" in auth) echo '{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty"}';; esac
exit 0
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)
}
