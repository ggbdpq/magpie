package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// WhiCCX0 (#11499): two dispatches inside a plugin are still one try
// with one bill. Only that try knows the number the plugin reported.
func TestPluginProviderAttempts(t *testing.T) {
	const header = "X-Gemini-Provider-Attempts"
	const answer = `{"id":"c","object":"chat.completion","model":"fake-1","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`
	cases := []struct {
		said   string
		stream bool
		want   string
	}{
		{"2", false, "2"}, {"1", true, "1"}, {"", false, ""},
		{"0", false, ""}, {"-1", false, ""}, {"2.5", false, ""}, {"2, 3", false, ""}, {"9007199254740992", false, ""},
	}
	t.Setenv("FAKE_PASSTHROUGH", "1") // ask for JSON and SSE as sent
	var calls atomic.Int32
	pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		i := int(calls.Add(1)) - 1
		w.Header().Set("Content-Type", "application/json")
		if i >= len(cases) {
			w.Header().Set(header, "3")
			w.WriteHeader(http.StatusBadGateway)
			io.WriteString(w, `{"error":{"message":"no valid batch"}}`)
			return
		}
		c := cases[i]
		if c.said != "" {
			for _, value := range strings.Split(c.said, ", ") {
				w.Header().Add(header, value)
			}
		}
		if c.stream {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"},"finish_reason":null}]}`+"\n\n")
			io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\ndata: [DONE]\n\n")
			return
		}
		io.WriteString(w, answer)
	}))
	s := New()
	for i, c := range cases {
		ask := fmt.Sprintf(`{"model":"%s/fake-1","messages":[{"role":"user","content":"hi"}],"stream":%t}`, pid, c.stream)
		status, body := sendTo(s, "/v1/chat/completions", ask)
		r := lastRoute(s)
		if status != 200 || !strings.Contains(body, "hello") || strings.Contains(body, "[DONE]") != c.stream || int(calls.Load()) != i+1 || len(r.Tries) != 1 || len(r.Usage) != 1 || r.Tokens != 8 {
			t.Fatalf("said %q: %d %s, calls=%d tries=%d usage=%+v tokens=%d", c.said, status, body, calls.Load(), len(r.Tries), r.Usage, r.Tokens)
		}
		b := mustJSON(r.Tries)
		if got := gjson.GetBytes(b, "0.providerAttempts").Raw; got != c.want {
			t.Errorf("said %q, stream %v: providerAttempts = %q, want %q", c.said, c.stream, got, c.want)
		}
	}
	// A failed plugin gives way to a direct provider. The latter's
	// identically named header says nothing about either try.
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(header, "9")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, answer)
	}))
	defer up.Close()
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Models: []string{"fake-1"}, Chat: up.URL + "/v1", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{Name: "Mixed", Members: []string{pid + "/fake-1", "other/fake-1"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	status, _ := sendTo(s, "/v1/chat/completions", mixedAsk)
	tries := lastRoute(s).Tries
	b := mustJSON(tries)
	if status != 200 || len(tries) != 2 || tries[0].Status != 502 || tries[1].Status != 200 || gjson.GetBytes(b, "0.providerAttempts").Raw != "3" || gjson.GetBytes(b, "1.providerAttempts").Exists() {
		t.Errorf("status %d, want providerAttempts on the failed plugin try only: %s", status, b)
	}
}

// A translated stream cut at its limit starts another try in place,
// on the same candidate. Only the first reply reports a count.
func TestPluginProviderAttemptsWhenAskingForRoom(t *testing.T) {
	t.Setenv("FAKE_KIMI_WORK", "1")
	v := &spender{needs: 16000}
	var calls atomic.Int32
	pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("X-Gemini-Provider-Attempts", "3")
		}
		v.ServeHTTP(w, r)
	}))
	s := New()
	code, body := askTurn(s, "one", "/v1/messages", fmt.Sprintf(`{"model":%q,"stream":true,"max_tokens":8192,"messages":[{"role":"user","content":"draw the page"}]}`, pid+"/k3d1-agent"))
	tries := lastRoute(s).Tries
	b := mustJSON(tries)
	asked := v.take()
	if code != 200 || !strings.Contains(body, spenderSays) || len(tries) != 2 || tries[0].Fail != failRoom || len(asked) != 2 {
		t.Fatalf("not split: %d %v %s", code, asked, body)
	}
	if gjson.GetBytes(b, "0.providerAttempts").Raw != "3" || gjson.GetBytes(b, "1.providerAttempts").Exists() {
		t.Errorf("expected providerAttempts on the first try only: %s", b)
	}
}
