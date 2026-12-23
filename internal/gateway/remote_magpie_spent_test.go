package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// XIQI's #4202, the group face: a remote magpie's model resting out of
// quota there (Rest.there) sits behind a member that keeps answering
// overloaded. spentAfter calls that rest spent, and the try stops at the
// busy member, whose overload the agent is told — the remote is never
// asked, though its own quota came back and what it serves under a name
// can change at any moment (zaidu259434 on X). A rest from another
// computer's magpie is not known spent here: the try goes on to it,
// behind the others (restLast), and it answers.
func TestRemoteMagpieSpentIsAskedBehindABusyMember(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	spent := true
	asked := 0
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		asked++
		out := spent
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if out {
			// what the remote says holding its group's lone member against
			// the official "session limit · resets 3pm", its own Retry-After
			// for when it will ask the official one again
			w.Header().Set("Retry-After", "3600")
			w.Header().Set(providerHeader, "claude")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"type":"rate_limit_error","message":"Magpie: Claude Code: You've hit your session limit · resets 3pm (Asia/Singapore)"}}`)
			return
		}
		// the model is a Claude one, asked on Anthropic's Messages as the
		// remote serves it there
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"` + req.Model + `","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"once the official reset came"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}))
	t.Cleanup(remote.Close)
	if err := provider.Save(provider.Provider{ID: "office", Name: "Remote magpie", Preset: provider.RemoteMagpiePreset, Key: "k",
		Chat: remote.URL + "/v1", Models: []string{"group/claude-sonnet-5.5"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	// the remote's 429 rests its model here, marked Rest.there
	if code, got := postAs(t, s, "", `{"model":"office/group/claude-sonnet-5.5","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusTooManyRequests {
		t.Fatalf("the remote's 429: %d %s", code, got)
	}
	// its quota comes back there, as the official reset does
	mu.Lock()
	spent = false
	mu.Unlock()
	// a member ahead keeps answering overloaded
	busy := &scripted{replies: []reply{{503, "", `{"error":{"message":"The server is currently overloaded. Please try again shortly."}}`}}}
	scriptedOn(t, "xai", provider.Chat, busy)
	if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"xai/m", "office/group/claude-sonnet-5.5"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if asked != 1 {
		n := asked
		mu.Unlock()
		t.Fatalf("the remote was asked %d times before the group request", n)
	}
	mu.Unlock()
	code, got := postAs(t, s, "", `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`)
	mu.Lock()
	n := asked
	mu.Unlock()
	if code != http.StatusOK || !strings.Contains(got, "once the official reset came") || n != 2 {
		t.Fatalf("behind the busy member: %d %s; the remote was asked %d times", code, got, n)
	}
}
