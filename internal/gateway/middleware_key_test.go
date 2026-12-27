package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/middleware"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// A JS gateway middleware is told which gateway key a request came with, as
// ctx.key = {id, name} (the value the async request hooks get, plugins#1772),
// so one can route by the key (#5463); no key names none, and the key's
// secret never reaches the middleware.
func TestMiddlewareToldTheKey(t *testing.T) {
	var mu sync.Mutex
	var got []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var sent struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.Unmarshal(b, &sent)
		mu.Lock()
		for _, m := range sent.Messages {
			got = append(got, m.Content)
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c1","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
	}))
	defer up.Close()
	fresh(t)
	t.Cleanup(plugin.Settle)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1"}, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}

	mw := filepath.Join(t.TempDir(), "key.middleware.js")
	os.WriteFile(mw, []byte(`
export function onRequest(body, ctx) {
  body.messages.push({role: "user", content: "ctx " + JSON.stringify(ctx.key === undefined ? "absent" : ctx.key) + " " + JSON.stringify(Object.keys(ctx).sort())});
  return body;
}`), 0o644)
	b, _ := json.Marshal(plugin.List{Plugins: []plugin.Entry{{Spec: mw}}})
	os.MkdirAll(settings.Dir(), 0o755)
	if err := os.WriteFile(filepath.Join(settings.Dir(), "plugins.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	middleware.Reload()
	defer middleware.Reload()

	keys, secrets := newCaller(t, "Routing key")
	ask := func(bearer string) (int, string) {
		t.Helper()
		mu.Lock()
		got = nil
		mu.Unlock()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"fake/m1","messages":[{"role":"user","content":"hi"}]}`))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		New().Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			return rec.Code, rec.Body.String()
		}
		mu.Lock()
		defer mu.Unlock()
		if len(got) != 2 {
			return rec.Code, "the vendor got " + strconv.Itoa(len(got)) + " messages, want the agent's and the middleware's one"
		}
		return rec.Code, got[1]
	}

	if code, saw := ask(secrets[0]); code != 200 || saw != `ctx {"id":"`+keys[0].ID+`","name":"Routing key"} ["agent","caller","key","model","options","path","protocol","reject","state","stream"]` || strings.Contains(saw, secrets[0]) {
		t.Errorf("a request with a gateway key: %d, the middleware left %s", code, saw)
	}
	if code, saw := ask(""); code != 200 || saw != `ctx "absent" ["agent","caller","model","options","path","protocol","reject","state","stream"]` {
		t.Errorf("a request with no key: %d, the middleware left %s", code, saw)
	}
}
