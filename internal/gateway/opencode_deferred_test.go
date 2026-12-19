package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// Claude Code sends this tool only inline, not also in the top-level tools.
// OpenCode Go's DeepSeek replies 422 "Endpoint is unavailable." to it,
// while the same definition in tools succeeds (2026-10-15).
const inlineFeedback = `{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"SendFeedback","description":"Send feedback","input_schema":{"type":"object","properties":{"message":{"type":"string"}},"required":["message"]}}}}`

func TestOpenCodeDeepSeekInlineTools(t *testing.T) {
	fresh(t)
	writeCatalog(t, `{"opencode-go":{"id":"opencode-go","models":{"deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash"}}}}`)
	for _, p := range []provider.Provider{
		{ID: "go", Key: "k", Chat: "https://opencode.ai/zen/go/v1", Models: []string{"deepseek-v4.1-flash", "claude-sonnet-4-5"}},
		{ID: "other", Key: "k", Anthropic: "https://relay.test", Models: []string{"deepseek-v4.1-flash"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	var mu sync.Mutex
	var sent []string
	s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		mu.Lock()
		sent = append(sent, string(b))
		mu.Unlock()
		code := 200
		reply := `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
		if r.URL.Host == "opencode.ai" && modelOf(b) == "deepseek-v4.1-flash" && strings.Contains(string(b), `"tool_addition"`) {
			code = 422
			reply = `{"type":"error","error":{"type":"invalid_request_error","message":"OpenCode Go: Upstream request failed: Endpoint is unavailable."}}`
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
	})}
	for _, model := range []string{"go/deepseek-v4.1-flash", "go/claude-sonnet-4-5", "other/deepseek-v4.1-flash"} {
		t.Run(model, func(t *testing.T) {
			mu.Lock()
			sent = nil
			mu.Unlock()
			body := `{"model":"` + model + `","max_tokens":32,"messages":[{"role":"user","content":[` + inlineFeedback + `,{"type":"text","text":"Reply OK only. Do not call tools."}]}]}`
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
			if rec.Code != 200 {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			mu.Lock()
			got := append([]string(nil), sent...)
			mu.Unlock()
			if len(got) != 1 {
				t.Fatalf("upstream asked %d times, want once", len(got))
			}
			if model != "go/deepseek-v4.1-flash" {
				if !strings.Contains(got[0], `"tool_addition"`) || gjson.Get(got[0], "tools").Exists() {
					t.Fatalf("an unaffected model's inline tools changed: %s", got[0])
				}
				return
			}
			if strings.Contains(got[0], `"tool_addition"`) || !reflect.DeepEqual(gjson.Get(got[0], "tools.0").Value(), gjson.Get(inlineFeedback, "tool.definition").Value()) {
				t.Errorf("inline definition was not preserved in tools: %s", got[0])
			}
			if gjson.Get(got[0], "messages.0.content.0.text").String() != "Reply OK only. Do not call tools." {
				t.Errorf("user text changed: %s", got[0])
			}
		})
	}
}

func TestDeferredInlineDefinitionPreserved(t *testing.T) {
	for _, tc := range []struct {
		name, tools, want string
	}{
		{"inline only", "", gjson.Get(inlineFeedback, "tool.definition").Raw},
		{"existing definition wins", `,"tools":[{"name":"SendFeedback","description":"current definition","input_schema":{"type":"object"}}]`, `{"name":"SendFeedback","description":"current definition","input_schema":{"type":"object"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"m"` + tc.tools + `,"messages":[{"role":"user","content":[` + inlineFeedback + `]},` + ccSearchResult + `,{"role":"user","content":[` + inlineFeedback + `,{"type":"text","text":"continue"}]}]}`
			got := string(withoutDeferredTools([]byte(body)))
			if tools := gjson.Get(got, "tools").Array(); len(tools) != 1 || !reflect.DeepEqual(tools[0].Value(), gjson.Parse(tc.want).Value()) {
				t.Fatalf("tools lost or duplicated: %s", got)
			}
			if len(gjson.Get(got, "messages").Array()) != 3 || gjson.Get(got, "messages.1.content.0.content.0.tool_name").String() != "Read" || gjson.Get(got, "messages.2.content.0.text").String() != "continue" {
				t.Fatalf("conversation or ToolSearch result changed: %s", got)
			}
		})
	}
}

// #5293 (roywongx): the same ToolSearch answer on OpenCode Go was a
// 400 ("tool_reference requires a native Anthropic Messages target") or a
// 503 naming no block. Check the first request, not a retry after a 503.
func TestOpenCodeGoDeepSeekToolSearch(t *testing.T) {
	fresh(t)
	const flash = "deepseek-v4.1-flash"
	for _, p := range []provider.Provider{
		{ID: "go", Key: "k", Anthropic: provider.OpenCodeGoAnthropic, Models: []string{flash, "claude-haiku-5-5", "deepseek-v4-pro"}},
		{ID: "legacy", Key: "k", Anthropic: "https://opencode.ai/zen/go", Models: []string{flash}},
		{ID: "zen", Key: "k", Anthropic: "https://opencode.ai/zen", Models: []string{flash}},
		{ID: "mixed", Key: "k", Chat: provider.OpenCodeGoChat, Anthropic: "https://api.anthropic.com", Models: []string{flash}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	for _, tc := range []struct {
		model string
		text  bool
	}{
		{"go/" + flash, true},
		{"legacy/" + flash, true},
		{"go/claude-haiku-5-5", false},
		{"go/deepseek-v4-pro", false},
		{"zen/" + flash, false},
		{"mixed/" + flash, false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			up := &openDesignVendor{takes: true}
			s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				rec := httptest.NewRecorder()
				up.ServeHTTP(rec, r)
				return rec.Result(), nil
			})}
			if code, out := serve(s, "/v1/messages", toolSearchTurn(tc.model)); code != 200 {
				t.Fatalf("status %d: %s", code, out)
			}
			got := up.sent()
			if len(got) != 1 {
				t.Fatalf("asked %d times, want once", len(got))
			}
			res := gjson.Get(got[0], "messages.2.content.0")
			if res.Get("tool_use_id").String() != "toolu_1" || res.Get("content.0.text").String() != "Found 1 tool." {
				t.Fatalf("ToolSearch result changed: %s", res)
			}
			b := res.Get("content.1")
			if !tc.text {
				if b.Get("type").String() != "tool_reference" || b.Get("tool_name").String() != "WebFetch" {
					t.Fatalf("reference not kept: %s", res)
				}
				return
			}
			if b.Get("type").String() != "text" || b.Get("text").String() != "Tool WebFetch is loaded and can be called now." {
				t.Fatalf("ToolSearch reference did not go as text: %s", res)
			}
			tools := gjson.Get(got[0], "tools")
			if tools.Get("1.name").String() != "WebFetch" || tools.Get("1.defer_loading").Exists() || !tools.Get("2.defer_loading").Bool() {
				t.Fatalf("only WebFetch should be loaded: %s", tools)
			}
		})
	}
}
