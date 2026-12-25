package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Muse Code lists its models from /muse-code/models on its endpoint's host
// and starts no session without it; a row it shows has metadata["muse-code"]
func TestMuseModels(t *testing.T) {
	setup(t, provider.Responses, &fake{})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/muse-code/models", nil)
	req.Header.Set("User-Agent", "muse-build/1.4.2 (non-interactive; macos-aarch64; build 0)")
	New().Handler().ServeHTTP(rec, req)
	var got struct {
		Object string
		Data   []struct {
			ID       string
			Metadata map[string]struct {
				Name       string
				ToolCall   bool `json:"tool_call"`
				IsHidden   bool `json:"is_hidden"`
				Modalities struct{ Input, Output []string }
				Limit      map[string]int
			}
		}
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Object != "list" || len(got.Data) != 1 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	row := got.Data[0]
	meta, ok := row.Metadata["muse-code"]
	if row.ID != "fake/m1" || !ok || meta.Name == "" || !meta.ToolCall || meta.IsHidden || len(meta.Modalities.Output) == 0 {
		t.Fatalf("row: %s", rec.Body)
	}
	// a limit without both its context and its output hides the model in
	// Muse, and none has it ask for 128K-token replies
	if meta.Limit["context"] != museContext || meta.Limit["output"] != museOutput {
		t.Fatalf("limit of a model of unknown window: %s", rec.Body)
	}
}

// A Responses stream magpie makes from another API starts with output an
// empty list, as OpenAI's does: Muse Code takes output null for a stream it
// can't read and retries it until it gives up.
func TestResponsesStartOutputList(t *testing.T) {
	setup(t, provider.Chat, &fake{reply: sse(
		`data: {"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":null}]}`,
		`data: {"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`)})
	code, body := post(t, "/v1/responses", `{"model":"fake/m1","stream":true,"input":[{"role":"user","content":"hi"}]}`)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var seen int
	for _, ev := range events(body) {
		switch ev["type"] {
		case "response.created", "response.in_progress":
			seen++
			if out, ok := ev["response"].(map[string]any)["output"].([]any); !ok || len(out) != 0 {
				t.Fatalf("%s: output %v", ev["type"], ev["response"].(map[string]any)["output"])
			}
		}
	}
	if seen != 2 {
		t.Fatalf("no start events:\n%s", body)
	}
}

// Muse Code offers one choice per variant, each asking for that level as
// reasoningEffort (azarashi11037's Muse Ember list, #9668).
func TestMuseEffortVariants(t *testing.T) {
	fresh(t)
	writeCatalog(t, `{"meta":{"models":{"muse-ember-1.1":{"id":"muse-ember-1.1","reasoning":true,
		"reasoning_options":[{"type":"effort","values":["minimal","low","medium","high","xhigh","max"]}]}}}}`)
	if err := provider.Save(provider.Provider{ID: "meta", Name: "Meta", Catalog: "meta", Key: "k",
		Responses: "http://127.0.0.1:1/v1", Models: []string{"muse-ember-1.1"}}); err != nil {
		t.Fatal(err)
	}
	const id = "meta/muse-ember-1.1"
	gw := New().Handler()
	check := func(want ...string) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/muse-code/models", nil)
		req.Header.Set("User-Agent", "muse-build/1.4.28")
		gw.ServeHTTP(rec, req)
		var got struct {
			Data []struct {
				ID       string
				Metadata map[string]struct {
					Variants map[string]map[string]string
				}
			}
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Data) != 1 || got.Data[0].ID != id {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		variants := got.Data[0].Metadata["muse-code"].Variants
		if variants == nil || len(variants) != len(want) {
			t.Errorf("Muse variants %v, want %v", variants, want)
			return
		}
		for _, level := range want {
			if variants[level]["reasoningEffort"] != level {
				t.Errorf("Muse variant %s: %v", level, variants[level])
			}
		}
	}
	check("minimal", "low", "medium", "high", "xhigh", "max")
	if err := provider.SetModelEfforts(id, []string{"low", "xhigh"}); err != nil {
		t.Fatal(err)
	}
	check("low", "xhigh")
	if err := provider.SetModelReasonless(id, true); err != nil {
		t.Fatal(err)
	}
	check()
}
