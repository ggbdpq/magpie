package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A client magpie doesn't know (Muse Code) gets no phase: it reads a
// streamed message's text as the final answer and kills its run when the
// item's done says commentary after it ("message item … changed phase from
// final_answer to commentary"). Its done goes out at once, too, where
// Codex's waits for its phase.
func TestOtherClientGetsNoPhase(t *testing.T) {
	rec := httptest.NewRecorder()
	enc := encoder(provider.Responses, newSSEWriter(rec), &Request{Model: "m"})
	for _, ev := range []Event{
		{Kind: KText, Text: "Let me look."},
		{Kind: KToolStart, ID: "c1", Name: "shell"},
		{Kind: KToolArgs, Text: `{}`},
		{Kind: KStop, Stop: "tool"},
	} {
		enc.event(ev)
	}
	enc.finish()
	body := rec.Body.String()
	if strings.Contains(body, "phase") {
		t.Fatalf("a client magpie doesn't know got a phase\n%s", body)
	}
	streamed, _ := phases(body)
	if len(streamed) != 1 || streamed[0] != "" {
		t.Fatalf("streamed phases %q, want none\n%s", streamed, body)
	}
	done, added := -1, -1
	for i, ev := range events(body) {
		switch ev["type"] {
		case "response.output_item.done":
			if it, _ := ev["item"].(map[string]any); it["type"] == "message" && done < 0 {
				done = i
			}
		case "response.output_item.added":
			if it, _ := ev["item"].(map[string]any); it["type"] == "function_call" && added < 0 {
				added = i
			}
		}
	}
	if done < 0 || added < 0 || done > added {
		t.Fatalf("message done at %d, function call added at %d\n%s", done, added, body)
	}
}

// Through the gateway: Muse Code's own User-Agent gets no phase, Codex's
// still does (TestRelayedStreamSaysPhase).
func TestMuseClientStreamHasNoPhase(t *testing.T) {
	fresh(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(evMsg, evFcAdd,
			`data: {"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","id":"fc1","call_id":"c1","name":"shell","arguments":"{}"}}`,
			`data: {"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"message","id":"m1","role":"assistant","content":[]},{"type":"function_call","id":"fc1","call_id":"c1","name":"shell","arguments":"{}"}]}}`))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{"gpt-5.4"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"relay/gpt-5.4","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`))
	req.Header.Set("User-Agent", "muse-build/1.4.14 (non-interactive; linux-x86_64)")
	New().Handler().ServeHTTP(rec, req)
	if streamed, ended := phases(rec.Body.String()); rec.Code != 200 || len(streamed) != 1 || len(ended) != 1 || streamed[0] != "" || ended[0] != "" {
		t.Fatalf("%d streamed %q ended %q\n%s", rec.Code, streamed, ended, rec.Body)
	}
}

// Muse reported a translated Chat stream: text followed by a call. A
// Codex client of the same model still folds the text as commentary.
func TestMuseTranslatedChat(t *testing.T) {
	fresh(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Checking."}}]}`,
			`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"shell","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`,
			"data: [DONE]"))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "chat", Name: "Chat", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New().Handler()
	for _, tc := range []struct{ ua, want string }{
		{"muse-build/1.4.14", ""},
		{"codex_cli_rs/0.55.0", "commentary"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"chat/m","stream":true,"input":"hi","tools":[{"type":"function","name":"shell","parameters":{"type":"object"}}]}`))
		req.Header.Set("User-Agent", tc.ua)
		s.ServeHTTP(rec, req)
		body := rec.Body.String()
		a, b := phases(body)
		if rec.Code != 200 || len(a) != 1 || len(b) != 1 || a[0] != tc.want || b[0] != tc.want || !strings.Contains(body, `"function_call"`) {
			t.Fatalf("%s: %d streamed %q ended %q\n%s", tc.ua, rec.Code, a, b, body)
		}
	}
}
