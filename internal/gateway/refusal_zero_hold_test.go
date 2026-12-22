package gateway

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// claudeThoughtThenEnded is a Claude turn that reasoned and ended, saying
// nothing an agent shows (emptyEnded, #7446).
var claudeThoughtThenEnded = sse(`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"m1","role":"assistant","model":"m","content":[],"usage":{"input_tokens":2}}}`,
	`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Let me read core.py's APP_VERSION line quickly via grep."}}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
	`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
	`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":279}}`,
	`event: message_stop`+"\n"+`data: {"type":"message_stop"}`)

// stampWriter notes when the agent first had the reply's thinking and its
// text.
type stampWriter struct {
	http.ResponseWriter
	thinking, text time.Time
}

func (w *stampWriter) Write(b []byte) (int, error) {
	if w.thinking.IsZero() && bytes.Contains(b, []byte("thinking_delta")) {
		w.thinking = time.Now()
	}
	if w.text.IsZero() && bytes.Contains(b, []byte("text_delta")) {
		w.text = time.Now()
	}
	return w.ResponseWriter.Write(b)
}

// With RefusalRetries 0 no refusal is asked of a group's next member
// (refusalAsksAgain), so holding the member's reasoning for one only kept
// the client waiting with no byte at all, not even message_start, for the
// whole of the thinking — p50 47s, p90 101s to the first byte in the field
// (#11120). As the last member's is, the reasoning goes as it comes: the
// agent has it seconds before the text, and the next member is never asked.
func TestRefusalRetriesZeroStreamsReasoning(t *testing.T) {
	fresh(t)
	refusalRetries(t, 0)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		events := strings.SplitAfter(anthropicThoughtThenAnswered, "\n\n")
		for _, ev := range events[:4] { // message_start, thinking begun and said
			io.WriteString(w, ev)
		}
		f.Flush()
		time.Sleep(2 * time.Second)
		for _, ev := range events[4:] { // thinking stopped, text, end
			io.WriteString(w, ev)
		}
		f.Flush()
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"claude-opus-5-5"}, Anthropic: up.URL}); err != nil {
		t.Fatal(err)
	}
	b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "b", provider.Anthropic, b)
	refusalGroup(t, "a/claude-opus-5-5", "b/m")
	s := New()
	stamp := &stampWriter{ResponseWriter: httptest.NewRecorder()}
	s.Handler().ServeHTTP(stamp, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(claudeCodeAsk)))
	rec := stamp.ResponseWriter.(*httptest.ResponseRecorder)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "from a") || strings.Contains(rec.Body.String(), "from b") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if b.n != 0 {
		t.Fatalf("b asked %d", b.n)
	}
	if stamp.thinking.IsZero() || stamp.text.IsZero() {
		t.Fatalf("thinking or text never said: thinking %v, text %v", stamp.thinking, stamp.text)
	}
	if d := stamp.text.Sub(stamp.thinking); d < 1500*time.Millisecond {
		t.Fatalf("the agent had the thinking only with the text, %.1fs later: held for a refusal nobody was asked for", d.Seconds())
	}
}

// The same setting, a reply that ends with only its reasoning said: it is
// still an empty reply the group's next member answers (#6712, #7446),
// whether the reasoning went through as it came or was held.
func TestRefusalRetriesZeroReasonedEmptyFailsOver(t *testing.T) {
	fresh(t)
	refusalRetries(t, 0)
	a := &scripted{replies: []reply{{200, "text/event-stream", claudeThoughtThenEnded}}}
	b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "a", provider.Anthropic, a)
	pa, err := provider.Find("a")
	if err != nil {
		t.Fatal(err)
	}
	pa.Models = []string{"claude-opus-5-5"}
	if err := provider.Save(*pa); err != nil {
		t.Fatal(err)
	}
	scriptedOn(t, "b", provider.Anthropic, b)
	refusalGroup(t, "a/claude-opus-5-5", "b/m")
	s := New()
	code, body := sendTo(s, "/v1/messages", claudeCodeAsk)
	if code != 200 || !strings.Contains(body, "from b") || strings.Count(body, "event: message_start") != 1 {
		t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
	}
	if a.n != 1 || b.n != 1 {
		t.Fatalf("a asked %d, b asked %d", a.n, b.n)
	}
	r := lastRoute(s)
	if r.Tries[0].Rest != nil || !strings.Contains(r.Tries[0].Error, emptyReply) || r.Tries[1].Status != 200 {
		t.Fatalf("tries: %+v", r.Tries)
	}
}
