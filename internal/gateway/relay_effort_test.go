package gateway

// A request relayed as it came (passthrough) carries the effort word the
// agent sent. "none" is magpie's own off level (offAsNone), which a Chat
// request asking it is read as asking to think least (effortOf). On a
// model whose levels magpie knows, the relay goes out fitted to those
// (fitFor): a Qwen4 LAN that takes xhigh, high, low and off alone is
// asked at low. On a model whose levels magpie doesn't know, none goes
// as sent; the vendor refusing it naming the levels it takes — "unsupported
// reasoning_effort value: 'none', expected one of ('xhigh', 'high',
// 'low', 'off')" (HCX0426) — is asked again at the least the model
// reasons at, and at low from then on.

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// relayNone answers a relayed Chat request asked at none with the refusal
// HCX0426's Qwen4 LAN gave, so a test that lets none through fails on it.
func relayNone() func(body []byte) (int, string) {
	return func(body []byte) (int, string) {
		var asked map[string]any
		if json.Unmarshal(body, &asked) == nil {
			if e, _ := asked["reasoning_effort"].(string); e == "none" {
				return 400, `{"error":{"message":"Qwen4-35B-A3B (LAN): unsupported reasoning_effort value: 'none', expected one of ('xhigh', 'high', 'low', 'off') (HTTP 400)","type":"BadRequestError","param":null,"code":400}}`
			}
		}
		return 0, ""
	}
}

// relayedEffort posts a Chat request asking reasoning_effort none and
// reads back what the upstream was asked, with the client's own status.
// levels nil asks a model whose levels aren't known; refuseNone answers
// none with HCX0426's refusal.
func relayedEffort(t *testing.T, levels []string, refuseNone bool) (int, map[string]any) {
	t.Helper()
	f := &fake{t: t, reply: sse(
		`data: {"id":"c1","model":"m1","choices":[{"delta":{"role":"assistant","content":"hi"}}]}`,
		`data: {"id":"c1","choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`)}
	if refuseNone {
		f.refuse = relayNone()
	}
	up := setup(t, provider.Chat, f)
	if levels != nil {
		if err := catalog.SaveLive("fake", up.URL+"/v1", []catalog.Model{{ID: "m1", Context: 128000, Efforts: levels}}); err != nil {
			t.Fatal(err)
		}
	}
	body := `{"model":"m1","max_tokens":16,"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"none"}`
	code, _ := post(t, "/v1/chat/completions", body)
	var asked map[string]any
	json.Unmarshal(f.got, &asked)
	return code, asked
}

func TestRelayEffortNoneAtLevelUpstreamTakes(t *testing.T) {
	// the levels HCX0426's Qwen4 LAN names none outside of: asked at the
	// least the model reasons at, as the built-again request is
	code, asked := relayedEffort(t, []string{"xhigh", "high", "low", "off"}, true)
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	if got, _ := asked["reasoning_effort"].(string); got != "low" {
		t.Errorf("relayed reasoning_effort %q, want the level the model takes (low)", got)
	}
}

// A model whose list names none keeps it: the off the agent asked is an
// off the model can do.
func TestRelayEffortNoneKeptOnAModelThatTakesIt(t *testing.T) {
	code, asked := relayedEffort(t, []string{"none", "low", "high"}, false)
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	if got, _ := asked["reasoning_effort"].(string); got != "none" {
		t.Errorf("relayed reasoning_effort %q, want none kept", got)
	}
}

// Levels the catalog doesn't name: none goes as sent, and the refusal
// naming the levels strongest first — no "low" next to a "medium"/"high",
// the order Command Code answers in — is still the error that names them:
// asked again at the least the model reasons at, and at low from then on.
func TestRelayEffortNoneRefusedNamingLevelsStrongestFirst(t *testing.T) {
	f := &fake{t: t, ctype: "application/json", reply: `{"id":"c1","choices":[]}`}
	f.refuse = relayNone()
	setup(t, provider.Chat, f)
	srv := New()
	for turn, calls := range []int{2, 1} {
		f.calls = 0
		code, body := postTo(t, srv, "/v1/chat/completions", `{"model":"m1","max_tokens":16,"messages":[{"role":"user","content":"ok?"}],"reasoning_effort":"none"}`)
		if code != 200 || f.calls != calls || !bytes.Contains(f.got, []byte(`"reasoning_effort":"low"`)) {
			t.Fatalf("turn %d: %d %s after %d calls, last sent %s", turn+1, code, body, f.calls, f.got)
		}
	}
}
