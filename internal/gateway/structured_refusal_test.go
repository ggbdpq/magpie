package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A Chat upstream's structured refusal — the words OpenAI's docs give it
// in delta.refusal, ended by a plain finish_reason stop — reaches a
// Messages client as the refusal's own words and a refusal end, not as an
// empty reply ended end_turn (#10035, tianpeng-dev).
func TestChatRefusalReachesAnAnthropicClient(t *testing.T) {
	out := chatToAnthropic(t,
		`{"id":"x","choices":[{"index":0,"delta":{"role":"assistant","refusal":""}}]}`,
		`{"id":"x","choices":[{"index":0,"delta":{"refusal":"Cannot "}}]}`,
		`{"id":"x","choices":[{"index":0,"delta":{"refusal":"answer this question."}}]}`,
		`{"id":"x","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`[DONE]`,
	)
	var text strings.Builder
	var stop string
	for _, ev := range out {
		switch ev["type"] {
		case "content_block_delta":
			if d, ok := ev["delta"].(map[string]any); ok && d["type"] == "text_delta" {
				text.WriteString(d["text"].(string))
			}
		case "message_delta":
			if d, ok := ev["delta"].(map[string]any); ok {
				stop, _ = d["stop_reason"].(string)
			}
		}
	}
	if text.String() != "Cannot answer this question." {
		t.Fatalf("the refusal's words never reached the client: text = %q, want %q", text.String(), "Cannot answer this question.")
	}
	if stop != "refusal" {
		t.Fatalf("the reply ended stop_reason %q, want refusal: the client can't tell a refusal from an ordinary end", stop)
	}
}

// The same reply for a client that didn't stream: the refusal's words are
// the content and the stop reason names the refusal, where the reported
// reply came back with content: [] and stop_reason end_turn.
func TestChatRefusalAnsweredWhole(t *testing.T) {
	var d chatDecoder
	var col collector
	for _, c := range []string{
		`{"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","refusal":"Cannot answer this question."}}]}`,
		`{"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	} {
		if err := d.decode(c, col.add); err != nil {
			t.Fatal(err)
		}
	}
	out := render(provider.Anthropic, col.finish(), &Request{Model: "m"})
	var got struct {
		Content    []map[string]any `json:"content"`
		StopReason string           `json:"stop_reason"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 1 || got.Content[0]["type"] != "text" || got.Content[0]["text"] != "Cannot answer this question." {
		t.Fatalf("the refusal came back as %v, want one text block with its words:\n%s", got.Content, out)
	}
	if got.StopReason != "refusal" {
		t.Fatalf("stop_reason = %q, want refusal:\n%s", got.StopReason, out)
	}
}

// A Responses upstream's refusal, streamed as the docs' events give it,
// reaches a Messages client the same way (#10035).
func TestResponsesRefusalReachesAnAnthropicClient(t *testing.T) {
	evs := translateStream(t, provider.Responses, provider.Anthropic,
		`{"type":"response.created","response":{"id":"r1","model":"m"}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","role":"assistant","id":"msg_1","content":[]}}`,
		`{"type":"response.content_part.added","item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"refusal","refusal":""}}`,
		`{"type":"response.refusal.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"Cannot "}`,
		`{"type":"response.refusal.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"answer this question."}`,
		`{"type":"response.refusal.done","item_id":"msg_1","output_index":0,"content_index":0,"refusal":"Cannot answer this question."}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","id":"msg_1","status":"completed","content":[{"type":"refusal","refusal":"Cannot answer this question."}]}}`,
		`{"type":"response.completed","response":{"id":"r1","status":"completed","output":[{"type":"message","role":"assistant","id":"msg_1","status":"completed","content":[{"type":"refusal","refusal":"Cannot answer this question."}]}],"usage":{"input_tokens":1,"output_tokens":2}}}`,
	)
	var text strings.Builder
	var stop string
	for _, ev := range evs {
		switch ev["type"] {
		case "content_block_delta":
			if d, ok := ev["delta"].(map[string]any); ok && d["type"] == "text_delta" {
				text.WriteString(d["text"].(string))
			}
		case "message_delta":
			if d, ok := ev["delta"].(map[string]any); ok {
				stop, _ = d["stop_reason"].(string)
			}
		}
	}
	if text.String() != "Cannot answer this question." {
		t.Fatalf("the refusal's words never reached the client: text = %q, want %q", text.String(), "Cannot answer this question.")
	}
	if stop != "refusal" {
		t.Fatalf("the reply ended stop_reason %q, want refusal", stop)
	}
}

// The same reply for a client that didn't stream.
func TestResponsesRefusalAnsweredWhole(t *testing.T) {
	out := translateWhole(t, provider.Responses, provider.Anthropic,
		`{"type":"response.created","response":{"id":"r1","model":"m"}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","role":"assistant","id":"msg_1","content":[]}}`,
		`{"type":"response.refusal.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"Cannot answer this question."}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","id":"msg_1","status":"completed","content":[{"type":"refusal","refusal":"Cannot answer this question."}]}}`,
		`{"type":"response.completed","response":{"id":"r1","status":"completed","output":[{"type":"message","role":"assistant","id":"msg_1","status":"completed","content":[{"type":"refusal","refusal":"Cannot answer this question."}]}],"usage":{"input_tokens":1,"output_tokens":2}}}`,
	)
	var got struct {
		Content    []map[string]any `json:"content"`
		StopReason string           `json:"stop_reason"`
	}
	b, _ := json.Marshal(out)
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 1 || got.Content[0]["type"] != "text" || got.Content[0]["text"] != "Cannot answer this question." {
		t.Fatalf("the refusal came back as %v, want one text block with its words", got.Content)
	}
	if got.StopReason != "refusal" {
		t.Fatalf("stop_reason = %q, want refusal", got.StopReason)
	}
}

// wholeBodyLines reads a vendor's whole reply as the data lines of the
// stream it stands for (streamedWhole, whole_stream.go), as a translation
// of a provider asked whole reads it.
func wholeBodyLines(t *testing.T, proto provider.Protocol, body string) []string {
	t.Helper()
	var lines []string
	for _, e := range wholeEvents(proto, []byte(body)) {
		if s, ok := e.data.(string); ok {
			lines = append(lines, s)
			continue
		}
		b, err := json.Marshal(e.data)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(b))
	}
	return lines
}

// A provider asked whole (StreamOff, wholeAsAsked) answers a refusal in
// message.refusal; its whole body goes to the decoder as the stream it
// stands for, and the refusal must survive the fabrication (#10035).
func TestChatWholeBodyRefusalKeepsItsWords(t *testing.T) {
	body := `{"id":"c1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","refusal":"Cannot answer this question."},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2}}`
	out := translateWhole(t, provider.Chat, provider.Anthropic, wholeBodyLines(t, provider.Chat, body)...)
	var got struct {
		Content    []map[string]any `json:"content"`
		StopReason string           `json:"stop_reason"`
	}
	b, _ := json.Marshal(out)
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 1 || got.Content[0]["type"] != "text" || got.Content[0]["text"] != "Cannot answer this question." {
		t.Fatalf("the refusal came back as %v, want one text block with its words", got.Content)
	}
	if got.StopReason != "refusal" {
		t.Fatalf("stop_reason = %q, want refusal", got.StopReason)
	}
}

// The same for a Responses body whose message carries a refusal part.
func TestResponsesWholeBodyRefusalKeepsItsWords(t *testing.T) {
	body := `{"id":"r1","object":"response","status":"completed","model":"m","output":[{"type":"message","role":"assistant","id":"msg_1","status":"completed","content":[{"type":"refusal","refusal":"Cannot answer this question."}]}],"usage":{"input_tokens":1,"output_tokens":2}}`
	out := translateWhole(t, provider.Responses, provider.Anthropic, wholeBodyLines(t, provider.Responses, body)...)
	var got struct {
		Content    []map[string]any `json:"content"`
		StopReason string           `json:"stop_reason"`
	}
	b, _ := json.Marshal(out)
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 1 || got.Content[0]["type"] != "text" || got.Content[0]["text"] != "Cannot answer this question." {
		t.Fatalf("the refusal came back as %v, want one text block with its words", got.Content)
	}
	if got.StopReason != "refusal" {
		t.Fatalf("stop_reason = %q, want refusal", got.StopReason)
	}
}
