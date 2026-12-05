package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Podwarden, #9071: a search that reached the searcher's output limit came
// back as a whole one — searchWith parsed the content blocks but not the
// reply's stop_reason, so the cut answer joined with its Sources went to
// the model as the search result with no mark of the cut. stop_reason is
// read: on max_tokens the result says it was cut.
func TestSearchCutAtTheOutputLimitIsMarked(t *testing.T) {
	var mu sync.Mutex
	var rounds int
	var asks []string
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"claude-haiku-4-5"}]}`)
		case "/v1/messages":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"s","type":"message","role":"assistant","model":"claude-haiku-4-5","content":[
				{"type":"server_tool_use","id":"srv","name":"web_search","input":{"query":"go"}},
				{"type":"web_search_tool_result","tool_use_id":"srv","content":[
					{"type":"web_search_result","title":"Go downloads","url":"https://go.dev/dl/","encrypted_content":"EqoBCkYIBxgC","page_age":"1 day ago"}]},
				{"type":"text","text":"The latest Go is 1.27"}],
				"stop_reason":"max_tokens","usage":{"input_tokens":5,"output_tokens":4096}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer search.Close()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		rounds++
		n := rounds
		asks = append(asks, string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			io.WriteString(w, sse(`data: {"id":"c","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
				`data: {"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"latest go\"}"}}]}}]}`,
				`data: {"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":30,"completion_tokens":7}}`,
				`data: [DONE]`))
			return
		}
		io.WriteString(w, sse(`data: {"id":"d","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			`data: {"id":"d","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
			`data: [DONE]`))
	}))
	defer model.Close()

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	setHome(t, t.TempDir())
	hosts := searchHosts[provider.Anthropic]
	searchHosts[provider.Anthropic] = append(hosts, provider.HostOf(search.URL))
	defer func() { searchHosts[provider.Anthropic] = hosts }()
	for _, p := range []provider.Provider{
		{ID: "srch", Name: "Search", Key: "k", Anthropic: search.URL},
		{ID: "deep", Name: "Deep", Key: "k", Chat: model.URL, Models: []string{"deepseek-v4.1-flash"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := provider.Find("srch")
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}

	body := `{"model":"deep/deepseek-v4.1-flash","max_tokens":1000,"stream":false,
		"messages":[{"role":"user","content":"What is the latest Go?"}],
		"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":8}]}`
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asks) < 2 {
		t.Fatalf("the model was asked %d times: %v", len(asks), asks)
	}
	result := asks[len(asks)-1]
	if !strings.Contains(result, "The latest Go is 1.27") {
		t.Errorf("the searcher's text never reached the model: %s", result)
	}
	if !strings.Contains(result, "was cut") {
		t.Errorf("the search result carries no mark of the cut: %s", result)
	}
	if !strings.Contains(result, "https://go.dev/dl/") {
		t.Errorf("the sources didn't reach the model: %s", result)
	}
}
