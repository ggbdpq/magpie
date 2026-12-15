package gateway

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// plfccc (#10157): LiteLLM's Responses route took the socket's upgrade and
// then said nothing — no frame, the pongs of a live socket included — while
// its HTTP route answered the same turn in a third of a second. The turn
// waited for its first frame until the client gave up (499 at five
// minutes), `magpie goroutines` showing it in codexKept.next; the watch
// rightly calls a socket that answers its pings live, so nothing on
// magpie's side ever ended the wait.

// muteBackend takes the socket's turn and answers nothing on it: no frame,
// no close — its read runs the whole time, so the pings of a live socket
// are answered, as uvicorn answers them. Its HTTP route answers the turn
// whole. muteFrom is the message taken (counted over all its connections,
// from 1) that is answered with nothing; messages before it are answered
// whole, as the backend's are.
type muteBackend struct {
	mu         sync.Mutex
	handshakes int
	turns      int
	posts      int
	muteFrom   int
}

func (f *muteBackend) counts() (handshakes, turns, posts int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.handshakes, f.turns, f.posts
}

func (f *muteBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		io.ReadAll(r.Body)
		f.mu.Lock()
		f.posts++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"h1"}}`,
			`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"pong"}`,
			`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"h1","usage":{"input_tokens":7,"output_tokens":1}}}`))
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(-1)
	f.mu.Lock()
	f.handshakes++
	f.mu.Unlock()
	for {
		_, msg, err := c.Read(r.Context())
		if err != nil {
			return
		}
		f.mu.Lock()
		n := f.turns + 1
		f.turns = n
		mute := f.muteFrom
		f.mu.Unlock()
		if mute > 0 && n >= mute {
			// nothing written: the read above answers the pings, and no
			// frame ever comes
			continue
		}
		for _, fr := range keptReply(&fakeSocketBackend{})(socketTurn{msg: msg}) {
			if c.Write(r.Context(), websocket.MessageText, []byte(fr)) != nil {
				return
			}
		}
	}
}

// firstKnob bounds the wait for a turn's first frames for the test.
func firstKnob(t *testing.T, d time.Duration) {
	t.Helper()
	f := codexSocketFirst
	codexSocketFirst = d
	t.Cleanup(func() { codexSocketFirst = f })
}

// A socket that took the turn and says nothing — no frame, the pongs of a
// live socket included — is waited for no longer than a Responses agent is
// kept with no event (agentQuietMost), and the turn goes over HTTP, which
// answers; the host's next turns skip its socket, as one that refused the
// handshake's do.
func TestCodexSocketMuteGoesOverHTTP(t *testing.T) {
	socketOn(t)
	// the watch says nothing in here: the pongs come, and the first frame
	// is what the turn waits for
	aliveKnobs(t, time.Minute, time.Minute, time.Minute)
	firstKnob(t, 300*time.Millisecond)
	m := &muteBackend{muteFrom: 1}
	chatgpt(t, m.ServeHTTP)

	code, body, took := alivePost(t, "acct-1", keptTurn("conv-1", "gpt-5.5", userPing), 10*time.Second)
	wholeTurn(t, code, body)
	if hs, turns, posts := m.counts(); hs != 1 || turns != 1 || posts != 1 {
		t.Errorf("%d handshakes, %d turns taken, %d posts; want the turn over HTTP and no reply on the socket", hs, turns, posts)
	}
	// the host's next turn skips the socket, as a refused handshake's do
	code, body, took = alivePost(t, "acct-1", keptTurn("conv-2", "gpt-5.5", userPing), 10*time.Second)
	wholeTurn(t, code, body)
	if hs, turns, posts := m.counts(); hs != 1 || turns != 1 || posts != 2 {
		t.Errorf("next turn: %d handshakes, %d turns, %d posts; want HTTP alone", hs, turns, posts)
	}
	_ = took
}

// A kept socket that went mute after a turn: its next turn waits no longer
// for its first frame than a new socket's, and goes whole on a new one; a
// host that mutes that one too is spoken HTTP.
func TestCodexKeptSocketGoneMuteIsAskedAgain(t *testing.T) {
	socketOn(t)
	aliveKnobs(t, time.Minute, time.Minute, time.Minute)
	firstKnob(t, 300*time.Millisecond)
	m := &muteBackend{muteFrom: 2}
	chatgpt(t, m.ServeHTTP)

	code, body, _ := alivePost(t, "acct-1", keptTurn("conv-1", "gpt-5.5", userPing), 10*time.Second)
	wholeTurn(t, code, body)
	if codexKeptCount() != 1 {
		t.Fatalf("%d sockets kept, want the first turn's", codexKeptCount())
	}
	code, body, took := alivePost(t, "acct-1", keptTurn("conv-1", "gpt-5.5", userPing, asstPong, userAgain), 10*time.Second)
	wholeTurn(t, code, body)
	if hs, turns, posts := m.counts(); hs != 2 || turns != 3 || posts != 1 {
		t.Errorf("%d handshakes, %d turns, %d posts; want the second turn whole on a new socket, then HTTP", hs, turns, posts)
	}
	if took > 5*time.Second {
		t.Errorf("the mute kept socket was waited %s", took)
	}
}
