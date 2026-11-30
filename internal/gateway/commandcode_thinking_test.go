package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// #8255: Command Code's Anthropic endpoint began refusing a top-level
// thinking field with 400 "Invalid input at thinking" on 2026-11-26. It
// does so for every model and effort, so a request magpie sends with
// thinking can't go through at all.
func commandCodeThinkingRefusal() (int, string) {
	return 400, `{"error":{"message":"Invalid input at thinking","type":"invalid_request_error","code":"invalid_request_error"}}`
}

func commandCodeThinkingSetup(t *testing.T) (*fake, func(string) (int, string)) {
	t.Helper()
	fresh(t)
	f := &fake{t: t, ctype: "application/json", reply: anthropicWholeOK,
		refuse: func(b []byte) (int, string) {
			if gjson.GetBytes(b, "thinking").Exists() {
				return commandCodeThinkingRefusal()
			}
			return 0, ""
		}}
	up := setup(t, provider.Anthropic, f)
	if err := provider.Save(provider.Provider{ID: "commandcode", Name: "Command Code", Key: "k", Anthropic: up.URL,
		Models: []string{"deepseek/deepseek-v4.1-flash", "z-ai/glm-5.3-flash"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	return f, func(body string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
}

const commandCodeThinkingBody = `{"model":"commandcode/%s","max_tokens":32,"thinking":%s,"output_config":{"effort":"%s"},"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"thinking","thinking":"earlier","signature":""},{"type":"text","text":"ok"}]}]}`

// A refusal naming a field below thinking is not the top-level field's:
// nothing is learned, and the 400 goes back as it came.
func TestThinkingSubfieldRefusalDoesNotStripThinking(t *testing.T) {
	fresh(t)
	f := &fake{t: t, ctype: "application/json", refuse: func([]byte) (int, string) {
		return 400, `{"error":{"message":"Invalid input at thinking.display","type":"invalid_request_error"}}`
	}}
	up := setup(t, provider.Anthropic, f)
	if err := provider.Save(provider.Provider{ID: "commandcode", Name: "Command Code", Key: "k", Anthropic: up.URL,
		Models: []string{"deepseek/deepseek-v4.1-flash"}}); err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(strings.Replace(commandCodeThinkingBody, "%s", "deepseek/deepseek-v4.1-flash", 1),
		"%s", `{"type":"adaptive","display":"highlights"}`, 1)
	code, out := postTo(t, New(), "/v1/messages", body)
	if code != 400 || f.calls != 1 {
		t.Fatalf("status %d after %d calls: %s", code, f.calls, out)
	}
	if !gjson.GetBytes(f.got, "thinking").Exists() {
		t.Errorf("a subfield refusal stripped thinking: %s", f.got)
	}
}

func TestCommandCodeThinkingRefusalIsAskedAgainWithoutThinking(t *testing.T) {
	f, post := commandCodeThinkingSetup(t)
	for i, c := range []struct{ model, thinking, effort string }{
		{"deepseek/deepseek-v4.1-flash", `{"type":"adaptive","display":"summarized"}`, "max"},
		{"z-ai/glm-5.3-flash", `{"type":"disabled"}`, "low"},
	} {
		body := strings.Replace(strings.Replace(commandCodeThinkingBody, "%s", c.model, 1), "%s", c.thinking, 1)
		body = strings.Replace(body, "%s", c.effort, 1)
		// the first refusal teaches the provider; every later model and
		// effort goes without thinking from its first ask
		want := 1
		if i == 0 {
			want = 2
		}
		f.calls = 0
		code, out := post(body)
		if code != 200 || f.calls != want {
			t.Fatalf("%s/%s: status %d after %d calls, want %d: %s", c.model, c.effort, code, f.calls, want, out)
		}
		if gjson.GetBytes(f.got, "thinking").Exists() {
			t.Errorf("%s/%s was sent thinking again: %s", c.model, c.effort, f.got)
		}
		if !strings.Contains(string(f.got), `"thinking":"earlier"`) {
			t.Errorf("%s/%s lost its message's thinking block: %s", c.model, c.effort, f.got)
		}
		if got := gjson.GetBytes(f.got, "output_config.effort").String(); got != c.effort {
			t.Errorf("%s/%s effort went as %q: %s", c.model, c.effort, got, f.got)
		}
		f.calls = 0
		if code, out = post(body); code != 200 || f.calls != 1 {
			t.Fatalf("%s/%s again: status %d after %d calls: %s", c.model, c.effort, code, f.calls, out)
		}
	}
}
