package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// TestReasoningSummarySentOnce (#10615): Codex hands a reasoning item back
// as it got it, its text a summary and content null. withReasoningText
// filled its content with the summary and left the summary in, so the
// upstream had the same words twice over, a turn's thinking double the
// bytes, and the compaction of a long thread went over the window (the
// reporter's mock: 292 items, 584 marks, 4,049,688 bytes against chat
// completions' 292 and 3,193,195). The summary is the text's only copy: it
// moves into the content the vendor reads, and goes empty.
func TestReasoningSummarySentOnce(t *testing.T) {
	fresh(t)
	up := &deepseekResponses{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	if err := provider.Save(provider.Provider{ID: "opencode-go", Name: "OpenCode Go", Key: "k", Models: []string{"deepseek-v4.1-flash"}, Responses: srv.URL + "/zen/go/v1"}); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"opencode-go/deepseek-v4.1-flash","stream":true,"store":false,"reasoning":{"effort":"max","summary":"auto"},
	  "tools":[{"type":"function","name":"shell","parameters":{"type":"object"}}],"input":[
	  {"type":"message","role":"user","content":[{"type":"input_text","text":"summarize the thread"}]},
	  {"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"FAKETHINK1"}],"content":null,"encrypted_content":null},
	  {"type":"reasoning","id":"rs_2","summary":[{"type":"summary_text","text":"FAKETHINK2"}],"content":null,"encrypted_content":null},
	  {"type":"function_call","call_id":"call_1","name":"shell","arguments":"{}"},
	  {"type":"function_call_output","call_id":"call_1","output":"ok"}]}`
	if code, b := post(t, "/v1/responses", body); code != 200 {
		t.Fatalf("reasoning summary sent twice: %d %s", code, b)
	}
	sent, err := json.Marshal(up.last())
	if err != nil {
		t.Fatal(err)
	}
	const marks = 2
	seen := strings.Count(string(sent), "FAKETHINK")
	if seen != marks {
		t.Fatalf("summary text appears in both summary and content (%d marks seen %d times, want %d)", marks, seen, marks)
	}
	for _, it := range up.last() {
		if it["type"] != "reasoning" {
			continue
		}
		id, _ := it["id"].(string)
		if summary, _ := it["summary"].([]any); len(summary) != 0 {
			t.Errorf("reasoning %s: the summary went with its copy in the content, sent twice over: %v", id, summary)
		}
		text := ""
		content, _ := it["content"].([]any)
		for _, c := range content {
			if m, _ := c.(map[string]any); m["type"] == "reasoning_text" {
				text, _ = m["text"].(string)
			}
		}
		if want := strings.TrimPrefix(id, "rs_"); text != "FAKETHINK"+want {
			t.Errorf("reasoning %s: reasoning_text sent = %q, want the summary the vendor reads", id, text)
		}
	}
}
