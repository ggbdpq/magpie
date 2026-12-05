package gateway

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// TestCodexQuietStreamKeptAlive: the ChatGPT backend begins a relayed
// compaction and then says nothing on it for a long while (#8877) — the
// summary of a long conversation is one silent generation, nothing on the
// wire until it is ready. A proxy between Codex and magpie (NAT, Caddy)
// drops a connection no bytes cross: the reporter's Codex sat behind
// VMware NAT and Caddy, and its first unanswered TCP keepalive probe
// reset the turn some 30s in, before the summary came. A compact the
// sign-in relays takes no holdWriter (only /responses is asked again for
// an overload), so its relay loop keeps the stream alive itself, with the
// backend's own keepalive event, which Codex's idle timeout counts, never
// an SSE comment (agentQuietMost), and only for translatedQuietLongest of
// silence, as a translated stream is (keepThroughSilence).
func TestCodexQuietStreamKeptAlive(t *testing.T) {
	const every, bound = 20 * time.Millisecond, 2 * time.Second
	keepFast(t, 10*time.Millisecond, every, 100*time.Millisecond)
	q := translatedQuietLongest
	translatedQuietLongest = bound
	t.Cleanup(func() { translatedQuietLongest = q })

	codexSignedIn(t)
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		io.WriteString(w, sse(overloadedLead...))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
		io.WriteString(w, sse(
			`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[],"usage":{"input_tokens":9,"output_tokens":2}}}`))
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	pause := retryPause
	retryPause = time.Millisecond
	t.Cleanup(func() { retryPause = pause })
	defer close(release)

	server := httptest.NewServer(New().Handler())
	t.Cleanup(server.Close)
	compact := `{"model":"gpt-5.5","stream":true,"input":[{"type":"compaction_trigger"}]}`
	req, err := http.NewRequest("POST", server.URL+CodexPath+"/responses/compact", strings.NewReader(compact))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", "acct-1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := make(chan string, 1024)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	// Kept alive: the client hears 10 keepalive events, which at one each
	// 20ms takes 200ms of the 2s bound. A loaded machine may take longer,
	// so it is waited for, up to 20s.
	count := func(until <-chan time.Time, enough int) int {
		n := 0
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					return n
				}
				if strings.Contains(line, "event: keepalive") {
					if n++; n == enough {
						return n
					}
				}
			case <-until:
				return n
			}
		}
	}
	if n := count(time.After(20*time.Second), 10); n < 10 {
		t.Fatalf("a silent backend's Codex heard %d of \"event: keepalive\", want it kept alive", n)
	}
	// One each 20ms for the bound is at most ~100; unbounded, the 4s
	// after would hold ~200 more.
	n := count(time.After(4*time.Second), -1)
	t.Logf("%d more of \"event: keepalive\" after the first 10", n)
	if n > 100 {
		t.Fatalf("Codex was kept alive %d more times, long past the backend's %v of silence", n, bound)
	}
}
