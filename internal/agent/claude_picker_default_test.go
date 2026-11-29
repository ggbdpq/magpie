package agent

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/provider"
)

// #8151: a model set as default in magpie's Agent UI went missing from
// Claude Code's /model and the T3 Code picker. settings.json said
// "model": "sonnet[1m]" — the tier alias, marked as writeTiers marks the
// main model — while the picker's rows for the tiers said the bare words
// ("opus", "sonnet", "haiku"): no row's model was the default as the file
// says it, and the model's own row is left out, being on a tier. Both
// pickers take their models from the rows, so the default could not be
// selected in either. One of the rows must read what "model" reads.
func TestClaudePickerListsTheDefault(t *testing.T) {
	home := syncHome(t)
	if err := provider.Save(provider.Provider{ID: "ds", Name: "DeepSeek", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"deepseek-v4-1m", "deepseek-v4-flash"}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("ds", "http://127.0.0.1:1/v1", []catalog.Model{
		{ID: "deepseek-v4-1m", Name: "DeepSeek V4.1", Context: 1_000_000, InputModalities: []string{"text"}},
		{ID: "deepseek-v4-flash", Name: "DeepSeek V4.1 Flash", Context: 204_800, InputModalities: []string{"text"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetOwnModelsHidden("claude", true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".claude", "settings.json")
	writeFile(t, path, `{}`)
	a := claude(home)
	for _, kv := range [][2]string{{"model", "ds/deepseek-v4-1m"}, {"sonnet", "ds/deepseek-v4-1m"}, {"haiku", "ds/deepseek-v4-flash"}} {
		if err := a.Field(kv[0]).Set(kv[1]); err != nil {
			t.Fatalf("%s=%s: %v", kv[0], kv[1], err)
		}
	}
	main := jsonGet(path, "model")()
	if main != "sonnet[1m]" {
		t.Fatalf("settings.json's model is %q, want the tier alias marked 1M\n%s", main, readFile(path))
	}
	raw, _ := edit.GetJSON(path, "modelPicker")
	var p struct {
		Options []map[string]string `json:"options"`
		Replace bool                `json:"replaceBuiltInOptions"`
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("modelPicker: %v\n%s", err, readFile(path))
	}
	if !slices.ContainsFunc(p.Options, func(o map[string]string) bool { return o["model"] == main }) {
		t.Fatalf("the model set as default is in no row of the picker: settings.json says model %q, the rows are %v\n%s\n/model and T3 Code's picker take their models from these rows, so the default can't be selected in either",
			main, p.Options, readFile(path))
	}
	// a tier on no 1M model keeps the bare word
	if !slices.ContainsFunc(p.Options, func(o map[string]string) bool { return o["model"] == "haiku" }) {
		t.Fatalf("the haiku row lost its bare word:\n%s", readFile(path))
	}
}
