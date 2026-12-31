package agent

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"gopkg.in/yaml.v3"
)

// dshReplayBlock is the part of a Messages history block that pi-ai's
// conversion reads or writes. A tool result follows its assistant message in
// the fixture, so the flattened blocks also check the two call/result links.
type dshReplayBlock struct {
	Type      string
	Text      string
	Thinking  string
	Signature string
	ID        string
	ToolUseID string
}

// dshReplayUnsignedHistory is a local fake of the conversion reported in
// #6711: pi-ai replays an unsigned thinking block as thinking only when the
// model's compat allows an empty signature; otherwise it becomes plain text.
// Every other block, its order, and the tool IDs stay as the client read them.
func dshReplayUnsignedHistory(compat map[string]any) []dshReplayBlock {
	blocks := []dshReplayBlock{
		{Type: "thinking", Thinking: "check both tool results", Signature: ""},
		{Type: "text", Text: "继续处理"},
		{Type: "tool_use", ID: "call-read"},
		{Type: "tool_use", ID: "call-write"},
		{Type: "tool_result", ToolUseID: "call-read"},
		{Type: "tool_result", ToolUseID: "call-write"},
	}
	if compat["allowEmptySignature"] == true {
		return blocks
	}
	for i, b := range blocks {
		if b.Type == "thinking" && b.Signature == "" {
			blocks[i] = dshReplayBlock{Type: "text", Text: b.Thinking}
		}
	}
	return blocks
}

func dshReplayTypes(blocks []dshReplayBlock) []string {
	out := make([]string, len(blocks))
	for i, b := range blocks {
		out[i] = b.Type
	}
	return out
}

// dshGeneratedCompat reads a generated model's YAML without naming compat
// fields in Go, so the behavior test also compiles on the unfixed base.
func dshGeneratedCompat(t *testing.T, id, api string) map[string]any {
	t.Helper()
	route := dshRouteConfig([]catalog.Model{{ID: id}}, api, "http://127.0.0.1:3425")
	b, err := yaml.Marshal(route)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Models []struct {
			Compat map[string]any `yaml:"compat"`
		} `yaml:"models"`
	}
	if err := yaml.Unmarshal(b, &decoded); err != nil || len(decoded.Models) != 1 {
		t.Fatalf("generated route: %v\n%s", err, b)
	}
	return decoded.Models[0].Compat
}

func TestDshEmptySignatureModelScope(t *testing.T) {
	for _, tc := range []struct {
		id              string
		empty, adaptive bool
	}{
		{"qoder/qmodel_latest", true, false},
		{"trae-cn/kimi-k3.1-pro", true, false},
		{"zcode/GLM-5.3", true, true},
		{"anth/claude-sonnet-5", false, true},
		{"relay/anthropic.claude-sonnet-4.6-v1", false, true},
	} {
		compat := dshGeneratedCompat(t, tc.id, "anthropic-messages")
		if got := compat["allowEmptySignature"] == true; got != tc.empty {
			t.Errorf("%s: allowEmptySignature %v, want %v (%v)", tc.id, got, tc.empty, compat)
		}
		if got := compat["forceAdaptiveThinking"] == true; got != tc.adaptive {
			t.Errorf("%s: forceAdaptiveThinking %v, want %v (%v)", tc.id, got, tc.adaptive, compat)
		}
	}
}

func TestDshEmptySignatureProtocolBoundary(t *testing.T) {
	const id = "trae-cn/kimi-k3.1-pro"
	if compat := dshGeneratedCompat(t, id, "openai-completions"); compat["allowEmptySignature"] != nil {
		t.Errorf("Chat Completions got a Messages-only switch: %v", compat)
	}
	var cur, route yaml.Node
	if err := yaml.Unmarshal([]byte("api: anthropic-messages\nmodels:\n  - id: "+id+"\n    compat:\n      allowEmptySignature: true\n"), &cur); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal([]byte("api: openai-completions\nmodels:\n  - id: "+id+"\n"), &route); err != nil {
		t.Fatal(err)
	}
	dshKeepCompat(cur.Content[0], route.Content[0])
	out, err := yaml.Marshal(route.Content[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "allowEmptySignature") {
		t.Errorf("Messages compat crossed a protocol change:\n%s", out)
	}
}

// #6711 (Smityz; independently replayed by YaoleWu): magpie gives a
// non-Claude model's unsigned thinking an empty signature, as it must, but
// dsh's pi-ai turned that history into visible assistant text unless this
// model's compat allowed the empty signature. The next model turn could then
// imitate its own reasoning as visible English text. Native Claude keeps its
// signed-thinking behavior, and the separate adaptive-thinking rule does not
// change.
func TestDshMessagesAllowsEmptySignatureForNonClaude(t *testing.T) {
	t.Cleanup(catalog.Reset)
	home, dir, web := dshProtocolHome(t)
	dshKeyFixture(dir)
	for _, p := range []provider.Provider{
		{ID: "qoder-relay", Name: "Qoder Relay", Key: "k", Anthropic: "http://127.0.0.1:1", Models: []string{"qmodel_latest"}},
		{ID: "trae-cn", Name: "Trae CN", Key: "k", Anthropic: "http://127.0.0.1:1", Models: []string{"kimi-k3.1-pro"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		for _, id := range p.Models {
			if err := catalog.SaveLive(p.ID, p.Anthropic, []catalog.Model{{ID: id}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	a := dsh(home)
	if err := a.Field("model").Set("magpie/qoder-relay/qmodel_latest"); err != nil {
		t.Fatal(err)
	}
	_, compat := dshRouteCompat(t, web, "magpie-anthropic")
	for _, id := range []string{"qoder-relay/qmodel_latest", "trae-cn/kimi-k3.1-pro"} {
		c := compat[id]
		if c["allowEmptySignature"] != true {
			t.Errorf("%s lacks compat.allowEmptySignature: %v", id, c)
		}
		if _, ok := c["forceAdaptiveThinking"]; ok {
			t.Errorf("%s changed the independent adaptive-thinking rule: %v", id, c)
		}
	}
	if c := compat["anth/claude-sonnet-5"]; c["forceAdaptiveThinking"] != true || c["allowEmptySignature"] != nil {
		t.Errorf("native Claude's compat changed: %v", c)
	}

	blocks := dshReplayUnsignedHistory(compat["trae-cn/kimi-k3.1-pro"])
	wantTypes := []string{"thinking", "text", "tool_use", "tool_use", "tool_result", "tool_result"}
	if got := dshReplayTypes(blocks); !reflect.DeepEqual(got, wantTypes) {
		t.Errorf("unsigned history replayed as %v, want %v: %+v", got, wantTypes, blocks)
	}
	if blocks[0].Signature != "" || blocks[0].Thinking != "check both tool results" || blocks[1].Text != "继续处理" {
		t.Errorf("thinking or visible text changed: %+v", blocks[:2])
	}
	for i, id := range []string{"call-read", "call-write"} {
		if blocks[i+2].ID != id || blocks[i+4].ToolUseID != id {
			t.Errorf("tool call %s lost its result link: %+v", id, blocks)
		}
	}

	// A value the user turned off, and another hand-set switch, survive two
	// same-protocol syncs. The second sync must be byte-for-byte stable.
	raw, err := os.ReadFile(web)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), "          - id: qoder-relay/qmodel_latest\n", "          - id: qoder-relay/qmodel_latest\n            compat:\n              allowEmptySignature: false\n              supportsStore: false\n", 1)
	if edited == string(raw) {
		t.Fatalf("model fixture not found:\n%s", raw)
	}
	if err := os.WriteFile(web, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(); err != nil {
		t.Fatal(err)
	}
	_, compat = dshRouteCompat(t, web, "magpie-anthropic")
	if c := compat["qoder-relay/qmodel_latest"]; c["allowEmptySignature"] != false || c["supportsStore"] != false {
		t.Errorf("same-protocol sync replaced the user's compat: %v", c)
	}
	if compat["trae-cn/kimi-k3.1-pro"]["allowEmptySignature"] != true {
		t.Errorf("another model lost its generated compat: %v", compat["trae-cn/kimi-k3.1-pro"])
	}
	once, _ := os.ReadFile(web)
	if err := a.Sync(); err != nil {
		t.Fatal(err)
	}
	if twice, _ := os.ReadFile(web); string(twice) != string(once) {
		t.Errorf("an unchanged second sync rewrote the patch:\n%s", twice)
	}
}
