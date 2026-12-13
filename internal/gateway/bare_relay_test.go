package gateway

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// relayStream is the Messages stream a relay's own Messages endpoint
// writes for a reasoning model: real thinking, real text, then — bare,
// when bare is set — three content_block frames with an event: line and
// no data: line at all, just before message_delta (#10018's tail).
func relayStream(bare bool) string {
	s := sse(
		`event: message_start
data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"glm-5.3","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":6,"output_tokens":0}}}`,
		`event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"想一想"}}`,
		`event: content_block_stop
data: {"type":"content_block_stop","index":0}`,
		`event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你好"}}`,
		`event: content_block_stop
data: {"type":"content_block_stop","index":1}`,
		`event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
		`event: message_stop
data: {"type":"message_stop"}`,
	)
	if bare {
		return strings.Replace(s,
			"event: message_delta",
			"event: content_block_start\n\nevent: content_block_delta\n\nevent: content_block_stop\n\nevent: message_delta", 1)
	}
	return s
}

// bareLines is the reporter's stream linter: every event: line whose next
// line is not a data: line.
func bareLines(stream string) []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(stream))
	var ev string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event:") {
			ev = line
			continue
		}
		if ev != "" {
			if !strings.HasPrefix(line, "data:") {
				out = append(out, ev)
			}
			ev = ""
		}
	}
	if ev != "" {
		out = append(out, ev) // an event: line the reply ended on
	}
	return out
}

// TestRelayedBareEventsDropped: a relay's Messages endpoint ends its
// stream with three content_block frames that carry an event: line and no
// data: line at all. Nothing reads one — the SSE spec dispatches nothing
// for it, magpie's own reader drops it, and Claude Code's strict parser
// ends the turn on it — so what magpie hands out must carry a data: line
// on every content frame it names: the bare frames dropped, every event
// with content in it as it came.
func TestRelayedBareEventsDropped(t *testing.T) {
	for _, tt := range []struct {
		name  string
		bare  bool
		want  int // events the client reads
		bares int // bare events the client may not see
	}{
		{"bare frames dropped", true, 9, 0},
		{"a clean relay goes as it came", false, 9, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fake{t: t, reply: relayStream(tt.bare)}
			setup(t, provider.Anthropic, f)
			code, out := post(t, "/v1/messages", `{"model":"fake/m1","max_tokens":48,"stream":true,
				"messages":[{"role":"user","content":"只回复两个字：你好"}]}`)
			if code != 200 {
				t.Fatalf("status %d: %s", code, out)
			}
			if got := len(bareLines(out)); got != tt.bares {
				t.Fatalf("bare events = %d, want %d:\n%s", got, tt.bares, out)
			}
			if got := strings.Count(out, "\n\n"); got != tt.want {
				t.Fatalf("events = %d, want %d:\n%s", got, tt.want, out)
			}
			for _, ev := range []struct {
				what  string
				buf   string
				count int
			}{
				{"message_start", `{"type":"message_start"`, 1},
				{"thinking block", `"type":"thinking"`, 1},
				{"thinking text", `"thinking_delta","thinking":"想一想"`, 1},
				{"answer text", `"text_delta","text":"你好"`, 1},
				{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"`, 1},
				{"message_stop", `{"type":"message_stop"}`, 1},
				{"block starts", "event: content_block_start", 2},
				{"block deltas", "event: content_block_delta", 2},
				{"block stops", "event: content_block_stop", 2},
			} {
				if got := strings.Count(out, ev.buf); got != ev.count {
					t.Errorf("%s: %d, want %d:\n%s", ev.what, got, ev.count, out)
				}
			}
		})
	}
}

// TestBareTidyCutAnywhere: a stream cut at any byte gives the same lines
// as one read whole, as write feeds bareTidy its whole lines.
func TestBareTidyCutAnywhere(t *testing.T) {
	stream := relayStream(true)
	whole := relayThroughBare(t, stream, len(stream))
	for cut := 1; cut < len(stream); cut++ {
		if got := relayThroughBare(t, stream, cut); string(got) != string(whole) {
			t.Fatalf("cut at %d:\n got %s\nwant %s", cut, got, whole)
		}
	}
	if !strings.Contains(string(whole), `data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你好"}}`) {
		t.Errorf("an event with its data was dropped:\n%s", whole)
	}
	if got := bareLines(string(whole)); len(got) != 0 {
		t.Errorf("bare events left: %v\n%s", got, whole)
	}
}

// relayThroughBare feeds stream to a bareTidy the way write does: whole
// lines only, cut into chunk-byte reads, the reply's last open event
// flushed at the end.
func relayThroughBare(t *testing.T, stream string, chunk int) []byte {
	t.Helper()
	var tidy bareTidy
	var out, pending []byte
	for len(stream) > 0 {
		n := chunk
		if n > len(stream) {
			n = len(stream)
		}
		pending = append(pending, stream[:n]...)
		stream = stream[n:]
		if i := bytes.LastIndexByte(pending, '\n'); i >= 0 {
			out = append(out, tidy.lines(pending[:i+1])...)
			pending = append(pending[:0], pending[i+1:]...)
		}
	}
	return append(out, tidy.flush()...)
}

// chatStream is the OpenAI-compatible stream the relay's Chat endpoint
// writes for the same model: reasoning_content first, then the answer.
func chatStream(variant string) string {
	reason := `data: {"id":"x","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"想一想"}}]}`
	answer := `data: {"id":"x","choices":[{"index":0,"delta":{"content":"你好"}}]}`
	finish := `data: {"id":"x","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	done := `data: [DONE]`
	switch variant {
	case "plain":
		return sse(reason, answer, finish, done)
	case "empty-reason-tail":
		return sse(reason, answer,
			`data: {"id":"x","choices":[{"index":0,"delta":{"reasoning_content":""}}]}`,
			finish, done)
	case "empty-content-tail":
		return sse(reason, answer,
			`data: {"id":"x","choices":[{"index":0,"delta":{"content":""}}]}`,
			finish, done)
	case "reason-after-answer":
		return sse(reason, answer,
			`data: {"id":"x","choices":[{"index":0,"delta":{"reasoning_content":"又想"}}]}`,
			finish, done)
	case "reason-tail-with-estimate":
		return sse(reason, answer,
			`data: {"id":"x","choices":[{"index":0,"delta":{"reasoning_content":""},"glm_thinking_progress":{"total":3,"current":3}}]}`,
			finish, done)
	}
	return ""
}

// TestTranslatedMessagesStreamHasNoBareEvents: the Chat → Messages
// translation the report suspected, run through the gateway for every
// reply shape the provider could give, control ① on the Chat client and
// control ② with no reasoning_content: whatever the tail looks like, the
// client is handed an event: line only with its data: line after it.
func TestTranslatedMessagesStreamHasNoBareEvents(t *testing.T) {
	for _, variant := range []string{"plain", "empty-reason-tail", "empty-content-tail", "reason-after-answer", "reason-tail-with-estimate"} {
		t.Run("messages/"+variant, func(t *testing.T) {
			f := &fake{t: t, reply: chatStream(variant)}
			setup(t, provider.Chat, f)
			code, out := post(t, "/v1/messages", `{"model":"fake/m1","max_tokens":48,"stream":true,
				"messages":[{"role":"user","content":"只回复两个字：你好"}]}`)
			if code != 200 {
				t.Fatalf("%s: status %d: %s", variant, code, out)
			}
			if bare := bareLines(out); len(bare) != 0 {
				t.Errorf("%s: bare events: %v\n%s", variant, bare, out)
			}
		})
	}
	t.Run("chat-client/plain", func(t *testing.T) { // control ①: the Chat client
		f := &fake{t: t, reply: chatStream("plain")}
		setup(t, provider.Chat, f)
		code, out := post(t, "/v1/chat/completions", `{"model":"fake/m1","max_tokens":48,"stream":true,
			"messages":[{"role":"user","content":"只回复两个字：你好"}]}`)
		if code != 200 {
			t.Fatalf("status %d: %s", code, out)
		}
		if bare := bareLines(out); len(bare) != 0 {
			t.Errorf("bare events: %v\n%s", bare, out)
		}
	})
	t.Run("messages/no-reason", func(t *testing.T) { // control ②: no reasoning_content
		f := &fake{t: t, reply: sse(
			`data: {"id":"x","choices":[{"index":0,"delta":{"role":"assistant","content":"你好"}}]}`,
			`data: {"id":"x","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: [DONE]`)}
		setup(t, provider.Chat, f)
		code, out := post(t, "/v1/messages", `{"model":"fake/m1","max_tokens":48,"stream":true,
			"messages":[{"role":"user","content":"只回复两个字：你好"}]}`)
		if code != 200 {
			t.Fatalf("status %d: %s", code, out)
		}
		if bare := bareLines(out); len(bare) != 0 {
			t.Errorf("bare events: %v\n%s", bare, out)
		}
	})
}
