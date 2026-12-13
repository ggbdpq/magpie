package provider

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

// keepSIWCList writes one ChatGPT API account's own model list as magpie
// keeps it: fetched at, and the models by id, tiers kept when given.
func keepSIWCList(t *testing.T, user string, at time.Time, ms ...map[string]any) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"fetched": at, "base": siwcAPI, "models": ms, "kinded": true})
	if err != nil {
		t.Fatal(err)
	}
	path := catalog.LivePath(accountModels(ChatGPTAPIID, user))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// #10001: two enabled workspaces of one SIWC subscription, the one in use
// fetched again by the hour's relist while the other's own list stayed days
// old: siwcTiers offers a model's tiers where every enabled account's own
// list has them, so a stale list that lacked a model OpenAI has since
// listed (gpt-6.3-astra and its priority tier) hid Fast from /v1/models
// though every workspace's upstream served it, until each account was
// fetched by hand. The provider's fetch now asks every enabled account
// behind the one in use whose own list is accountListAge old, with its own
// sign-in, and keeps its list its own: a workspace whose refreshed list
// lacks the tier hides it still, and one with a fresh own list isn't asked
// again.
func TestChatGPTAPIFetchesEnabledAccountsOwnLists(t *testing.T) {
	claudeHome(t)
	f := newFakeOpenAI(t)
	withAstra := `{"models":[
		{"slug":"gpt-6.3-astra","display_name":"GPT-6.3 Astra","visibility":"list","service_tiers":[{"id":"priority"}]},
		{"slug":"gpt-5.5","display_name":"GPT-5.5","visibility":"list"}]}`
	astraOnly := `{"models":[
		{"slug":"gpt-6.3-astra","display_name":"GPT-6.3 Astra","visibility":"list"},
		{"slug":"gpt-5.5","display_name":"GPT-5.5","visibility":"list"}]}`
	f.list = withAstra
	if st := signInVia(t, f, "oaiapp_1", same); st.State != "done" {
		t.Fatalf("first workspace %+v", st)
	}
	f.list = astraOnly
	second := signInVia(t, f, "oaiapp_2", same)
	if second.State != "done" || second.User == "me@example.com" {
		t.Fatalf("second workspace %+v", second)
	}
	// the second workspace's own list predates gpt-6.3-astra
	keepSIWCList(t, second.User, time.Now().Add(-48*time.Hour),
		map[string]any{"id": "gpt-5.5", "name": "GPT-5.5"})
	p, ok := siwcAccount()
	if !ok || p.Account == nil || p.Account.User != "me@example.com" {
		t.Fatalf("provider %+v", p)
	}

	// the workspace's upstream having stopped serving the tier: its stale
	// list asked again answers as its workspace does now, and the tier
	// stays hidden
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := siwcTiers("gpt-6.3-astra"); slices.Contains(got, "priority") {
		t.Fatalf("a workspace whose own list lacks the tier offers %v", got)
	}

	// the same workspace's upstream having come to serve it: its own list
	// asked again with its own sign-in brings the tier back to the
	// intersection, as fetching each account by hand did
	f.list = withAstra
	keepSIWCList(t, second.User, time.Now().Add(-48*time.Hour),
		map[string]any{"id": "gpt-5.5", "name": "GPT-5.5"})
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ms, _, ok := catalog.Live(accountModels(ChatGPTAPIID, second.User)); !ok ||
		!slices.ContainsFunc(ms, func(m catalog.Model) bool { return m.ID == "gpt-6.3-astra" }) {
		t.Fatal("the stale account's own list was not asked again with its own sign-in")
	}
	if got := siwcTiers("gpt-6.3-astra"); !slices.Equal(got, []string{"priority"}) {
		t.Fatalf("siwcTiers = %v, want [priority]", got)
	}

	// an own list fresh within accountListAge isn't asked again: the fetch
	// asks /v1/models for the one in use alone
	n := len(f.modelsSeen)
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := len(f.modelsSeen) - n; got != 1 {
		t.Fatalf("the next fetch asked /v1/models %d times, want 1 (the one in use's)", got)
	}
}
