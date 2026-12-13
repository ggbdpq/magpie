package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// searchResultUp is a vendor that answers and keeps what it is sent, on
// the Chat or the Responses API.
type searchResultUp struct {
	mu     sync.Mutex
	bodies []string
}

func (u *searchResultUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.bodies = append(u.bodies, string(b))
	u.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if strings.HasSuffix(r.URL.Path, "/responses") {
		io.WriteString(w, `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"dm","output":[{"type":"message","id":"m1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"seen","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
		return
	}
	io.WriteString(w, `{"id":"x","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"seen"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
}

func (u *searchResultUp) sent() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.bodies...)
}

// A Messages client's tool_result holding an Anthropic search_result block
// (its retrieval, with its source, title and body), beside a plain text
// and an image. Chat and Responses have no shape for a search_result, and
// the block's string source turned the whole tool output decode away: the
// model was left the plain text only, the search body gone and the image
// gone with it, HTTP 200 all the same (#10033). It reads the search as
// text, told of its source, and keeps the image; the reporter's second
// and third rows, both directions.
func TestSearchResultInToolOutputKeepsTheBodyAndTheImages(t *testing.T) {
	asks := map[string]string{
		// a plain text, an image and the search_result: only the text arrived
		"mixed": `{"model":"ds/dm","max_tokens":1024,"stream":false,"messages":[{"role":"user","content":[{"type":"text","text":"look it up"}]},{"role":"assistant","content":[{"type":"tool_use","id":"c1","name":"search","input":{"q":"x"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":[{"type":"text","text":"plain note"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGVsbG8="}},{"type":"search_result","source":"https://example.com/","title":"title","content":[{"type":"text","text":"SEARCH_MARKER_926"}]}]}]}]}`,
		// the search_result and the image alone: neither arrived
		"search-beside-image": `{"model":"ds/dm","max_tokens":1024,"stream":false,"messages":[{"role":"user","content":[{"type":"text","text":"look it up"}]},{"role":"assistant","content":[{"type":"tool_use","id":"c1","name":"search","input":{"q":"x"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":[{"type":"search_result","source":"https://example.com/","title":"title","content":[{"type":"text","text":"SEARCH_MARKER_926"}]},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGVsbG8="}}]}]}]}`,
	}
	for _, at := range []provider.Protocol{provider.Chat, provider.Responses} {
		for name, ask := range asks {
			t.Run(string(at)+"-"+name, func(t *testing.T) {
				fresh(t)
				noVision(t)
				up := &searchResultUp{}
				srv := httptest.NewServer(up)
				t.Cleanup(srv.Close)
				p := provider.Provider{ID: "ds", Name: "Deepseek 2", Key: "k", Models: []string{"dm"}}
				if at == provider.Responses {
					p.Responses = srv.URL + "/v1"
				} else {
					p.Chat = srv.URL + "/v1"
				}
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
				if err := catalog.SaveLive("ds", srv.URL+"/v1", []catalog.Model{{ID: "dm", Images: true, ImageInput: imageInputBool(true)}}); err != nil {
					t.Fatal(err)
				}
				s := New()
				rec := blindAsk(s, "/v1/messages", ask)
				if rec.Code != 200 || !strings.Contains(rec.Body.String(), "seen") {
					t.Fatalf("%d %s", rec.Code, rec.Body.String())
				}
				body := up.sent()[len(up.sent())-1]
				// the search's body and its source, as text the model reads
				if !strings.Contains(body, "SEARCH_MARKER_926") {
					t.Fatalf("the search_result's body is gone: %s", body)
				}
				if !strings.Contains(body, "https://example.com/") {
					t.Fatalf("the search_result's source is gone: %s", body)
				}
				// the image beside the search_result, wherever the target
				// API carries a tool's image
				var found bool
				switch at {
				case provider.Chat:
					gjson.Get(body, "messages").ForEach(func(_, m gjson.Result) bool {
						m.Get("content").ForEach(func(_, p gjson.Result) bool {
							found = found || p.Get("type").Str == "image_url" && strings.Contains(p.Raw, "aGVsbG8=")
							return !found
						})
						return !found
					})
				case provider.Responses:
					gjson.Get(body, "input").ForEach(func(_, it gjson.Result) bool {
						if it.Get("type").Str == "function_call_output" {
							it.Get("output").ForEach(func(_, o gjson.Result) bool {
								found = found || o.Get("type").Str == "input_image" && strings.Contains(o.Raw, "aGVsbG8=")
								return !found
							})
						}
						return !found
					})
				}
				if !found {
					t.Fatalf("the image beside the search_result is gone: %s", body)
				}
				if name == "mixed" && !strings.Contains(body, "plain note") {
					t.Fatalf("the plain text beside the search_result is gone: %s", body)
				}
			})
		}
	}
}
