package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// The ChatGPT backend's safety pause (#7797): the turn stopped before any of
// the reply, a 200 stream failing with the error code
// misalignment_policy_violation and its message, which Codex shows as its
// own "Chat paused as a precaution".
const misalignmentPauseLine = `data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":{"code":"misalignment_policy_violation","message":"This request was blocked by our safety systems. Reason: Potentially unintended activity."}}}`

// misalignmentPausing is the ChatGPT backend pausing the turn with its
// safety systems, said on its stream.
var misalignmentPausing = func(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, sse(
		`data: {"type":"response.created","response":{"id":"r0"}}`,
		misalignmentPauseLine))
}

// Relayed as it came (Codex's own sign-in alone), the backend's safety pause
// goes to Codex as it came, the backend asked once — not asked again as for
// a busy backend, which left Codex reconnecting a dropped stream five times
// over a turn its own app pauses (#7797).
func TestMisalignmentPauseRelayAskedOnce(t *testing.T) {
	codexSignedIn(t)
	pause := retryPause
	retryPause = time.Millisecond
	t.Cleanup(func() { retryPause = pause })
	var tried []string
	chatgptRefusing(t, &tried, misalignmentPausing)
	code, body := codexAskOn(New(), `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
	if len(tried) != 1 {
		t.Fatalf("the backend asked %d times for its safety pause (tried %v): %d: %s", len(tried), tried, code, body)
	}
	if !strings.Contains(body, "misalignment_policy_violation") || !strings.Contains(body, "Potentially unintended activity") {
		t.Fatalf("the pause not told as it came, status %d: %s", code, body)
	}
}

// With a spare account left and both pausing, the spare is asked once, as
// every refusal's is, and Codex is told the turn was refused, as a 400
// naming the vendor's reason (#7797) — not a busy failure's 502 it
// reconnects five times over.
func TestMisalignmentPauseNobodyLeft(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	if err := provider.SetRouting("codex", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	var tried []string
	chatgptRefusing(t, &tried, misalignmentPausing, "acct-2")
	s := New()
	code, body := codexAskOn(s, `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
	if code != 400 || !strings.Contains(body, "refused this request") || !strings.Contains(body, "misalignment_policy_violation") || strings.Join(tried, ",") != "acct-1,acct-2" {
		t.Fatalf("status %d: %s (tried %v)", code, body, tried)
	}
	r := lastRoute(s)
	if len(r.Tries) != 2 || r.Status != 400 {
		t.Fatalf("tries: %+v", r.Tries)
	}
	for _, try := range r.Tries {
		if try.Fail != failRefused || try.Rest != nil {
			t.Fatalf("tries: %+v", r.Tries)
		}
	}
	if _, ok := restOf("codex@spare@example.com"); ok {
		t.Fatal("the last account set aside by a refusal")
	}
}
