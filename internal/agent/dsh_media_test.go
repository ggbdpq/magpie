package agent

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// #6270: the pool's image models refuse chat. A sync put them back on
// dsh's chat route even after the user took them out in all three files.
func TestDshChatRoutesSkipMediaOnlyPluginModels(t *testing.T) {
	home := syncHome(t)
	t.Setenv("MAGPIE_BUN", "")
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)
	writeFile(t, filepath.Join(settings.Dir(), "plugins.json"), `{"plugins":[{"spec":"pool-test"}]}`)
	writeFile(t, filepath.Join(settings.Dir(), "plugin-auth.json"), `{"gptfree-pool":{"type":"api","key":"k"}}`)
	plugin.UseCached([]plugin.Provider{{ID: "gptfree-pool", Name: "Pool", Spec: "pool-test", NPM: "@ai-sdk/openai-compatible",
		Accounts: []plugin.Account{{Key: "gptfree-pool", Type: "api"}},
		Models: []plugin.Model{
			{ID: "gpt-image-2.6-sunburst", OutputsSaid: true, Outputs: []string{"image"}},
			{ID: "studio", OutputsSaid: true, Outputs: []string{"video"}},
			{ID: "vision", Image: true, OutputsSaid: true, Outputs: []string{"image", "text"}},
			{ID: "gpt-image-unknown"},
		}}})
	t.Cleanup(plugin.Settle)

	dir := filepath.Join(home, ".dsh")
	web, desktop := dshWebFile(dir), dshDesktopFile(dir)
	const pick = "gptfree-pool/vision"
	for _, f := range []string{web, desktop} {
		writeFile(t, f, dshRouteFixture(pick)+"- id: agent-default-model\n  config:\n    provider: magpie\n    model: "+pick+"\n")
	}
	a := dsh(home)
	if err := a.Sync(); err != nil {
		t.Fatal(err)
	}
	if got := a.Field("model").Get(); got != "magpie/"+pick {
		t.Errorf("sync changed the start to %q", got)
	}
	media := []string{"gptfree-pool/gpt-image-2.6-sunburst", "gptfree-pool/studio"}
	check := func(where string, ids []string) {
		t.Helper()
		for _, id := range media {
			if slices.Contains(ids, id) {
				t.Errorf("%s offers media-only %s for chat", where, id)
			}
		}
		for _, id := range []string{pick, "gptfree-pool/gpt-image-unknown"} {
			if !slices.Contains(ids, id) {
				t.Errorf("%s lost %s: %v", where, id, ids)
			}
		}
	}
	for _, path := range []string{web, desktop, dshSettings(dir)} {
		var ids []string
		for _, r := range dshRoutesOf(t, path) {
			models, _ := r.(map[string]any)["models"].([]any)
			for _, m := range models {
				ids = append(ids, m.(map[string]any)["id"].(string))
			}
		}
		check(path, ids)
	}
	for _, agent := range []string{"dsh", dsbotID} {
		check(agent+" picker", optionValues(viaMagpie(agent, "")))
	}
	shown, _ := provider.CatalogFor("dsh")
	for _, id := range media {
		if !slices.Contains(entryIDsOf(shown), id) {
			t.Errorf("the shared catalog lost %s", id)
		}
	}
}
