package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

// A sign-in to a plugin's provider is offered with the models its
// account lists, not the ones listed before it, on the first read after
// it: the page's read once a sign-in is done (/api/providers?wait=1,
// FetchNew) waits for the plugins' listing the sign-in began. It
// skipped them, as plugin-providers.json was there from the listing
// before the sign-in, and every look served that list, the plugin's
// defaults, until a page read again after the listing was in (#8562,
// wcqqq1214: Qoder's fallback list on the first open of the model
// picker after its device sign-in). The models hook answers late for the
// signed-in account, so the old code's read is before it. Red on the old
// code: the models were [fb-1].
func TestFirstReadAfterPluginSignInHasTheAccountsModels(t *testing.T) {
	bun := testenv.Bun(t)
	claudeHome(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	spec := filepath.Join(t.TempDir(), "plugin.mjs")
	js := `export default async () => ({
  config(c) { c.provider ??= {}; c.provider.freshco = { name: "FreshCo", models: { "fb-1": { name: "Fallback One" } } } },
  auth: { provider: "freshco", methods: [{ type: "api", label: "API key" }] },
  provider: { id: "freshco", models: async (p, { auth }) => {
    if (!auth?.key) return p.models
    await new Promise((r) => setTimeout(r, 400))
    return { "live-1": { name: "Live One" }, "live-2": { name: "Live Two" } }
  } },
})
`
	if err := os.WriteFile(spec, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Add(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	plugin.Refreshed()
	plugin.Told()
	models := func() []string {
		pp, ok := PluginOf(PluginID("freshco"))
		if !ok {
			t.Fatal("freshco is not listed")
		}
		var ids []string
		for _, m := range pp.Models {
			ids = append(ids, m.ID)
		}
		slices.Sort(ids)
		return ids
	}
	if got := models(); !slices.Equal(got, []string{"fb-1"}) {
		t.Fatalf("before the sign-in the models are %v, want the plugin's defaults [fb-1]", got)
	}

	if _, err := PluginAPIKey(ctx, "freshco", 0, nil, "sk-fresh-123456789"); err != nil {
		t.Fatal(err)
	}
	// the page is told the list is on its way, and reads again
	if !PluginListsComing() {
		t.Fatal("while the plugins are listed again after the sign-in, the page isn't told the models are coming")
	}
	FetchNew(time.Minute) // as /api/providers?wait=1 after a sign-in
	if got := models(); !slices.Equal(got, []string{"live-1", "live-2"}) {
		t.Fatalf("the first read after the sign-in has the models %v, want the account's [live-1 live-2]", got)
	}
	if PluginListsComing() {
		t.Fatal("the account's models are in, and the page is still told they are coming")
	}
}

// A sign-in's first read waits for its own provider's models, not for an
// unrelated plugin's. The other plugin's second models call is held until
// the test lets it go: on the old code the sign-in's auth event invalidated
// every plugin, and /api/providers?wait=1 (FetchNew) waited for that call
// too (#10437). The signed-in provider's live models must still be there on
// the first read, so removing the plugin wait altogether is not a fix.
func TestFirstReadAfterPluginSignInDoesNotWaitForAnotherPlugin(t *testing.T) {
	bun := testenv.Bun(t)
	claudeHome(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)

	var slowCalls atomic.Int32
	slowStarted := make(chan struct{})
	release := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	releaseSlow := func() { releaseOnce.Do(func() { close(release) }) }
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slowCalls.Add(1) > 1 {
			startOnce.Do(func() { close(slowStarted) })
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer vendor.Close()
	defer releaseSlow()
	t.Setenv("SLOW_MODELS_URL", vendor.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	plugins := []struct {
		name string
		js   string
	}{
		{name: "fresh", js: `export default async () => ({
  config(c) { c.provider ??= {}; c.provider.freshco = { name: "FreshCo", models: { "fb-1": { name: "Fallback One" } } } },
  auth: { provider: "freshco", methods: [{ type: "api", label: "API key" }] },
  provider: { id: "freshco", models: async (p, { auth }) => {
    if (!auth?.key) return p.models
    return { "live-1": { name: "Live One" }, "live-2": { name: "Live Two" } }
  } },
})
`},
		{name: "slow", js: `export default async () => ({
  config(c) { c.provider ??= {}; c.provider.slowco = { name: "SlowCo", models: { "slow-1": { name: "Slow One" } } } },
  auth: { provider: "slowco", methods: [{ type: "api", label: "API key" }] },
  provider: { id: "slowco", models: async (p) => { await fetch(process.env.SLOW_MODELS_URL); return p.models } },
})
`},
	}
	for _, p := range plugins {
		spec := filepath.Join(dir, p.name+".mjs")
		if err := os.WriteFile(spec, []byte(p.js), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := plugin.Add(ctx, spec); err != nil {
			t.Fatal(err)
		}
	}
	if ps, err := plugin.Providers(ctx); err != nil || len(ps) != 2 {
		t.Fatalf("initial listing = %+v, %v", ps, err)
	}
	plugin.Refreshed()
	plugin.Told()
	if n := slowCalls.Load(); n != 1 {
		t.Fatalf("the unrelated plugin was asked %d times before the sign-in, want its one initial list", n)
	}

	if _, err := PluginAPIKey(ctx, "freshco", 0, nil, "sk-fresh-123456789"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		FetchNew(time.Minute) // as /api/providers?wait=1 after a sign-in
		close(done)
	}()
	select {
	case <-slowStarted:
		releaseSlow()
		<-done
		t.Fatal("the sign-in listed and waited for the unrelated plugin")
	case <-done:
	case <-time.After(2 * time.Minute):
		releaseSlow()
		t.Fatal("the sign-in's first read never returned")
	}
	if n := slowCalls.Load(); n != 1 {
		t.Fatalf("the unrelated plugin was asked %d times, want only its initial list", n)
	}

	p, ok := PluginOf(PluginID("freshco"))
	if !ok {
		t.Fatal("freshco is not listed after its sign-in")
	}
	var models []string
	for _, m := range p.Models {
		models = append(models, m.ID)
	}
	slices.Sort(models)
	if !slices.Equal(models, []string{"live-1", "live-2"}) {
		t.Fatalf("the first read after the sign-in has the models %v, want the account's [live-1 live-2]", models)
	}
	if PluginListsComing() {
		t.Fatal("the account's models are in, and the page is still told they are coming")
	}
}
