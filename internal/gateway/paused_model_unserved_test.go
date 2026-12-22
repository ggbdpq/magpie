package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// openmindsPaused400 is the 400 openminds answers for a model its vendor
// paused, as the reporter of #11124's routing record has it, both languages
// in the one body: the request itself is fine, and a member whose model is
// not paused may answer it.
const openmindsPaused400 = `{"error":{"message":"gpt-6.3-astra 已暂停使用，恢复时间另行通知。请改用 gpt-6-astra（Codex 输入 /model 切换）。 gpt-6.3-astra is paused until further notice; please use gpt-6-astra."}}`

// A member whose vendor paused the model hands the request to the group's
// next one, and the model rests on that key alone, as any unserved model's
// does — so the client's own retry, landing on the group again, is no
// longer sent to the paused seat first (#11124: the group ended at its
// first member, 400 straight back to the agent, and every later request
// asked the paused seat first again).
func TestGroupFailsOverAPausedModel(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{400, "", openmindsPaused400}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "om", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"om/m", "b/m"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	s := New()
	code, body := postAs(t, s, "", `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "hello") || a.n != 1 || b.n != 1 {
		t.Fatalf("%d %s (om %d, b %d)", code, body, a.n, b.n)
	}
	r := s.trace.routes[len(s.trace.routes)-1]
	if len(r.Tries) != 2 || r.Tries[0].Status != 400 || r.Tries[0].Fail != failOther {
		t.Fatalf("tries %+v", r.Tries)
	}
	if rest := r.Tries[0].Rest; rest == nil || rest.Key != "om/m" {
		t.Fatalf("the model alone was to rest: %+v", r.Tries[0].Rest)
	}

	// the rested seat is passed over: the next group request, as the
	// client's retry is, is answered by the second member alone
	code, body = postAs(t, s, "", `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "hello") || a.n != 1 || b.n != 2 {
		t.Fatalf("next: %d %s (om %d, b %d)", code, body, a.n, b.n)
	}

	for _, x := range []struct {
		body string
		want bool
	}{
		{openmindsPaused400, true},
		// as magpie tells it on, with the provider's name before
		{`Openminds: ` + openmindsPaused400, true},
		// a vendor naming the model in Chinese, with no id before it
		{`{"error":{"message":"模型已暂停使用，恢复时间另行通知"}}`, true},
		// "subscription is paused": the seat is paused whatever rests, and
		// the group must not end there; a body that names billing words
		// beside the pause stays with the account (quotaWords)
		{`{"error":{"message":"subscription is paused"}}`, true},
		// an account paused, not the model: 账号 is no model id
		{`{"error":{"message":"该账号已暂停使用"}}`, false},
		// back from the pause is not the pause
		{`{"error":{"message":"the model is unpaused now"}}`, false},
		// a request at fault stays the agent's: no member is asked after
		{`{"error":{"message":"Invalid parameter: messages.3.content"}}`, false},
	} {
		if got := retryable(400, []byte(x.body)); got != x.want {
			t.Errorf("retryable(400, %s) = %v", x.body, got)
		}
	}
	for _, x := range []struct {
		body string
		want bool
	}{
		{openmindsPaused400, true},
		{`{"error":{"message":"模型已暂停使用，恢复时间另行通知"}}`, true},
		{`{"error":{"message":"该账号已暂停使用"}}`, false},
		{`{"error":{"message":"the model is unpaused now"}}`, false},
	} {
		if got := modelRefused(400, []byte(x.body)); got != x.want {
			t.Errorf("modelRefused(400, %s) = %v", x.body, got)
		}
	}
	if got := shapeRefused(400, []byte(openmindsPaused400)); got {
		t.Errorf("shapeRefused(400, openmindsPaused400) = %v; a paused model rests, it is not a shape", got)
	}
}
