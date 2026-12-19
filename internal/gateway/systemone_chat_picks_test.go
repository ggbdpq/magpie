package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// #9304: chat picks don't choose the model for a decision. The same
// name still isn't served for chat, and an explicit disable still wins.
func TestSystemOneChatPicks(t *testing.T) {
	const path = "/v1/systemone"
	const question = `,"state":"a torn parcel","questions":{"visible_damage":{"type":"noul","instructions":"Is there visible damage?"}}}`
	t.Run("decision provider", func(t *testing.T) {
		a, b := tickedOf(t)
		up := &systemOneUp{reply: parcelSystemOneReply}
		srv := httptest.NewServer(up)
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{ID: "judge", Name: "Judge", Key: "k", Decide: srv.URL + "/v1", Models: []string{"m5"}}); err != nil {
			t.Fatal(err)
		}
		s := New()
		if code, body := sendTo(s, path, `{"model":"m5"`+question); code != 200 {
			t.Fatalf("decision: %d %s", code, body)
		}
		if calls := up.asked(); len(calls) != 1 || calls[0]["model"] != "m5" || len(a.tried)+len(b.tried) != 0 {
			t.Fatalf("decision calls %v, chat %v %v", calls, a.tried, b.tried)
		}
		if err := provider.SetDisabledModels([]string{"judge/m5"}); err != nil {
			t.Fatal(err)
		}
		if code, body := sendTo(s, path, `{"model":"m5"`+question); code != 403 || !strings.Contains(body, "disabled") || len(up.asked()) != 1 {
			t.Fatalf("disabled: %d %s", code, body)
		}
	})
	t.Run("OpenAI Decisions", func(t *testing.T) {
		up, other := decidingProviders(t)
		// Leave a single chat listing for the bare id, unticked.
		if err := provider.SetModels("relay", []string{"other"}); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive("openai", "http://api.openai.com/v1", []catalog.Model{{ID: "gpt-6-sol", Context: 128000}, {ID: "gpt-6-luna", Context: 128000}}); err != nil {
			t.Fatal(err)
		}
		s := New()
		if code, body := sendTo(s, "/v1/chat/completions", `{"model":"gpt-6-luna","messages":[{"role":"user","content":"hi"}]}`); code != 403 || !strings.Contains(body, "ticked") {
			t.Fatalf("unticked chat: %d %s", code, body)
		}
		if code, body := sendTo(s, path, `{"model":"gpt-6-luna"`+question); code != 200 || !strings.Contains(body, `"noul":0.92`) {
			t.Fatalf("Decisions: %d %s", code, body)
		}
		if calls := up.all(); len(calls) != 1 || calls[0].body["model"] != "gpt-6-luna" || calls[0].path != "/v1/decisions" || len(other.all()) != 0 {
			t.Fatalf("Decisions calls %v, other %v", calls, other.all())
		}
		if err := provider.SetDisabledModels([]string{"openai/gpt-6-luna"}); err != nil {
			t.Fatal(err)
		}
		if code, body := sendTo(s, path, `{"model":"gpt-6-luna"`+question); code != 403 || !strings.Contains(body, "disabled") || len(up.all()) != 1 {
			t.Fatalf("disabled: %d %s", code, body)
		}
	})
}
