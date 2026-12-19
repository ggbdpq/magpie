package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/settings"
)

// lmio07426558 on X: GPT-6.3 Astra's Persistent, which Codex offers, wasn't
// in magpie, and then (after v0.1.6375) wasn't at a relay's Astra either.
// Codex's catalog lists it on gpt-6.3-astra alone, and Codex offers it on
// every provider it asks on Responses but Bedrock and Vertex; magpie offers
// it the same: at OpenAI's own API and a relay or custom URL asking it on
// Responses (a ChatGPT account's list says it already), and nowhere else:
// not GPT-6.2 Astra, a Sol or Terra, a relay asking it on Chat or
// Anthropic's Messages only, Copilot, Bedrock or Vertex.
func TestPersistentOnAstraOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	for id, want := range map[string]bool{
		"gpt-6.3-astra": true, "openai/gpt-6.3-astra": true, "GPT-6.3-Astra": true, "gpt-6.3-astra-2026-12-10": true,
		"gpt-6.4-astra": true, "gpt-7-astra": true,
		"gpt-6.2-astra": false, "gpt-6-astra": false, "gpt-6.3-sol": false, "gpt-6.3-terra": false,
		"gpt-6.3-luna": false, "gpt-6.3-astra-mini": false, "claude-opus-5-5": false, "": false,
	} {
		if OffersPersistent(id) != want {
			t.Errorf("OffersPersistent(%q) = %v", id, !want)
		}
	}

	levels := []string{"low", "medium", "high", "xhigh", "max"}
	withUltra := append(slices.Clone(levels), "ultra")
	s := settings.Load()
	openai := Provider{ID: "openai", Responses: "https://api.openai.com/v1", Chat: "https://api.openai.com/v1"}
	if e := entryFor(openai, catalog.Model{ID: "gpt-6.3-astra", Efforts: levels}, s); !slices.Equal(e.Efforts, append(slices.Clone(withUltra), "persistent")) {
		t.Fatalf("openai/gpt-6.3-astra: %v", e.Efforts)
	}
	// the reporter's: a relay asked on Responses and Anthropic's Messages,
	// with Auto as its API; and one on Responses alone
	relay := Provider{ID: "relay", Responses: "https://relay.example/v1", Anthropic: "https://relay.example"}
	for _, p := range []Provider{relay, {ID: "custom", Responses: "https://llm.example.com/v1"}} {
		if e := entryFor(p, catalog.Model{ID: "gpt-6.3-astra", Efforts: levels}, s); !slices.Equal(e.Efforts, append(slices.Clone(withUltra), "persistent")) {
			t.Errorf("%s/gpt-6.3-astra: %v", p.ID, e.Efforts)
		}
		// the levels the provider editor offers to keep, and the
		// gateway's
		m := catalog.Model{ID: "gpt-6.3-astra", Efforts: levels}
		if got := p.ListedEfforts(m); !slices.Equal(got, append(slices.Clone(levels), "persistent")) {
			t.Errorf("%s: the editor's levels %v", p.ID, got)
		}
	}
	// the rest as they were: another model at OpenAI, the same model at a
	// relay asked on Chat or Anthropic's Messages only, Copilot, Bedrock
	// and Vertex
	for _, c := range []struct {
		p  Provider
		id string
	}{
		{openai, "gpt-6.2-astra"}, {openai, "gpt-6.3-sol"}, {relay, "gpt-6.3-sol"},
		{Provider{ID: "chatrelay", Chat: "https://relay.example/v1"}, "gpt-6.3-astra"},
		{Provider{ID: "msgrelay", Anthropic: "https://relay.example"}, "gpt-6.3-astra"},
		{Provider{ID: "copilot", Account: &Account{Agent: "copilot"}}, "gpt-6.3-astra"},
		{Provider{ID: "bedrock", Preset: "bedrock-mantle", Responses: "https://bedrock-mantle.us-east-1.api.aws/v1"}, "gpt-6.3-astra"},
		{Provider{ID: "vertex", Preset: VertexPreset, Chat: "https://aiplatform.googleapis.com/v1"}, "gpt-6.3-astra"},
	} {
		if e := entryFor(c.p, catalog.Model{ID: c.id, Efforts: levels}, s); !slices.Equal(e.Efforts, withUltra) {
			t.Errorf("%s/%s: %v", c.p.ID, c.id, e.Efforts)
		}
	}
	// the user set the relay's Astra to be asked on Anthropic's Messages,
	// which can't say it
	set := settings.Load()
	set.ModelAPIs = map[string]string{"relay/gpt-6.3-astra": "anthropic"}
	if err := settings.Save(set); err != nil {
		t.Fatal(err)
	}
	if e := entryFor(relay, catalog.Model{ID: "gpt-6.3-astra", Efforts: levels}, set); !slices.Equal(e.Efforts, withUltra) {
		t.Errorf("relay/gpt-6.3-astra on Messages: %v", e.Efforts)
	}
	if e := entryFor(openai, catalog.Model{ID: "gpt-6.3-astra"}, s); len(e.Efforts) != 0 {
		t.Errorf("openai/gpt-6.3-astra with no levels: %v", e.Efforts)
	}
	// a ChatGPT account's: as the backend lists it, once
	codex := Provider{ID: "codex", Account: &Account{Agent: "codex"}}
	own := append(slices.Clone(withUltra), "persistent")
	if e := entryFor(codex, catalog.Model{ID: "gpt-6.3-astra", Efforts: own}, s); !slices.Equal(e.Efforts, own) {
		t.Fatalf("codex/gpt-6.3-astra: %v", e.Efforts)
	}
}

// Codex sends Persistent to the ChatGPT backend as reasoning.effort
// "disabled"; another agent that read "persistent" in the account's list
// sends it as listed, which the backend doesn't take.
func TestCodexBodyPersistentIsDisabled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":[{"slug":"gpt-6.3-astra","model_messages":{"instructions_template":"You are Codex."}}]}`), 0o644)

	for in, want := range map[string]string{"persistent": "disabled", "disabled": "disabled", "max": "max", "ultra": "max", "high": "high"} {
		out := codexBody([]byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"` + in + `"},"input":"hi"}`))
		var m struct {
			Reasoning map[string]any `json:"reasoning"`
		}
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatal(err)
		}
		if m.Reasoning["effort"] != want {
			t.Errorf("%s: sent %v, want %s (%s)", in, m.Reasoning["effort"], want, out)
		}
	}
}

// A stale ~/.codex/models_cache.json wrote over the levels of a ChatGPT
// account's own list (#10741): the cache, as an older Codex wrote it, has
// no persistent on gpt-6.3-astra yet, Decorate gave the account the
// cache's levels, and Persistent quietly became max until the cache was
// deleted. An account's own list keeps the levels it lists, as Synthetic's
// list keeps its own (#7430): the cache fills in what the list doesn't
// say, it doesn't overwrite what it does. A cache that can't be read is
// no list at all: the live list stands.
func TestCodexStaleCacheKeepsTheListedEfforts(t *testing.T) {
	home := signIn(t) // Codex on me@example.com, its models_cache.json beside it
	// the cache as an older Codex wrote it: gpt-6.3-astra without
	// persistent, gpt-6.2-sol with the levels its own list leaves out
	writeFile(t, filepath.Join(home, ".codex", "models_cache.json"), map[string]any{
		"etag": "old",
		"models": []any{
			map[string]any{
				"slug": "gpt-6.3-astra", "display_name": "GPT-6.3-Astra", "visibility": "list", "priority": 1,
				"supported_reasoning_levels": []any{
					map[string]any{"effort": "low"}, map[string]any{"effort": "medium"},
					map[string]any{"effort": "high"}, map[string]any{"effort": "xhigh"}, map[string]any{"effort": "max"},
				},
			},
			map[string]any{
				"slug": "gpt-6.2-sol", "display_name": "GPT-6.2-Sol", "visibility": "list", "priority": 2,
				"supported_reasoning_levels": []any{
					map[string]any{"effort": "low"}, map[string]any{"effort": "high"},
				},
			},
		},
	})
	filememo.Forget()
	// the list OpenAI serves the account now: persistent on the Astra,
	// no levels said for the Sol
	if err := catalog.SaveLive("codex", CodexBase, []catalog.Model{
		{ID: "gpt-6.3-astra", Name: "GPT-6.3-Astra", Context: 272000,
			Efforts: []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}},
		{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol"},
	}); err != nil {
		t.Fatal(err)
	}
	codex, _, ok := Resolve("codex/gpt-6.3-astra")
	if !ok || codex.Account == nil || codex.Account.Agent != "codex" {
		t.Fatalf("codex/gpt-6.3-astra resolves to %+v", codex)
	}
	got := codex.listed()
	var astra, sol *catalog.Model
	for i := range got {
		switch got[i].ID {
		case "gpt-6.3-astra":
			astra = &got[i]
		case "gpt-6.2-sol":
			sol = &got[i]
		}
	}
	if astra == nil || sol == nil {
		t.Fatalf("the account's list: %+v", got)
	}
	live := []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}
	if !slices.Equal(astra.Efforts, live) {
		t.Errorf("a stale cache wrote over the account's own levels: %v, want %v", astra.Efforts, live)
	}
	// a model its list gives no levels keeps the cache's
	if !slices.Equal(sol.Efforts, []string{"low", "high"}) {
		t.Errorf("the levels the cache names that the list doesn't: %v, want [low high]", sol.Efforts)
	}
	// a cache that can't be read is no list at all: the live list stands
	if err := os.Remove(filepath.Join(home, ".codex", "models_cache.json")); err != nil {
		t.Fatal(err)
	}
	filememo.Forget()
	if got := codex.listed(); len(got) == 0 || got[0].ID != "gpt-6.3-astra" || !slices.Equal(got[0].Efforts, live) {
		t.Errorf("with no cache the account's own levels moved: %+v", got)
	}
}
