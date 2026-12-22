package agent

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// #10063: Pi's protocol left at default (each model on the API its provider
// serves natively), a routing group whose every member is a Claude on a
// remote magpie's upstream was written with no api of its own, so Pi asked
// the group on magpie's provider's openai-completions, where the gateway
// translated what every member takes on Anthropic's Messages as it is. A
// member's API set by hand (magpie model api … anthropic) changed nothing:
// the group's entry never read it. The entry now asks the group on Messages
// where every member takes it as it is — one best there, or set to it — and
// the set member is read.
func TestPiGroupClaudeAsksOnMessages(t *testing.T) {
	home := syncHome(t)
	writeFile(t, catalog.CachePath(), `{
	  "rm": {"models": {
	    "claude-sonnet-5-5": {"id":"claude-sonnet-5-5","name":"Claude Sonnet 5.5","limit":{"context":200000}},
	    "claude-opus-5-5": {"id":"claude-opus-5-5","name":"Claude Opus 5.5","limit":{"context":200000}}}},
	  "ox": {"models": {"gpt-6-luna": {"id":"gpt-6-luna","name":"GPT-6 Luna","limit":{"context":400000}}}},
	  "zai": {"models": {"glm-4.6": {"id":"glm-4.6","name":"GLM-4.6","limit":{"context":204800}}}}
	}`)
	catalog.Reset()
	for _, p := range []provider.Provider{
		// a remote magpie's Claude: its Chat and Messages URLs serve it,
		// Messages best (Provider.MessagesFirst)
		{ID: "rm", Name: "Remote Magpie", Key: "k", Chat: "http://127.0.0.1:1/v1", Anthropic: "http://127.0.0.1:2", Models: []string{"claude-sonnet-5-5", "claude-opus-5-5"}},
		// a relay whose one key serves a GPT on Chat and Messages both,
		// Chat first (Provider.Native)
		{ID: "ox", Name: "OpenX", Key: "k", Chat: "http://127.0.0.1:3/v1", Anthropic: "http://127.0.0.1:4", Models: []string{"gpt-6-luna"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []provider.Group{
		{ID: "auto", Name: "Auto", Members: []string{"rm/claude-sonnet-5-5", "rm/claude-opus-5-5"}},
		{ID: "pinned", Name: "Pinned", Members: []string{"ox/gpt-6-luna"}},
		{ID: "mix", Name: "Mix", Members: []string{"rm/claude-sonnet-5-5", "relay/glm-4.6"}},
	} {
		if err := provider.SaveGroup(g); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(id string) map[string]any {
		t.Helper()
		ms := magpieProviderJSON("pi").(map[string]any)["models"].([]map[string]any)
		for _, e := range ms {
			if e["id"] == id {
				return e
			}
		}
		t.Fatalf("no %s entry among %d", id, len(ms))
		return nil
	}

	// a group whose every member is best on Messages goes on Messages, as
	// each member alone does, and keeps a Claude's cache lifetimes: the
	// request is relayed as it is, not translated
	if e := entry("group/auto"); e["api"] != "anthropic-messages" {
		t.Fatalf("group/auto on %v, want anthropic-messages", e["api"])
	}
	if e := entry("group/auto"); !reflect.DeepEqual(e["promptCache"], map[string]any{"short": 300, "long": 3600}) {
		t.Fatalf("group/auto: promptCache %v, want short and long", e["promptCache"])
	}
	// a member set to Messages by hand is asked there, the group with it
	if e := entry("group/pinned"); e["api"] != nil {
		t.Fatalf("group/pinned on %v before the set, want none", e["api"])
	}
	if err := provider.SetModelAPI("ox/gpt-6-luna", "anthropic"); err != nil {
		t.Fatal(err)
	}
	if e := entry("group/pinned"); e["api"] != "anthropic-messages" {
		t.Fatalf("group/pinned on %v, want the set member's anthropic-messages", e["api"])
	}
	if e := entry("group/pinned"); !reflect.DeepEqual(e["promptCache"], map[string]any{"short": 300, "long": 3600}) {
		t.Fatalf("group/pinned: promptCache %v, want short and long", e["promptCache"])
	}
	// a group a member takes Chat alone stays on it, as before
	if e := entry("group/mix"); e["api"] != nil {
		t.Fatalf("group/mix on %v, want none", e["api"])
	}

	// a protocol picked in Pi's row asks every model on it, the group's
	// entry with it: no api of the group's own beside the pick
	if err := pi(home).Field("model").Set("magpie/group/auto"); err != nil {
		t.Fatal(err)
	}
	if err := pi(home).Field("protocol").Set("openai-completions"); err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal([]byte(readFile(filepath.Join(home, ".pi", "agent", "models.json"))), &file); err != nil {
		t.Fatal(err)
	}
	prov := file["providers"].(map[string]any)["magpie"].(map[string]any)
	if prov["api"] != "openai-completions" {
		t.Fatalf("picked protocol: provider on %v, want openai-completions", prov["api"])
	}
	for _, raw := range prov["models"].([]any) {
		if e := raw.(map[string]any); e["id"] == "group/auto" && e["api"] != nil {
			t.Fatalf("picked protocol: group/auto on %v, want none (the pick)", e["api"])
		}
	}
}
