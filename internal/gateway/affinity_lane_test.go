package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// keptLane is a provider of two keys at one request apiece, Stays: Session,
// in front of a slow vendor, with a way to send a request of a named
// session that answers on a channel.
func keptLane(t *testing.T, queueWait int) (*atOnceKeys, *slowVendor, *laneRig, func(session, body string)) {
	t.Helper()
	fresh(t)
	v := &slowVendor{release: map[string]chan struct{}{}, quit: make(chan struct{})}
	rec := &atOnceKeys{next: v}
	up := httptest.NewServer(rec)
	t.Cleanup(up.Close)
	t.Cleanup(func() { close(v.quit) })
	one := 1
	if err := provider.Save(provider.Provider{ID: "two", Name: "Two", Key: "k1", Keys: []provider.KeyAccount{{Key: "k2"}}, Models: []string{"m"}, Chat: up.URL + "/v1",
		MaxConcurrency: &one, QueueWait: queueWait}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetAffinity("two", provider.AffinitySession); err != nil {
		t.Fatal(err)
	}
	g := newLaneRig(t)
	send := func(session, body string) {
		req, _ := http.NewRequestWithContext(g.ctx, "POST", g.gw.URL+"/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-session-id", session)
		go func() {
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				g.replies <- laneReply{err: err}
				return
			}
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			g.replies <- laneReply{body: string(b), status: res.StatusCode, header: res.Header, err: err}
		}()
	}
	return rec, v, g, send
}

// A tool-result request within a turn, which affinity keeps on the account
// that answered the conversation (sinsoul #9058: agy-tui parks the turn on
// the account, and a hop to another replays the whole chat uncached, 15×
// the tokens of a step on it), waits in that account's lane when it is
// full instead of giving way to another of its provider's with a free slot
// (laneMate, waitMate). It moves only when its wait runs out (QueueWait),
// as a request with nowhere to give way to has always waited.
func TestKeptTurnWaitsForItsOwnLane(t *testing.T) {
	first := `{"model":"two/m","stream":true,"messages":[{"role":"user","content":"u1"}]}`
	tools := func(u string) string {
		return `{"model":"two/m","stream":true,"messages":[{"role":"user","content":"` + u + `"},` +
			`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}]},` +
			`{"role":"tool","tool_call_id":"c1","content":"out"}]}`
	}
	waiting := func(g *laneRig) bool {
		for _, l := range g.s.Lanes() {
			if l.Waiting == 1 {
				return true
			}
		}
		return false
	}
	// notAsked guards, for a moment, that no third request reached the
	// vendor: the turn waits in its lane rather than give way
	notAsked := func(t *testing.T, rec *atOnceKeys) {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if ks := rec.seen(); len(ks) != 2 {
				t.Fatalf("keys asked %v: the kept turn gave way as soon as it found the lane full", ks)
			}
		}
	}

	// the turn's account frees its slot in time: the turn is served there,
	// and the key with room is never asked
	t.Run("waits for its own", func(t *testing.T) {
		rec, v, g, send := keptLane(t, 5)
		send("s1", first)
		within(t, "the first turn out at k1", func() bool { return len(rec.seen()) == 1 && rec.seen()[0] == "k1" })
		close(v.gate("u1"))
		if r := g.reply(); r.err != nil || !strings.Contains(r.body, "[DONE]") {
			t.Fatalf("the first turn: %+v", r)
		}
		// the turn's next tool-result request holds k1's only slot
		send("s1", tools("u2"))
		within(t, "it out at k1", func() bool { return len(rec.seen()) == 2 && rec.seen()[1] == "k1" })
		// a further one, within the turn still, finds k1 full
		send("s1", tools("u3"))
		notAsked(t, rec)
		within(t, "it waiting in k1's lane", func() bool { return waiting(g) })
		// k1's slot comes free in time: the turn is served there
		close(v.gate("u2"))
		if r := g.reply(); r.err != nil || !strings.Contains(r.body, "[DONE]") {
			t.Fatalf("the held tool turn: %+v", r)
		}
		within(t, "the third out at k1", func() bool { return len(rec.seen()) == 3 && rec.seen()[2] == "k1" })
		close(v.gate("u3"))
		if r := g.reply(); r.err != nil || !strings.Contains(r.body, "[DONE]") {
			t.Fatalf("the waiting tool turn: %+v", r)
		}
		if ks := rec.seen(); len(ks) != 3 || ks[0] != "k1" || ks[1] != "k1" || ks[2] != "k1" {
			t.Fatalf("keys asked %v, want the whole turn at k1", ks)
		}
	})

	// the turn's account stays full: after its QueueWait the request goes
	// to the next candidate, as a wait run out has always moved it
	t.Run("waits only its QueueWait", func(t *testing.T) {
		rec, v, g, send := keptLane(t, 1)
		send("s1", first)
		within(t, "the first turn out at k1", func() bool { return len(rec.seen()) == 1 && rec.seen()[0] == "k1" })
		close(v.gate("u1"))
		if r := g.reply(); r.err != nil || !strings.Contains(r.body, "[DONE]") {
			t.Fatalf("the first turn: %+v", r)
		}
		send("s1", tools("u2"))
		within(t, "it out at k1", func() bool { return len(rec.seen()) == 2 && rec.seen()[1] == "k1" })
		send("s1", tools("u3"))
		// k1 stays full: the third goes to k2 only once its QueueWait has
		// run out, not as soon as it found the lane full
		began := time.Now()
		within(t, "the third at k2 after its wait", func() bool {
			if ks := rec.seen(); len(ks) == 3 && ks[2] == "k2" {
				if d := time.Since(began); d < 900*time.Millisecond {
					t.Fatalf("keys asked %v after %s: the kept turn gave way without waiting its QueueWait", ks, d)
				}
				return true
			}
			return false
		})
		close(v.gate("u2"))
		close(v.gate("u3"))
		for range 2 {
			if r := g.reply(); r.err != nil || !strings.Contains(r.body, "[DONE]") {
				t.Fatalf("a tool turn: %+v", r)
			}
		}
	})
}
