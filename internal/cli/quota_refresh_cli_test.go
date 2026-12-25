package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// magpie quota refresh <provider> reads that card again, as its refresh
// button on the Usage page does, and shows it alone: the other providers'
// vendors aren't asked, and a second run within 30 seconds asks nobody and
// shows what was read (#2104).
func TestQuotaRefreshReadsOneCard(t *testing.T) {
	groupsHome(t)
	for _, k := range agentenv.Vars {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	bin := t.TempDir()
	for _, name := range []string{"security", "secret-tool", "claude", "codex", "cursor-agent", "devin", "grok", "kiro-cli"} {
		testenv.Program(t, filepath.Join(bin, name), "#!/bin/sh\nexit 1\n")
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var mu sync.Mutex
	asked := map[string]int{}
	balance := map[string]string{"a": "7", "b": "9"}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/")
		mu.Lock()
		asked[id]++
		v := balance[id]
		mu.Unlock()
		fmt.Fprintf(w, `{"balance":%q}`, v)
	}))
	t.Cleanup(up.Close)
	for _, id := range []string{"a", "b"} {
		p, err := provider.Find(id)
		if err != nil {
			t.Fatal(err)
		}
		p.BalanceURL, p.BalancePath = up.URL+"/"+id, "balance"
		if err := provider.Save(*p); err != nil {
			t.Fatal(err)
		}
	}
	provider.ForgetBalances()
	count := func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		return asked[id]
	}

	out, err := stdoutOf(t, func() error { return quotaCmd([]string{"quota", "refresh", "a", "--json"}) })
	if err != nil {
		t.Fatal(err)
	}
	var qs []map[string]any
	if err := json.Unmarshal([]byte(out), &qs); err != nil {
		t.Fatal(err, out)
	}
	if len(qs) != 1 || qs[0]["provider"] != "a" || qs[0]["balance"] != "7.00" {
		t.Fatalf("refresh a showed %s", out)
	}
	if count("a") != 1 || count("b") != 0 {
		t.Fatalf("asked a %d times, b %d times; want 1 and 0", count("a"), count("b"))
	}

	// within 30 seconds: not asked again, the reading shown as it was
	mu.Lock()
	balance["a"] = "6"
	mu.Unlock()
	out, err = stdoutOf(t, func() error { return quotaCmd([]string{"quota", "refresh", "a"}) })
	if err != nil {
		t.Fatal(err)
	}
	if count("a") != 1 || !strings.Contains(out, "7.00") || strings.Contains(out, "b ") {
		t.Fatalf("a second refresh at once asked a %d times and showed\n%s", count("a"), out)
	}

	// once the 30 seconds are over, asked again
	stamps := readRefreshStamps()
	for k := range stamps {
		stamps[k] = stamps[k].Add(-quotaRefreshGap)
	}
	b, _ := json.Marshal(stamps)
	if err := os.WriteFile(refreshStampsPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = stdoutOf(t, func() error { return quotaCmd([]string{"quota", "refresh", "a"}) })
	if err != nil {
		t.Fatal(err)
	}
	if count("a") != 2 || !strings.Contains(out, "6.00") {
		t.Fatalf("after 30s asked a %d times and showed\n%s", count("a"), out)
	}

	// a provider with no card says so
	if _, err := stdoutOf(t, func() error { return quotaCmd([]string{"quota", "refresh", "nosuch"}) }); err == nil {
		t.Fatal("refresh of no provider succeeded")
	}
}

// What makes an account's card count as asked within the gap: a whole
// provider's refresh covers each account, one account's covers neither the
// provider's whole nor another account.
func TestQuotaRefreshGapPerCard(t *testing.T) {
	groupsHome(t)
	now := time.Now()
	noteRefreshed("codex", "a@x.com", now)
	if _, ok := refreshedWithin("codex", "", now); ok {
		t.Error("one account's refresh held the provider's")
	}
	if _, ok := refreshedWithin("codex", "b@x.com", now); ok {
		t.Error("one account's refresh held another's")
	}
	if _, ok := refreshedWithin("codex", "A@x.com", now.Add(10*time.Second)); !ok {
		t.Error("the account's own refresh didn't hold it")
	}
	if _, ok := refreshedWithin("codex", "a@x.com", now.Add(quotaRefreshGap)); ok {
		t.Error("held past the gap")
	}
	noteRefreshed("claude", "", now)
	if _, ok := refreshedWithin("claude", "c@x.com", now); !ok {
		t.Error("the provider's refresh didn't hold its account")
	}
}

// The refresh stamp is shared by CLI invocations. The remote's cards
// aren't: only the running gateway still has them (#6836).
func TestQuotaRefreshKeptRemote(t *testing.T) {
	groupsHome(t)
	provider.ForgetRemoteCardsForTest()
	t.Cleanup(provider.ForgetRemoteCardsForTest)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("asked the remote again: %s", r.URL)
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(remote.Close)
	if err := provider.Save(provider.Provider{ID: "gz", Name: "GZ", Preset: provider.RemoteMagpiePreset, Key: "sk-magpie-gz", Chat: remote.URL}); err != nil {
		t.Fatal(err)
	}

	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /":
			fmt.Fprintf(w, `{"name":"magpie","pid":%d}`, os.Getpid())
		case "GET /v1/magpie/quotas?kept=1":
			fmt.Fprint(w, `{"object":"list","data":[
				{"provider":"gz/volcengine","kind":"plan","from":"GZ","user":"a","alias":"Alice","readAt":"2026-01-01T12:00:00Z","windows":[{"name":"5h","used":19.288}]},
				{"provider":"gz/volcengine","kind":"plan","from":"GZ","user":"b"},
				{"provider":"gz/kimi","kind":"plan","from":"GZ"},
				{"provider":"gz2/volcengine","kind":"plan","from":"GZ2"},
				{"provider":"gz","kind":"balance"}
			]}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(owner.Close)
	addr := owner.Listener.Addr().String()
	t.Setenv("MAGPIE_ADDR", addr)
	b, _ := json.Marshal(gateway.Listening{Addr: addr, Pid: os.Getpid()})
	if err := os.WriteFile(gateway.ListeningPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}

	const id = "gz/volcengine"
	at := time.Now().Add(-14 * time.Second)
	for _, p := range []string{id, "gz"} {
		noteRefreshed(p, "", at)
	}
	for _, tt := range []struct {
		args []string
		want int
	}{
		{[]string{id}, 2},
		{[]string{id, "alice"}, 1},
		{[]string{"gz"}, 3},
	} {
		args := append([]string{"quota", "refresh", "--json"}, tt.args...)
		out, err := stdoutOf(t, func() error { return quotaCmd(args) })
		if err != nil {
			t.Fatalf("refresh %v with a kept remote plan: %v", tt.args, err)
		}
		var qs []provider.Quota
		if json.Unmarshal([]byte(out), &qs) != nil || len(qs) != tt.want || qs[0].Provider != id || qs[0].User != "a" ||
			qs[0].ReadAt == nil || qs[0].ReadAt.Format(time.RFC3339) != "2026-01-01T12:00:00Z" ||
			len(qs[0].Windows) != 1 || qs[0].Windows[0].Used != 19.288 {
			t.Fatalf("refresh %v showed %s", tt.args, out)
		}
	}
	if !readRefreshStamps()[refreshStampKey(id, "")].Equal(at) {
		t.Fatal("showing the kept card prolonged the gap")
	}
	// No matching reading doesn't say there's no such account.
	noReading := func(user string) {
		t.Helper()
		out, err := stdoutOf(t, func() error { return quotaCmd([]string{"quota", "refresh", id, user, "--json"}) })
		if err == nil || !strings.Contains(err.Error(), "no cached") || out != "" {
			t.Fatalf("unknown remote reading: %q, %v", out, err)
		}
	}
	noReading("other")
	// A different process answering at the same address isn't ours.
	b, _ = json.Marshal(gateway.Listening{Addr: addr, Pid: os.Getpid() + 1})
	if err := os.WriteFile(gateway.ListeningPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	noReading("alice")
}
