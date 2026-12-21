package plugin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// writeDynamicPlugin creates a local-path plugin whose provider.models hook
// fetches its model list from url and, when that fetch fails, catches the
// error and returns a fresh object ({} in "empty" mode, or a shallow copy of
// provider.models in "copy" mode). It also registers a chat.headers hook so
// callers can observe the cached provider info kept by keepInfo.
func writeDynamicPlugin(t *testing.T, id, url, mode string) string {
	t.Helper()
	dir := t.TempDir()
	staticModels := `{}`
	if mode == "copy" {
		staticModels = `{ "static-1": { id: "static-1", name: "Static 1", api: { id: "static-1", npm: "@ai-sdk/openai-compatible", url: ` + fmt.Sprintf("%q", url+"/v1") + ` } } }`
	}
	fallbackReturn := `{}`
	if mode == "copy" {
		fallbackReturn = `{ ...provider.models }`
	}
	src := fmt.Sprintf(`export default async () => ({
  config(cfg) {
    cfg.provider ??= {}
    cfg.provider[%q] = {
      name: "DynCo",
      npm: "@ai-sdk/openai-compatible",
      api: %q,
      models: %s,
    }
  },
  auth: {
    provider: %q,
    methods: [{ type: "api", label: "API key" }],
    async loader(getAuth) {
      const a = await getAuth()
      return { apiKey: a?.key, baseURL: %q }
    },
  },
  provider: {
    id: %q,
    async models(provider, { auth }) {
      if (!auth?.key) return {}
      if (process.env.DYN_NO_FETCH === "1") return {}
      try {
        const res = await fetch(%q)
        if (!res.ok) return %s
        const names = (await res.text()).split(",").map((s) => s.trim()).filter(Boolean)
        const out = { ...provider.models }
        for (const name of names) {
          out[name] = {
            id: name,
            name,
            api: { id: name, npm: "@ai-sdk/openai-compatible", url: %q },
          }
        }
        return out
      } catch {
        return %s
      }
    },
  },
  "chat.headers": async (input, output) => {
    if (input.model.providerID === %q) {
      output.headers["x-info-models"] = Object.keys(input.provider?.info?.models ?? {}).sort().join(",")
    }
  },
})
`, id, url+"/v1", staticModels, id, url+"/v1", id, url+"/models", fallbackReturn, url+"/v1", fallbackReturn, id)
	entry := filepath.Join(dir, "index.mjs")
	if err := os.WriteFile(entry, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	// Stop the host before t.TempDir removes dir.
	t.Cleanup(Settle)
	return dir
}

// A models hook that catches a failed fetch and returns a fresh object ({} or
// a shallow copy of provider.models) still fell back: magpie marks it
// FellBack with the fetch error, keeps the last known good list across the
// outage (keepListed), does not overwrite the host's cached info with the
// failed listing (keepInfo), and still treats a 200 OK empty list or a hook
// that never fetched as a real empty list rather than a fallback (#9436).
func TestCaughtEmptyOrCopyFallbackKeepsLastListAndInfo(t *testing.T) {
	for _, mode := range []string{"empty", "copy"} {
		t.Run("mode="+mode, func(t *testing.T) {
			sandbox(t)
			var status atomic.Int32
			status.Store(200)
			var drop atomic.Bool
			var payload atomic.Value
			payload.Store("dyn-a,dyn-b")

			var mu sync.Mutex
			var seenInfoModels []string

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/models" {
					if drop.Load() {
						c, _, _ := w.(http.Hijacker).Hijack()
						c.Close()
						return
					}
					code := int(status.Load())
					if code != 200 {
						w.WriteHeader(code)
						return
					}
					io.WriteString(w, payload.Load().(string))
					return
				}
				mu.Lock()
				seenInfoModels = append(seenInfoModels, r.Header.Get("x-info-models"))
				mu.Unlock()
				io.WriteString(w, "ok")
			}))
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()

			dir := writeDynamicPlugin(t, "dynco", srv.URL, mode)
			if _, err := Add(ctx, dir); err != nil {
				t.Fatal(err)
			}
			if _, err := APIKey(ctx, "dynco", 0, nil, "sk-1", NewAccount); err != nil {
				t.Fatal(err)
			}

			// Cold-start failure with no prior models kept: must report FellBack
			// and ListError rather than claiming a healthy empty/default list.
			drop.Store(true)
			provMu.Lock()
			provCache = nil
			provMu.Unlock()
			_ = os.Remove(providersPath())

			ps, err := Providers(ctx)
			if err != nil || len(ps) != 1 {
				t.Fatalf("cold-start failed Providers = %+v, %v", ps, err)
			}
			if !ps[0].FellBack || ps[0].ListError == "" {
				t.Fatalf("cold-start caught failure: FellBack=%v ListError=%q, want FellBack=true with ListError", ps[0].FellBack, ps[0].ListError)
			}

			// Vendor comes up: listing succeeds with the live models.
			drop.Store(false)
			ps, err = Providers(ctx)
			if err != nil || len(ps) != 1 || ps[0].FellBack {
				t.Fatalf("healthy Providers = %+v, %v", ps, err)
			}
			has := func(p Provider, id string) bool {
				return slices.ContainsFunc(p.Models, func(m Model) bool { return m.ID == id })
			}
			if !has(ps[0], "dyn-a") || !has(ps[0], "dyn-b") {
				t.Fatalf("healthy models = %+v, want dyn-a and dyn-b", ps[0].Models)
			}

			// Transient outage (connection drop, then HTTP 502): last good list
			// must be kept with ListKept=true, and keepInfo must not overwrite
			// the good cached info seen by chat.headers.
			for _, fail := range []struct {
				name string
				set  func()
			}{
				{"drop", func() { drop.Store(true) }},
				{"http502", func() { drop.Store(false); status.Store(502) }},
			} {
				fail.set()
				ps, err = Providers(ctx)
				if err != nil || len(ps) != 1 {
					t.Fatalf("%s Providers = %+v, %v", fail.name, ps, err)
				}
				if !has(ps[0], "dyn-a") || !has(ps[0], "dyn-b") {
					t.Fatalf("%s wiped previous models: %+v", fail.name, ps[0].Models)
				}
				if !ps[0].ListKept {
					t.Fatalf("%s did not mark ListKept=true (FellBack=%v ListError=%q)", fail.name, ps[0].FellBack, ps[0].ListError)
				}
			}

			res, err := Fetch(ctx, FetchRequest{
				Provider: "dynco",
				Model:    "dyn-a",
				NPM:      "@ai-sdk/openai-compatible",
				URL:      srv.URL + "/v1/chat/completions",
				Method:   "POST",
				Body:     []byte(`{}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.ReadAll(res.Body)
			res.Body.Close()

			mu.Lock()
			lastInfo := ""
			if len(seenInfoModels) > 0 {
				lastInfo = seenInfoModels[len(seenInfoModels)-1]
			}
			mu.Unlock()
			if !strings.Contains(lastInfo, "dyn-a") || !strings.Contains(lastInfo, "dyn-b") {
				t.Fatalf("chat.headers saw cached info models %q after failed relist, want dyn-a and dyn-b preserved", lastInfo)
			}

			// Vendor recovers with a new model: listing updates cleanly.
			drop.Store(false)
			status.Store(200)
			payload.Store("dyn-c")
			ps, err = Providers(ctx)
			if err != nil || len(ps) != 1 || ps[0].FellBack || ps[0].ListKept {
				t.Fatalf("recovered Providers = %+v, %v", ps, err)
			}
			if !has(ps[0], "dyn-c") || has(ps[0], "dyn-a") {
				t.Fatalf("recovered models = %+v, want dyn-c without dyn-a", ps[0].Models)
			}

			// A legitimate 200 OK empty list must NOT be treated as a fallback.
			if mode == "empty" {
				payload.Store("")
				ps, err = Providers(ctx)
				if err != nil || len(ps) != 1 {
					t.Fatalf("200-empty Providers = %+v, %v", ps, err)
				}
				if ps[0].FellBack || ps[0].ListKept || len(ps[0].Models) != 0 {
					t.Fatalf("200 OK empty list falsely marked fallback: FellBack=%v ListKept=%v Models=%+v", ps[0].FellBack, ps[0].ListKept, ps[0].Models)
				}
			}
		})
	}
}

// A models hook that makes no fetch at all and returns {} is not a failed
// listing and must not be marked FellBack.
func TestUnfetchedEmptyListIsNotFallback(t *testing.T) {
	sandbox(t)
	t.Setenv("DYN_NO_FETCH", "1")
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	dir := writeDynamicPlugin(t, "quietdyn", srv.URL, "empty")
	if _, err := Add(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := APIKey(ctx, "quietdyn", 0, nil, "sk-1", NewAccount); err != nil {
		t.Fatal(err)
	}
	ps, err := Providers(ctx)
	if err != nil || len(ps) != 1 {
		t.Fatalf("Providers = %+v, %v", ps, err)
	}
	if ps[0].FellBack || ps[0].ListError != "" {
		t.Fatalf("unfetched empty list marked fallback: FellBack=%v ListError=%q", ps[0].FellBack, ps[0].ListError)
	}
}
