package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/plugin"
)

// copilotModelsReply is Copilot's /models reply listing ids, each a
// picker-offered chat model.
func copilotModelsReply(ids ...string) []byte {
	data := []map[string]any{}
	for _, id := range ids {
		data = append(data, map[string]any{
			"id":                    id,
			"model_picker_enabled": true,
			"capabilities":          map[string]any{"type": "chat"},
		})
	}
	b, _ := json.Marshal(map[string]any{"data": data})
	return b
}

// #10576: two Copilot accounts on, A active, B's list 19 hours old and the
// only one holding a model X. Fetch models again asked A and joined the
// accounts' lists, but B's list was reused, the day's say keeping it: X
// stayed selectable and advertised to agents off a snapshot nobody had
// asked for. The user's own refresh asks every account on's list again;
// a listing magpie begins itself keeps the day's say.
func TestCopilotUserRefreshAsksSavedAccountsAgain(t *testing.T) {
	signIn(t)
	os.RemoveAll(copilotCLIHome()) // no CLI sign-in
	resetCopilotState()
	t.Cleanup(resetCopilotState)
	copilotLoginList()

	var mu sync.Mutex
	askedB, bServes := 0, []string{"auto-b", "x-only-b"}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") {
		case "sessB":
			askedB++
			w.Write(copilotModelsReply(bServes...))
		default:
			w.Write(copilotModelsReply("gpt-6-luna"))
		}
	}))
	t.Cleanup(api.Close)
	sess := func(tok string) copilotSession {
		s := copilotTestSession(api.URL, false)
		s.Token = tok
		return s
	}
	copilotMu.Lock()
	copilotSessions = map[string]copilotSession{"gho_x": sess("sessA"), "gho_b": sess("sessB")}
	copilotMu.Unlock()

	if err := addCopilotLogin("second", "Pro+", "gho_b", ""); err != nil {
		t.Fatal(err)
	}
	bUser := CopilotAccountName("second", "")
	bKey := accountModels("copilot", bUser)

	// B's own list, asked once through its sign-in and saved; X only B
	// serves is in it
	msB, err := copilotModels(context.Background(), copilotApp{User: bUser, Token: "gho_b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(bKey, copilotBase, msB); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	n0 := askedB // the seed's own ask
	mu.Unlock()

	// 19 hours on, short of the day's say, and no account asked since
	realNow := copilotSavedNow
	copilotSavedNow = func() time.Time { return realNow().Add(19 * time.Hour) }
	t.Cleanup(func() { copilotSavedNow = realNow })
	copilotSavedAsked.Lock()
	copilotSavedAsked.m = map[string]time.Time{}
	copilotSavedAsked.Unlock()

	// the provider as the editor serves it: A's sign-in, the accounts'
	// lists joined
	p := copilotProvider(copilotApp{User: "octocat", Token: "gho_x"}, "Pro")

	// a listing magpie begins itself: the 19-hour list is kept, X is
	// served off it still
	if _, _, err := p.Refetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	n := askedB
	mu.Unlock()
	if n != n0 {
		t.Fatalf("the background listing asked B's /models %d times; a list 19 hours old is kept until a day has passed", n-n0)
	}
	liveB, _, ok := catalog.LiveShared(bKey)
	if !ok || !slices.ContainsFunc(liveB, func(m catalog.Model) bool { return m.ID == "x-only-b" }) {
		t.Fatal("B's own list lost X without being asked")
	}

	// Fetch models again: the mock upstream serves X no more. B is asked
	// again whatever its list's age, and the join follows it.
	mu.Lock()
	bServes = []string{"auto-b"}
	mu.Unlock()
	ms, _, err := p.Refetch(plugin.UserRefresh(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	n = askedB
	mu.Unlock()
	if n <= n0 {
		t.Fatalf("Fetch models again asked B's list nothing; the 19-hour cache was reused and X stayed advertised")
	}
	if liveB, _, _ = catalog.LiveShared(bKey); slices.ContainsFunc(liveB, func(m catalog.Model) bool { return m.ID == "x-only-b" }) {
		t.Fatal("B's list asked again still holds X, which its upstream no longer serves")
	}
	if slices.ContainsFunc(ms, func(m catalog.Model) bool { return m.ID == "x-only-b" }) {
		t.Fatal("the accounts' lists joined still offer X after the refresh")
	}
	if !slices.ContainsFunc(ms, func(m catalog.Model) bool { return m.ID == "gpt-6-luna" }) {
		t.Fatal("A's fresh list is gone from the join")
	}
}
