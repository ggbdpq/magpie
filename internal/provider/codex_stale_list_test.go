package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

// A saved Codex account's per-account model list is kept by its name
// alone, so it can be older than its plan: a lapsed account's list kept
// three models, and after the account upgraded, the stale list left it
// out of every model the plan had gained — unlisted — while failover
// went on asking the account that was spent (#8198). Switching to the
// account takes its stale list off: without a list the account is taken
// to serve its plan, and its list is asked for again.
func TestCodexSwitchTakesTheAccountOffItsStaleList(t *testing.T) {
	home := signIn(t) // me@example.com signed in
	rememberLogins(true)
	dir := filepath.Join(home, ".codex")
	// work@example.com signed in beside it, since upgraded: its plan now
	// serves gpt-6.2-sol, which the list saved under its name does not
	writeFile(t, filepath.Join(dir, "auth.json"), map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": "work@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "prolite", "chatgpt_account_id": "acct-work"}}),
			"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())}),
			"refresh_token": "r-work", "account_id": "acct-work",
		},
	})
	rememberLogins(true) // both saved, work in use
	// back on me, work saved and on: magpie can sign work in
	writeFile(t, filepath.Join(dir, "auth.json"), map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": "me@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "pro", "chatgpt_account_id": "acct-1"}}),
			"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())}),
			"refresh_token": "r", "account_id": "acct-1",
		},
	})
	rememberLogins(true)

	if err := catalog.SaveLiveAsked(accountModels("codex", "work@example.com"), CodexBase, "",
		[]catalog.Model{{ID: "gpt-5.5"}, {ID: "gpt-6-luna"}, {ID: "gpt-6.1"}}); err != nil {
		t.Fatal(err)
	}
	acct := &Account{Agent: "codex", User: "work@example.com"}
	if acct.Lists("gpt-6.2-sol") {
		t.Fatal("precondition: work@example.com's stale list leaves gpt-6.2-sol out")
	}
	if _, err := switchSavedLogin("codex", "work@example.com"); err != nil {
		t.Fatal(err)
	}
	if !acct.Lists("gpt-6.2-sol") {
		t.Fatalf("work@example.com kept its stale list through the switch: gpt-6.2-sol unlisted, left unasked while the spent account answered 429, want the account taken to serve its plan")
	}
}

// Nor does the gateway's relist see the stale list: it gates on the
// shared list's fetch, which a switch to the account doesn't move, so a
// manually signed-in account whose own list predates its plan stayed
// unlisted across restarts (#8198). The relist reads the active
// account's own list's age.
func TestRelistAsksTheActiveAccountsOwnStaleList(t *testing.T) {
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	newFetches.Lock()
	newFetches.m = map[string]time.Time{}
	newFetches.Unlock()

	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/codex/models" {
			w.WriteHeader(404)
			return
		}
		asked.Add(1)
		w.Write(codexListOf("gpt-6.1-sol", "gpt-6-astra", "gpt-6.1-terra", "gpt-6-luna"))
	}))
	defer srv.Close()
	codexListedAt(t, srv.URL)
	codexSignedIn(t, home) // me@example.com (pro), active

	FetchNew(5 * time.Second)
	// the list the account signed in with now is older than its plan:
	// three models, fetched a month before the upgrade added terra
	key := accountModels("codex", "me@example.com")
	backdate := func() {
		b, err := os.ReadFile(catalog.LivePath(key))
		if err != nil {
			t.Fatal(err)
		}
		var f map[string]any
		if json.Unmarshal(b, &f) != nil {
			t.Fatal(err)
		}
		f["fetched"] = time.Now().Add(-30 * 24 * time.Hour).Format(time.RFC3339Nano)
		f["models"] = []map[string]any{{"id": "gpt-6.1-sol"}, {"id": "gpt-6-astra"}, {"id": "gpt-6-luna"}}
		b, _ = json.Marshal(f)
		if err := os.WriteFile(catalog.LivePath(key), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	backdate()
	if _, at, ok := catalog.Live(key); !ok || time.Since(at) < 24*time.Hour {
		t.Fatal("precondition: the account's own list is not the stale one")
	}

	got := relistAccounts(context.Background(), time.Now())
	if !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("the account signed in to kept its list fetched before its plan changed: relist asked %v, want codex, so the list says what the plan serves", got)
	}
	if ms, _, ok := catalog.Live(key); !ok || !slices.ContainsFunc(ms, func(m catalog.Model) bool { return m.ID == "gpt-6.1-terra" }) {
		t.Fatalf("the account's own list was not asked for again: %+v", ms)
	}
}
