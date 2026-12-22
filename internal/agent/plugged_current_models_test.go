package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/provider"
)

// The entries of a merge key are rebuilt whole at every wiring: a member
// the agent wrote inside one since went with the rebuild (CodeArts keeps
// its reasoning effort at provider.magpie.models.<model>.options
// .reasoningEffort, #11168, silently reset on a catalog change, as the
// stash holds only what magpie wrote over first). connect is given the
// entries the agent's file holds now, as currentModels, so it may carry
// forward of a still-listed model what its agent owns; magpie still
// decides which models are in the catalog, one that left goes with its
// entry, and an entry the agent wrote nothing into is left as connect
// built it.
func TestPluggedConnectCarriesTheAgentsOwnEntries(t *testing.T) {
	home := pluggedHome(t, `
export const agent = { id: "codearts", name: "CodeArts", config: "~/.codearts/codearts.json", merge: ["provider.magpie.models"] };
export function connect({ gateway, models, currentModels }) {
  const entries = {};
  for (const m of models) {
    const e = { id: m.id, name: m.name };
    const had = currentModels && currentModels[m.id];
    if (had && had.options) e.options = had.options;
    entries[m.id] = e;
  }
  return { "provider.magpie.base": gateway.v1, "provider.magpie.key": gateway.key, "provider.magpie.models": entries };
}`)
	path := filepath.Join(home, ".codearts", "codearts.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(`{"theme":"dark"}`), 0o644)
	effort := func() string {
		v, _ := edit.GetJSON(path, "provider.magpie.models.deepseek/pro.options.reasoningEffort")
		return v
	}

	a, err := Find("codearts")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Field("provider").Set("magpie"); err != nil {
		t.Fatal(err)
	}
	if v, _ := edit.GetJSON(path, "provider.magpie.models.deepseek/pro.id"); v != "deepseek/pro" {
		t.Fatalf("connected without deepseek/pro's entry:\n%s", readFile(path))
	}

	// the agent picks an effort; CodeArts writes it inside the entry
	if err := edit.SetJSON(path, edit.KV{Path: "provider.magpie.models.deepseek/pro.options.reasoningEffort", Value: "high"}); err != nil {
		t.Fatal(err)
	}
	if effort() != "high" {
		t.Fatal("the effort is not where CodeArts keeps it")
	}

	// the catalog changes: a sync rebuilds the entries, and the effort
	// survives on the model still in the catalog
	if err := provider.Save(provider.Provider{ID: "deepseek", Name: "DeepSeek", Chat: "https://api.deepseek.com/v1", Key: "k", Models: []string{"pro", "flash", "max"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(); err != nil {
		t.Fatal(err)
	}
	if effort() != "high" {
		t.Fatalf("CodeArts' reasoning effort was lost on catalog sync: %q\n%s", effort(), readFile(path))
	}
	// a model the agent wrote nothing into is as connect built it
	if v, _ := edit.GetJSON(path, "provider.magpie.models.deepseek/flash.options.reasoningEffort"); v != "" {
		t.Fatalf("an effort the agent never wrote: %q\n%s", v, readFile(path))
	}
	// a model new to the catalog lands as connect built it
	if v, _ := edit.GetJSON(path, "provider.magpie.models.deepseek/max.id"); v != "deepseek/max" {
		t.Fatalf("the model new to the catalog didn't land:\n%s", readFile(path))
	}

	// a model that leaves the catalog goes with its entry
	if err := provider.Save(provider.Provider{ID: "deepseek", Name: "DeepSeek", Chat: "https://api.deepseek.com/v1", Key: "k", Models: []string{"pro", "max"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := edit.GetJSON(path, "provider.magpie.models.deepseek/flash"); ok {
		t.Fatalf("the model that left the catalog stayed:\n%s", readFile(path))
	}
	if effort() != "high" {
		t.Fatalf("the effort didn't survive the model that left: %q\n%s", effort(), readFile(path))
	}

	// a file that doesn't parse is unknown, never its first half's value:
	// the sync is refused rather than write over it, and says why
	b, _ := os.ReadFile(path)
	os.WriteFile(path, b[:len(b)-4], 0o644)
	if err := a.Sync(); err == nil {
		t.Fatal("a sync over a file that doesn't parse went through")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(b[:len(b)-4]) {
		t.Fatalf("the file that doesn't parse was written over:\n%s", after)
	}
}
