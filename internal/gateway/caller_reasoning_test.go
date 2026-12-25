package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #11188: LiteLLM routes the next turn to a model that turns away the
// thinking its previous model gave the client, and wants back itself.
func TestChatCallerWrittenReasoning(t *testing.T) {
	const muse = "meta/muse-ember-1.1"
	const deep = "deepseek/deepseek-v4-flash"
	const refusal = "Input cannot contain caller-written reasoning text. On `/v1/responses`, remove `content` from reasoning items and replay the original `encrypted_content`, or use `previous_response_id`. On `/v1/chat/completions`, remove `reasoning_content` and `reasoning` from assistant messages."
	f := &fake{t: t, reply: chatWholeOK, ctype: "application/json"}
	f.refuse = func(b []byte) (int, string) {
		if topGet(b, "model").String() == muse && (bodyHas(b, `"reasoning_content":"first"`) || bodyHas(b, `"reasoning":"second"`)) {
			return 400, `{"message":"litellm.BadRequestError: NovaException - {\"error\":{\"message\":\"` + refusal + `\"}}"}`
		}
		return 0, ""
	}
	up := setup(t, provider.Chat, f)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{muse, deep}, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	srv := New()
	const history = `[{"role":"user","content":"hi","reasoning":"keep"},{"role":"assistant","content":"one","reasoning_content":"first","reasoning":{"id":"opaque"}},{"role":"assistant","content":"two","reasoning":"second","reasoning_details":[{"text":"leave"}]},{"role":"user","content":"next"}]`
	const trimmed = `[{"role":"user","content":"hi","reasoning":"keep"},{"role":"assistant","content":"one","reasoning":{"id":"opaque"}},{"role":"assistant","content":"two","reasoning_details":[{"text":"leave"}]},{"role":"user","content":"next"}]`
	for _, tc := range []struct {
		model string
		calls int
		want  string
	}{{muse, 2, trimmed}, {muse, 1, trimmed}, {deep, 1, history}} {
		f.calls = 0
		req := `{"model":"fake/` + tc.model + `","stream":false,"messages":` + history + `}`
		code, body := postTo(t, srv, "/v1/chat/completions", req)
		if code != 200 || f.calls != tc.calls {
			t.Fatalf("%s: %d after %d calls, want 200 after %d: %s", tc.model, code, f.calls, tc.calls, body)
		}
		sameJSON(t, []byte(topGet(f.got, "messages").Raw), tc.want)
	}
}
