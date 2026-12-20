package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// genaiParallel answers as an Anthropic endpoint that bridges to Gemini,
// which cannot enforce tool_choice.disable_parallel_tool_use: "GenAI
// functionCallingConfig cannot enforce Anthropic disable_parallel_tool_use"
// (Alger2020, #10879), with status. bridged is the model behind the
// bridge; any other model of the provider is served as Anthropic's.
type genaiParallel struct {
	status  int
	bridged string
	mu      sync.Mutex
	bodies  []string
}

func (v *genaiParallel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	v.mu.Lock()
	v.bodies = append(v.bodies, string(b))
	v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if gjson.GetBytes(b, "tool_choice.disable_parallel_tool_use").Bool() && gjson.GetBytes(b, "model").String() == v.bridged {
		w.WriteHeader(v.status)
		io.WriteString(w, `{"error":{"type":"bad_response_status_code","message":"Anyrouter: Error handling request GenAI functionCallingConfig cannot enforce Anthropic disable_parallel_tool_use\nrequest url: http://x:8080/y"}}`)
		return
	}
	io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
}

func (v *genaiParallel) sent() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.bodies...)
}

// #10879: an Anthropic endpoint bridging to Gemini refuses
// tool_choice.disable_parallel_tool_use, with a 500. The refusal was read
// as the upstream's own failure: every key of the provider failed in turn.
// Now it is asked again at once without that one member of tool_choice,
// and is sent none from then on for that model; whether it refuses with a
// 400 or a 500. Learned for the model that was refused alone: a Claude
// model on the same provider keeps the field.
func TestGenaiBridgeTakesNoDisableParallel(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			fresh(t)
			bridge := &genaiParallel{status: status, bridged: "gemini-4-neon-cc-format"}
			bSrv := httptest.NewServer(bridge)
			t.Cleanup(bSrv.Close)
			p := provider.Provider{ID: "bridge", Name: "Bridge", Key: "k", Anthropic: bSrv.URL, Models: []string{"gemini-4-neon-cc-format", "claude-sonnet-5-5"}}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			h := New().Handler()
			post := func(body string) *httptest.ResponseRecorder {
				t.Helper()
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
				return rec
			}
			const tools = `"tools":[{"name":"get_val","description":"get val","input_schema":{"type":"object","properties":{}}}],`
			ask := func(model string) string {
				return `{"model":"bridge/` + model + `","max_tokens":64,` + tools + `"messages":[{"role":"user","content":"Say OK"}],` +
					`"tool_choice":{"type":"auto","disable_parallel_tool_use":true}}`
			}
			if rec := post(ask("gemini-4-neon-cc-format")); rec.Code != 200 {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			sent := bridge.sent()
			if len(sent) != 2 || !strings.Contains(sent[0], `"disable_parallel_tool_use":true`) {
				t.Fatalf("the bridge was asked %d times, want the field once and then without it: %q", len(sent), sent)
			}
			again := sent[1]
			if strings.Contains(again, "disable_parallel_tool_use") {
				t.Fatalf("asked again with disable_parallel_tool_use: %s", again)
			}
			if tc := gjson.Get(again, "tool_choice"); tc.Raw != `{"type":"auto"}` {
				t.Errorf("the rest of tool_choice changed: %s", tc.Raw)
			}
			// learned: the next turn goes without it from the start
			post(ask("gemini-4-neon-cc-format"))
			if sent = bridge.sent(); len(sent) != 3 || strings.Contains(sent[2], "disable_parallel_tool_use") {
				t.Fatalf("after the refusal the bridge was sent %q", sent[2])
			}
			// a Claude model on the same provider is sent it as written
			if rec := post(ask("claude-sonnet-5-5")); rec.Code != 200 {
				t.Fatalf("a Claude model: status %d: %s", rec.Code, rec.Body)
			}
			if sent = bridge.sent(); len(sent) != 4 || !strings.Contains(sent[3], `"disable_parallel_tool_use":true`) {
				t.Fatalf("the Claude model was sent %q", sent[3])
			}
		})
	}
}

// Path A of #10879: a Responses request with parallel_tool_calls false,
// which buildAnthropic writes as tool_choice.disable_parallel_tool_use.
func TestResponsesParallelOffOnGenaiBridge(t *testing.T) {
	fresh(t)
	bridge := &genaiParallel{status: http.StatusInternalServerError, bridged: "gemini-4-neon-cc-format"}
	bSrv := httptest.NewServer(bridge)
	t.Cleanup(bSrv.Close)
	p := provider.Provider{ID: "bridge", Name: "Bridge", Key: "k", Anthropic: bSrv.URL, Models: []string{"gemini-4-neon-cc-format"}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(
		`{"model":"bridge/gemini-4-neon-cc-format","input":[{"role":"user","content":"Say OK"}],`+
			`"tools":[{"type":"function","name":"get_val","description":"get val","parameters":{"type":"object","properties":{}}}],`+
			`"parallel_tool_calls":false}`)))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	sent := bridge.sent()
	if len(sent) != 2 || !strings.Contains(sent[0], `"disable_parallel_tool_use":true`) || strings.Contains(sent[1], "disable_parallel_tool_use") {
		t.Fatalf("want the field once and then without it: %q", sent)
	}
}

// A 500 in other words is the upstream's own failure: nothing learned.
func TestDisableParallelNotReadFromOther500(t *testing.T) {
	fresh(t)
	s := New()
	p := provider.Provider{ID: "bridge", Name: "Bridge", Key: "k", Anthropic: "http://127.0.0.1:1", Models: []string{"gemini-4-neon-cc-format"}}
	body := []byte(`{"model":"gemini-4-neon-cc-format","messages":[],"tool_choice":{"type":"any","disable_parallel_tool_use":true}}`)
	for _, refusal := range [][]byte{
		[]byte(`{"error":{"message":"messages.1: upstream failed"}}`),
		[]byte(`{"error":{"message":"the request was too large"}}`),
	} {
		if s.refuseShapes(p, refusal, body) {
			t.Errorf("a shape learned from %q", refusal)
		}
	}
	if got := s.withoutRefusedShapes(p, body); strings.Contains(string(got), `"type":"any"`) && !strings.Contains(string(got), `"disable_parallel_tool_use":true`) {
		t.Errorf("disable_parallel_tool_use taken out unasked: %s", got)
	}
	// a refusal of it while the body doesn't send it teaches nothing
	if s.refuseShapes(p, []byte(`{"error":{"message":"GenAI functionCallingConfig cannot enforce Anthropic disable_parallel_tool_use"}}`),
		[]byte(`{"model":"gemini-4-neon-cc-format","messages":[],"tool_choice":{"type":"auto"}}`)) {
		t.Error("learned from a body without the field")
	}
}
