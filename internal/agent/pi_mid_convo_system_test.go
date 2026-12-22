package agent

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/provider"
)

// A model pi-ai's catalog has verified to take developer or system
// messages after the conversation has started is told
// supportsMidConvoSystemMessages, as that catalog tells it. Without the
// flag Pi replays every system message into the leading one, so a section
// an extension adds on one turn and omits on the next changes that
// message under reasoning items already returned, and OpenAI drops every
// one of them with prefix_mismatch (23 on one turn, cache reads 151,308
// tokens to 0 — #11047). With it the update goes in conversation order
// and the leading message, the cached prefix, holds. A model pi-ai
// hasn't verified keeps the folding: one that turns a mid-conversation
// developer message away would fail the turn instead. One only put on
// Responses by the user's pick isn't told either, as its asking there is
// a translation, not the model's own route (piResponsesCompat).
func TestPiTellsVerifiedResponsesModelsMidConvoSystemMessages(t *testing.T) {
	codex := catalog.Model{ID: "codex/gpt-6.3-astra", APIs: []string{"responses"}}
	openai := catalog.Model{ID: "gpt-6.3-astra", APIs: []string{"responses"}}
	copilot := catalog.Model{ID: "copilot/gpt-6.2-astra", APIs: []string{"responses"}}
	gpt55 := catalog.Model{ID: "openai/gpt-5.5", APIs: []string{"responses"}}
	unverified := catalog.Model{ID: "openai/gpt-5.5-pro", APIs: []string{"responses"}}
	spark := catalog.Model{ID: "codex/gpt-5.3-codex-spark", APIs: []string{"responses"}}
	claude := catalog.Model{ID: "anthropic/claude-sonnet-5", APIs: []string{"anthropic"}}
	glm := catalog.Model{ID: "zai/glm-5.3", APIs: []string{"chat"}}
	for _, c := range []struct {
		name string
		m    catalog.Model
		on   string
		want bool
	}{
		{"codex gpt on its own api", codex, "", true},
		{"codex gpt on the user's responses", codex, "openai-responses", true},
		{"openai gpt on its own api", openai, "", true},
		{"copilot gpt on its own api", copilot, "", true},
		{"gpt-5.5 on its own api", gpt55, "", true},
		{"gpt-5.5-pro is unverified", unverified, "", false},
		{"a codex variant is unverified", spark, "", false},
		{"claude on the user's responses", claude, "openai-responses", false},
		{"glm on the user's responses", glm, "openai-responses", false},
		{"codex gpt on the user's chat", codex, "openai-completions", false},
	} {
		e := piModelOn(c.m, "http://127.0.0.1:3425", true, c.on)
		compat, _ := e["compat"].(map[string]any)
		if got := compat["supportsMidConvoSystemMessages"] == true; got != c.want {
			t.Errorf("%s: supportsMidConvoSystemMessages %v, want %v (%v)", c.name, got, c.want, e)
		}
	}
}

// A provider opt-out is inherited, not copied onto each model. A model's
// own false survives a sync even if its api wasn't edited (#11047).
func TestPiMidConvoOptOut(t *testing.T) {
	home := piRoamSandbox(t, nil, "work")
	if err := provider.Save(provider.Provider{ID: "oa", Name: "OA", Key: "k", Responses: "http://127.0.0.1:1/v1", Models: []string{"gpt-6.3-astra"}}); err != nil {
		t.Fatal(err)
	}
	a := pi(home)
	if err := a.Field("model").Set("magpie/oa/gpt-6.3-astra"); err != nil {
		t.Fatal(err)
	}
	piRoamConnect(t)
	const key = ".compat.supportsMidConvoSystemMessages"
	const block = "providers.magpie"
	for _, g := range []struct {
		path string
		sync func() error
	}{
		{filepath.Join(home, ".pi", "agent", "models.json"), a.Sync},
		{piRoamFile(home, "work"), piRoamNow(t).Sync},
	} {
		model := func() string {
			for i, m := range gjson.Get(readFile(g.path), block+".models").Array() {
				if m.Get("id").String() == "oa/gpt-6.3-astra" {
					return block + ".models." + strconv.Itoa(i) + key
				}
			}
			t.Fatalf("%s: missing Responses model", g.path)
			return ""
		}
		check := func(wantProvider, wantModel string) {
			t.Helper()
			if err := g.sync(); err != nil {
				t.Fatal(err)
			}
			p, _ := edit.GetJSON(g.path, block+key)
			m, _ := edit.GetJSON(g.path, model())
			if p != wantProvider || m != wantModel {
				t.Errorf("%s: provider %q, model %q, want %q/%q", g.path, p, m, wantProvider, wantModel)
			}
		}
		check("", "true")
		if err := edit.SetJSON(g.path, edit.KV{Path: block + key, Value: false}); err != nil {
			t.Fatal(err)
		}
		check("false", "")
		if err := edit.DelJSON(g.path, block+key); err != nil {
			t.Fatal(err)
		}
		check("", "true")
		if err := edit.SetJSON(g.path, edit.KV{Path: model(), Value: false}); err != nil {
			t.Fatal(err)
		}
		check("", "false")
		check("", "false")
	}
}
