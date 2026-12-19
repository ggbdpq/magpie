package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #5186: a Messages client's max_uses is a count of searches, not
// rounds. The model can ask for more than one search in the same reply.
func TestWebSearchMaxUses(t *testing.T) {
	const limit = `,"max_uses":1`
	const earlier = `,{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_a","name":"web_search","input":{"query":"old"}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_a","content":[]}`
	const resumed = earlier + `,{"type":"tool_use","id":"toolu_b","name":"read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_b","content":"ok"}]}`
	call := func(query string, index int) string {
		return fmt.Sprintf(`{"index":%d,"id":"call_%s","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"%s\"}"}}`, index, query, query)
	}
	round := func(calls ...string) reply {
		return reply{200, "text/event-stream", sse(
			`data: {"id":"s","choices":[{"index":0,"delta":{"tool_calls":[`+strings.Join(calls, ",")+`]}}]}`,
			`data: {"id":"s","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`, "data: [DONE]")}
	}
	end := reply{200, "text/event-stream", sse(`data: {"id":"e","choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}]}`, "data: [DONE]")}
	for _, tc := range []struct {
		name           string
		stream         bool
		limit, history string
		replies        []reply
		want           int
		failed         bool
	}{
		{"parallel", false, limit, "", []reply{round(call("first", 0), call("second", 1)), end}, 1, false},
		{"serial", true, limit, "", []reply{round(call("first", 0)), round(call("second", 0)), end}, 1, false},
		{"failed search counts", false, limit, "", []reply{round(call("first", 0)), round(call("second", 0)), end}, 1, true},
		{"tool result resumes", true, limit, resumed, []reply{round(call("first", 0)), end}, 0, false},
		{"new user turn", false, limit, earlier + `]},{"role":"user","content":"Again"}`, []reply{round(call("first", 0), call("second", 1)), end}, 1, false},
		{"unset", true, "", "", []reply{round(call("first", 0), call("second", 1)), end}, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			api := newSearchAPIs(t)
			source := api.api("searxng", "")
			if tc.failed {
				source = api.api("tavily", "tvly-k")
				api.mu.Lock()
				api.broken = true
				api.mu.Unlock()
			}
			if err := provider.SetSearchAPI(source); err != nil {
				t.Fatal(err)
			}
			scriptedOn(t, "model", provider.Chat, &scripted{replies: tc.replies})
			body := fmt.Sprintf(`{"model":"model/m","max_tokens":256,"stream":%t,"messages":[{"role":"user","content":"Search"}%s],"tools":[{"type":"web_search_20250305","name":"web_search"%s}],"tool_choice":{"type":"tool","name":"web_search"}}`, tc.stream, tc.history, tc.limit)
			rec := httptest.NewRecorder()
			New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body)))
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), "answer") {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if got := strings.Count(rec.Body.String(), `"max_uses_exceeded"`); got != 1 && tc.limit != "" || got != 0 && tc.limit == "" {
				t.Errorf("%d max_uses_exceeded errors", got)
			}
			api.mu.Lock()
			defer api.mu.Unlock()
			if len(api.asked) != tc.want || tc.want == 1 && api.asked[0] != source.Vendor+": first" {
				t.Errorf("search API got %v, want %d searches", api.asked, tc.want)
			}
		})
	}
}
