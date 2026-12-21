package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// Reproduces #9436 end-to-end through the real Bun plugin host and gateway:
// a local-path @ai-sdk/openai-compatible plugin with no static config models
// whose provider.models hook catches a failed fetch and returns {}.
// Both after a cold-start failed listing (no cached models) and after a
// transient listing failure following a healthy listing, requests to a picked
// model must succeed once the upstream is reachable rather than failing with
// 502 "<plugin> has no endpoint configured".
func TestPluginProviderServesAfterFailedListing(t *testing.T) {
	bun := testenv.Bun(t)
	fresh(t)
	t.Setenv("MAGPIE_BUN", bun)

	var modelsDown atomic.Bool
	modelsDown.Store(true)

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if modelsDown.Load() {
				c, _, _ := w.(http.Hijacker).Hijack()
				c.Close()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[{"id":"my-chat-model"}]}`)
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(
				`data: {"id":"c1","object":"chat.completion.chunk","model":"my-chat-model","choices":[{"index":0,"delta":{"role":"assistant","content":"hello after failure"},"finish_reason":"stop"}]}`,
				`data: [DONE]`,
			))
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()

	pluginDir := t.TempDir()
	// Settle before t.TempDir removes pluginDir so the host doesn't outlive the fixture.
	t.Cleanup(plugin.Settle)
	src := fmt.Sprintf(`export default async () => ({
  config(cfg) {
    cfg.provider ??= {}
    cfg.provider.localplug = {
      name: "LocalPlug",
      npm: "@ai-sdk/openai-compatible",
      api: %q,
      models: {},
    }
  },
  auth: {
    provider: "localplug",
    methods: [{ type: "api", label: "API key" }],
    async loader(getAuth) {
      const a = await getAuth()
      return { apiKey: a?.key, baseURL: %q }
    },
  },
  provider: {
    id: "localplug",
    async models(provider, { auth }) {
      if (!auth?.key) return {}
      try {
        const res = await fetch(%q)
        if (!res.ok) return {}
        const body = await res.json()
        const out = {}
        for (const m of body.data ?? []) {
          out[m.id] = { id: m.id, name: m.id, api: { id: m.id, npm: "@ai-sdk/openai-compatible", url: %q } }
        }
        return out
      } catch {
        return {}
      }
    },
  },
})
`, up.URL+"/v1", up.URL+"/v1", up.URL+"/v1/models", up.URL+"/v1")
	if err := os.WriteFile(filepath.Join(pluginDir, "index.mjs"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	if _, err := plugin.Add(ctx, pluginDir); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.APIKey(ctx, "localplug", 0, nil, "sk-local", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}

	// Phase 1: cold-start listing fails while /v1/models is down (no cached models).
	ps, err := plugin.Providers(ctx)
	if err != nil || len(ps) != 1 {
		t.Fatalf("cold-start Providers = %+v, %v", ps, err)
	}
	if !ps[0].FellBack {
		t.Errorf("cold-start failed listing: FellBack=false (Models=%+v), want FellBack=true", ps[0].Models)
	}
	if err := provider.Save(provider.Provider{ID: "localplug", Models: []string{"my-chat-model"}}); err != nil {
		t.Fatal(err)
	}

	s := New()
	code, body := postAs(t, s, "", `{"model":"localplug/my-chat-model","messages":[{"role":"user","content":"ping"}]}`)
	if code != 200 || !strings.Contains(body, "hello after failure") {
		t.Fatalf("cold-start request failed: %d %s", code, body)
	}

	// Phase 2: healthy listing succeeds, then a transient listing failure occurs;
	// cached models and endpoint must survive without losing the provider.
	modelsDown.Store(false)
	ps, err = plugin.Providers(ctx)
	if err != nil || len(ps) != 1 || len(ps[0].Models) != 1 || ps[0].FellBack {
		t.Fatalf("healthy Providers = %+v, %v", ps, err)
	}

	modelsDown.Store(true)
	ps, err = plugin.Providers(ctx)
	if err != nil || len(ps) != 1 {
		t.Fatalf("transient-failure Providers = %+v, %v", ps, err)
	}
	if len(ps[0].Models) != 1 || ps[0].Models[0].ID != "my-chat-model" {
		t.Fatalf("transient failure dropped cached models: %+v", ps[0].Models)
	}

	code, body = postAs(t, s, "", `{"model":"localplug/my-chat-model","messages":[{"role":"user","content":"ping2"}]}`)
	if code != 200 || !strings.Contains(body, "hello after failure") {
		t.Fatalf("post-transient-failure request failed: %d %s", code, body)
	}
}
