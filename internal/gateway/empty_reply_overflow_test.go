package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #7601: when an upstream answers HTTP 200 with an empty reply (reasoning
// only, no text or tool call) and its own reported prompt token count
// exceeds the model's context window, treat it as an overflow (HTTP 400
// "prompt is too long") immediately — no in-place empty retry, no outer
// retry, skip mates of the same provider+model via withRoom, and record
// behindOverflow for the conversation. Sub-window empty replies keep the
// existing retry behavior. The words are said through emptyReplyFailed,
// the one seam every empty-reply failure is said through — translated
// streaming, translated whole, relayed Chat SSE, and the reasoned-then-
// stopped faces of it (#7446's chatThoughtEmpty).
func TestGeminiEmptyReplyOverWindowIsOverflow(t *testing.T) {
	geminiEmpty := func(promptTokens, cachedTokens int) string {
		// Gemini SSE: reasoning-only thought part + STOP + usageMetadata.
		ev1 := `{"candidates":[{"content":{"role":"model","parts":[{"thought":true,"text":"thinking..."}]}}],"modelVersion":"gemini-4-hydrogen"}`
		ev2 := `{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":` +
			itoa(promptTokens) + `,"cachedContentTokenCount":` + itoa(cachedTokens) + `,"candidatesTokenCount":4,"thoughtsTokenCount":212,"totalTokenCount":` + itoa(promptTokens+216) + `},"modelVersion":"gemini-4-hydrogen"}`
		return "data: " + ev1 + "\n\ndata: " + ev2 + "\n\n"
	}
	geminiOK := func(text string) string {
		ev := `{"candidates":[{"content":{"role":"model","parts":[{"text":"` + text + `"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":5,"totalTokenCount":105},"modelVersion":"gemini-4-hydrogen"}`
		return "data: " + ev + "\n\n"
	}
	// chatThoughtOver is #7446's stream (chatThoughtStop) whose usage frame
	// counts the prompt past the window: reasoning deltas, finish_reason
	// "stop", and a usage frame that counted the prompt over any window.
	chatThoughtOver := func(promptTokens int) string {
		return sse(
			`data: {"id":"r1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
			`data: {"id":"r1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"reasoning_content":"let me call read_file next"}}]}`,
			`data: {"id":"r1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: {"id":"r1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":`+itoa(promptTokens)+`,"completion_tokens":320,"total_tokens":`+itoa(promptTokens+320)+`,"completion_tokens_details":{"reasoning_tokens":320}}}`,
			`data: [DONE]`)
	}
	// wholeThought is the whole JSON reply of the same shape, for a
	// client that asked stream:false (passthrough's wholeHold).
	wholeThought := func(promptTokens int) string {
		return `{"id":"r1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"plan to call tool"},"finish_reason":"stop"}],"usage":{"prompt_tokens_details":{"cached_tokens":900000},"prompt_tokens":` + itoa(promptTokens) + `,"completion_tokens":320,"total_tokens":` + itoa(promptTokens+320) + `}}`
	}

	t.Run("translated_streaming_over_window", func(t *testing.T) {
		fresh(t)
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, geminiEmpty(1549512, 1544443))
		}))
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{
			ID:       "goog",
			Name:     "Google",
			Key:      "k",
			Gemini:   srv.URL,
			Models:   []string{"models/gemini-4-hydrogen"},
			Contexts: map[string]int{"models/gemini-4-hydrogen": 1048576},
		}); err != nil {
			t.Fatal(err)
		}
		h := New().Handler()
		body := `{"model":"goog/models/gemini-4-hydrogen","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		// a stream that began (the reasoning was held and told) ends with
		// the failure said in it: the overflow's words and code, not the
		// empty reply's "try again", and no ask again of any account
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (the stream's failure said in it); body = %s", rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), "prompt is too long") || strings.Contains(rec.Body.String(), "try again") {
			t.Fatalf("body = %s, want the overflow said, not the empty reply's ask again", rec.Body)
		}
		if !strings.Contains(rec.Body.String(), "context_length_exceeded") {
			t.Fatalf("body = %s, want the code an agent compacts on", rec.Body)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("upstream called %d times, want 1 (no empty-reply retry on overflow)", got)
		}
	})

	t.Run("translated_streaming_sub_window_still_retries", func(t *testing.T) {
		fresh(t)
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			n := calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if n == 1 {
				_, _ = io.WriteString(w, geminiEmpty(338316, 300000))
				return
			}
			_, _ = io.WriteString(w, geminiOK("recovered"))
		}))
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{
			ID:       "goog",
			Name:     "Google",
			Key:      "k",
			Gemini:   srv.URL,
			Models:   []string{"models/gemini-4-hydrogen"},
			Contexts: map[string]int{"models/gemini-4-hydrogen": 1048576},
		}); err != nil {
			t.Fatal(err)
		}
		h := New().Handler()
		body := `{"model":"goog/models/gemini-4-hydrogen","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), "recovered") {
			t.Fatalf("body = %s, want recovered", rec.Body)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("upstream called %d times, want 2", got)
		}
	})

	t.Run("group_failover_and_behind_overflow", func(t *testing.T) {
		fresh(t)
		var gCalls, dsCalls atomic.Int32
		gSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			gCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, geminiEmpty(1549512, 1544443))
		}))
		t.Cleanup(gSrv.Close)
		dsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			dsCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, sse(
				`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_ds","type":"message","role":"assistant","model":"deepseek-v4.1-flash","content":[],"usage":{"input_tokens":10}}}`,
				`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"from-deepseek"}}`,
				`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
				`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
				`event: message_stop`+"\n"+`data: {"type":"message_stop"}`))
		}))
		t.Cleanup(dsSrv.Close)
		if err := provider.Save(provider.Provider{
			ID:       "goog",
			Name:     "Google",
			Key:      "k1",
			Keys:     []provider.KeyAccount{{Name: "k1", Key: "k1"}, {Name: "k2", Key: "k2"}},
			Gemini:   gSrv.URL,
			Models:   []string{"models/gemini-4-hydrogen"},
			Contexts: map[string]int{"models/gemini-4-hydrogen": 1048576},
		}); err != nil {
			t.Fatal(err)
		}
		if err := provider.Save(provider.Provider{
			ID:        "ds",
			Name:      "DeepSeek",
			Key:       "k",
			Anthropic: dsSrv.URL,
			Models:    []string{"deepseek-v4.1-flash"},
			Contexts:  map[string]int{"deepseek-v4.1-flash": 1048576},
		}); err != nil {
			t.Fatal(err)
		}
		if err := provider.SaveGroup(provider.Group{
			ID:      "mix",
			Name:    "mix",
			Members: []string{"goog/models/gemini-4-hydrogen", "ds/deepseek-v4.1-flash"},
			Routing: provider.Ordered,
		}); err != nil {
			t.Fatal(err)
		}
		h := New().Handler()
		body := `{"model":"group/mix","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"long conversation"}]}`

		// Turn 1: Google key 1 overflows on empty reply -> skips key 2, fails over to DeepSeek.
		req1 := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
		req1.Header.Set("X-Session-Id", "sess-7601")
		rec1 := httptest.NewRecorder()
		h.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), "from-deepseek") {
			t.Fatalf("turn 1: status %d body %s", rec1.Code, rec1.Body)
		}
		if got := gCalls.Load(); got != 1 {
			t.Fatalf("turn 1: google called %d times, want 1 (key 2 skipped via withRoom)", got)
		}
		if got := dsCalls.Load(); got != 1 {
			t.Fatalf("turn 1: deepseek called %d times, want 1", got)
		}

		// Turn 2: behindOverflow puts Google behind DeepSeek for the same conversation.
		req2 := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
		req2.Header.Set("X-Session-Id", "sess-7601")
		rec2 := httptest.NewRecorder()
		h.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "from-deepseek") {
			t.Fatalf("turn 2: status %d body %s", rec2.Code, rec2.Body)
		}
		if got := gCalls.Load(); got != 1 {
			t.Fatalf("turn 2: google called %d times total, want 1 (behindOverflow should go straight to deepseek)", got)
		}
		if got := dsCalls.Load(); got != 2 {
			t.Fatalf("turn 2: deepseek called %d times, want 2", got)
		}
	})

	t.Run("translated_non_streaming_over_window", func(t *testing.T) {
		fresh(t)
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, geminiEmpty(1549512, 1544443))
		}))
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{
			ID:       "goog",
			Name:     "Google",
			Key:      "k",
			Gemini:   srv.URL,
			Models:   []string{"models/gemini-4-hydrogen"},
			Contexts: map[string]int{"models/gemini-4-hydrogen": 1048576},
		}); err != nil {
			t.Fatal(err)
		}
		h := New().Handler()
		body := `{"model":"goog/models/gemini-4-hydrogen","max_tokens":64,"stream":false,"messages":[{"role":"user","content":"hi"}]}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body)
		}
		if !strings.Contains(strings.ToLower(rec.Body.String()), "prompt is too long") {
			t.Fatalf("body = %s, want prompt is too long", rec.Body)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("upstream called %d times, want 1", got)
		}
	})

	t.Run("relayed_chat_sse_over_window", func(t *testing.T) {
		fresh(t)
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			// Copilot-style Chat SSE empty reply: usage only (1.28M > 983K window), no content or finish_reason.
			_, _ = io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":1288460,"completion_tokens":32,"completion_tokens_details":{"reasoning_tokens":24}}}`+"\n\ndata: [DONE]\n\n")
		}))
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{
			ID:       "cop",
			Name:     "Copilot",
			Key:      "k",
			Chat:     srv.URL,
			Models:   []string{"gemini-4-hydrogen"},
			Contexts: map[string]int{"gemini-4-hydrogen": 983040},
		}); err != nil {
			t.Fatal(err)
		}
		h := New().Handler()
		body := `{"model":"cop/gemini-4-hydrogen","stream":true,"messages":[{"role":"user","content":"hi"}]}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
		// a relayed stream fails as an error event of it, held back till
		// now: the overflow's words, not the empty reply's "try again",
		// and no ask again of any account
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (the stream's failure said in it); body = %s", rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), "prompt is too long") || strings.Contains(rec.Body.String(), "try again") {
			t.Fatalf("body = %s, want the overflow said, not the empty reply's ask again", rec.Body)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("upstream called %d times, want 1", got)
		}
	})

	t.Run("relayed_chat_sse_reasoned_empty_over_window", func(t *testing.T) {
		fresh(t)
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, chatThoughtOver(1288460))
		}))
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{
			ID:       "cop",
			Name:     "Copilot",
			Key:      "k1",
			Keys:     []provider.KeyAccount{{Name: "k1", Key: "k1"}, {Name: "k2", Key: "k2"}},
			Chat:     srv.URL,
			Models:   []string{"gemini-4-hydrogen"},
			Contexts: map[string]int{"gemini-4-hydrogen": 983040},
		}); err != nil {
			t.Fatal(err)
		}
		h := New().Handler()
		body := `{"model":"cop/gemini-4-hydrogen","stream":true,"messages":[{"role":"user","content":"hi"}]}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
		// the reasoned-then-stopped face (#7446's chatThoughtEmpty) said
		// through emptyReplyFailed: over the window it is the overflow's
		// words the agent reads, not the empty reply's "try again". The
		// model's second key is asked (its mates are asked last), and its
		// empty reply comes back the same: two billed asks, then the truth.
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (the stream's failure said in it); body = %s", rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), "prompt is too long") || strings.Contains(rec.Body.String(), "try again") {
			t.Fatalf("body = %s, want the overflow said, not the empty reply's ask again", rec.Body)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("upstream called %d times, want 1 (an overflow asks no mate: the second key serves the same window)", got)
		}
	})

	t.Run("relayed_chat_sse_reasoned_empty_sub_window_still_ask_again", func(t *testing.T) {
		fresh(t)
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			n := calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if n == 1 {
				// under the 983040 window: the empty reply's error, and the
				// model's second key asked, where an answer now and then comes
				_, _ = io.WriteString(w, chatThoughtOver(1200))
				return
			}
			_, _ = io.WriteString(w, sse(
				`data: {"id":"r2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
				`data: {"id":"r2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"recovered"}}]}`,
				`data: {"id":"r2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":2,"total_tokens":102}}`,
				`data: [DONE]`))
		}))
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{
			ID:       "cop",
			Name:     "Copilot",
			Key:      "k1",
			Keys:     []provider.KeyAccount{{Name: "k1", Key: "k1"}, {Name: "k2", Key: "k2"}},
			Chat:     srv.URL,
			Models:   []string{"gemini-4-hydrogen"},
			Contexts: map[string]int{"gemini-4-hydrogen": 983040},
		}); err != nil {
			t.Fatal(err)
		}
		h := New().Handler()
		body := `{"model":"cop/gemini-4-hydrogen","stream":true,"messages":[{"role":"user","content":"hi"}]}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), "recovered") {
			t.Fatalf("body = %s, want recovered", rec.Body)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("upstream called %d times, want 2", got)
		}
	})

	t.Run("relayed_chat_sse_reasoned_empty_group_other_model_first", func(t *testing.T) {
		fresh(t)
		var gCalls, dsCalls atomic.Int32
		gSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			gCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, chatThoughtOver(1288460))
		}))
		t.Cleanup(gSrv.Close)
		dsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			dsCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, sse(
				`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_ds","type":"message","role":"assistant","model":"deepseek-v4.1-flash","content":[],"usage":{"input_tokens":10}}}`,
				`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"from-deepseek"}}`,
				`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
				`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
				`event: message_stop`+"\n"+`data: {"type":"message_stop"}`))
		}))
		t.Cleanup(dsSrv.Close)
		if err := provider.Save(provider.Provider{
			ID:       "cop",
			Name:     "Copilot",
			Key:      "k1",
			Keys:     []provider.KeyAccount{{Name: "k1", Key: "k1"}, {Name: "k2", Key: "k2"}},
			Chat:     gSrv.URL,
			Models:   []string{"gemini-4-hydrogen"},
			Contexts: map[string]int{"gemini-4-hydrogen": 983040},
		}); err != nil {
			t.Fatal(err)
		}
		if err := provider.Save(provider.Provider{
			ID:        "ds",
			Name:      "DeepSeek",
			Key:       "k",
			Anthropic: dsSrv.URL,
			Models:    []string{"deepseek-v4.1-flash"},
			Contexts:  map[string]int{"deepseek-v4.1-flash": 1048576},
		}); err != nil {
			t.Fatal(err)
		}
		if err := provider.SaveGroup(provider.Group{
			ID:      "mix",
			Name:    "mix",
			Members: []string{"cop/gemini-4-hydrogen", "ds/deepseek-v4.1-flash"},
			Routing: provider.Ordered,
		}); err != nil {
			t.Fatal(err)
		}
		h := New().Handler()
		body := `{"model":"group/mix","stream":true,"messages":[{"role":"user","content":"hi"}]}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
		// an empty reply whose vendor counted the prompt over the window is
		// no account's failure either: the group's next member — another
		// model, which may hold the conversation — is asked before the
		// model's own second key, as the sub-window empty reply's is.
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from-deepseek") {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "try again") {
			t.Fatalf("body = %s, want no empty-reply words said", rec.Body)
		}
		if got := gCalls.Load(); got != 1 {
			t.Fatalf("google called %d times, want 1 (key 2 asked last, behind another model)", got)
		}
		if got := dsCalls.Load(); got != 1 {
			t.Fatalf("deepseek called %d times, want 1", got)
		}
	})

	for _, tc := range []struct {
		name string
		n    int
	}{
		{"over", 1288460},
		{"at", 983040},
	} {
		t.Run("relayed_chat_whole_"+tc.name+"_window", func(t *testing.T) {
			fresh(t)
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, wholeThought(tc.n))
			}))
			t.Cleanup(srv.Close)
			if err := provider.Save(provider.Provider{
				ID:       "cop",
				Name:     "Copilot",
				Key:      "k",
				Chat:     srv.URL,
				Models:   []string{"gemini-4-hydrogen"},
				Contexts: map[string]int{"gemini-4-hydrogen": 983040},
			}); err != nil {
				t.Fatal(err)
			}
			h := New().Handler()
			body := `{"model":"cop/gemini-4-hydrogen","stream":false,"messages":[{"role":"user","content":"hi"}]}`
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
			// a reply held whole carries a real status: over the window it
			// fails 400 as the overflow it is, not 502 empty reply
			if tc.n == 983040 {
				if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), emptyReply) {
					t.Fatalf("cached tokens counted twice: %d %s", rec.Code, rec.Body)
				}
				return
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body)
			}
			if !strings.Contains(strings.ToLower(rec.Body.String()), "prompt is too long") || strings.Contains(rec.Body.String(), "try again") {
				t.Fatalf("body = %s, want the overflow said, not the empty reply's ask again", rec.Body)
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("upstream called %d times, want 1", got)
			}
		})
	}
}
