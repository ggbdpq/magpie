package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A Responses reply that says nothing — reasoning at most, completed, its
// usage counted — is a failure, asked again and then told the agent as an
// error in its own protocol, never a turn ended as it should (#6407: a
// VS Code agent speaks chat-completions to a magpie whose upstream serves
// the model over /v1/responses, a turn that ends on reasoning alone went
// to Copilot Chat as content:"" with finish_reason "stop", HTTP 200, and
// the client retried the whole turn three times, each billed the same
// ~274k cache-read, before it gave up: "Sorry, no response was returned").
// A reply with text, one with a tool call, and one cut at its length go
// as they did.
func TestResponsesReasoningOnlyReplyIsEmpty(t *testing.T) {
	fresh(t)
	pause := retryPause
	retryPause = time.Millisecond
	t.Cleanup(func() { retryPause = pause })
	var calls atomic.Int32
	var reply string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, reply)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "rs", Name: "Responses", Key: "k", Models: []string{"gpt"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	created := `data: {"type":"response.created","response":{"id":"r1","model":"gpt"}}`
	usage := `"usage":{"input_tokens":274432,"output_tokens":4}`
	reasoningOnly := sse(
		created,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1"}}`,
		`data: {"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"delta":"Let me see."}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1"}}`,
		`data: {"type":"response.completed","response":{"id":"r1","model":"gpt","status":"completed","output":[{"type":"reasoning","id":"rs_1"}],`+usage+`}}`,
	)
	ask := func() (int, string) {
		calls.Store(0)
		return post(t, "/v1/chat/completions", `{"model":"rs/gpt","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	}

	reply = reasoningOnly
	code, body := ask()
	if code == 200 && (strings.Contains(body, `"finish_reason":"stop"`) || !strings.Contains(body, "an empty reply")) {
		t.Errorf("a reasoning-only reply ended as a normal turn after %d upstream calls, not the empty-reply error: %d %s", calls.Load(), code, body)
	}
	if calls.Load() < 2 {
		t.Errorf("a reasoning-only reply was asked %d times, not again", calls.Load())
	}

	reply = reasoningOnly
	if code, body = post(t, "/v1/chat/completions", `{"model":"rs/gpt","messages":[{"role":"user","content":"hi"}]}`); code != 502 || !strings.Contains(body, "an empty reply") {
		t.Errorf("not streamed, a reasoning-only reply: %d %s", code, body)
	}

	reply = sse(
		created,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.completed","response":{"id":"r1","model":"gpt","status":"completed","output":[{"type":"message","id":"m1"}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
	)
	if code, body = ask(); code != 200 || !strings.Contains(body, "hello") || strings.Contains(body, "an empty reply") || calls.Load() != 1 {
		t.Errorf("a reply with text: %d after %d calls: %s", code, calls.Load(), body)
	}

	reply = sse(
		created,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"run"}}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{}"}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"run","arguments":"{}"}}`,
		`data: {"type":"response.completed","response":{"id":"r1","model":"gpt","status":"completed","output":[{"type":"function_call","id":"fc_1"}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
	)
	if code, body = ask(); code != 200 || strings.Contains(body, "an empty reply") || calls.Load() != 1 {
		t.Errorf("a reply with a tool call: %d after %d calls: %s", code, calls.Load(), body)
	}

	reply = sse(
		created,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1"}}`,
		`data: {"type":"response.reasoning_text.delta","item_id":"rs_1","output_index":0,"delta":"hmm"}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1"}}`,
		`data: {"type":"response.incomplete","response":{"id":"r1","model":"gpt","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"reasoning","id":"rs_1"}],"usage":{"input_tokens":10,"output_tokens":64}}}`,
	)
	if code, body = ask(); code != 200 || !strings.Contains(body, `"finish_reason":"length"`) || calls.Load() != 1 {
		t.Errorf("a reply cut at its length: %d after %d calls: %s", code, calls.Load(), body)
	}
}
