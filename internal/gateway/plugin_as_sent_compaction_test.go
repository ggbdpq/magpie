package gateway

import (
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// #10439: a compaction item magpie made ("magpie1:") comes back from Codex
// with every later turn. A plugin that wants the request as the agent sent
// it was given those bytes as they came, magpie's own item among them, and
// the upstream it went to refused the item only magpie can read (HTTP 400
// invalid_encrypted_content), so the conversation could not go on. The
// copy the plugin is sent carries magpie's summaries restored, as the body
// every other path sends does.

// compactPassthroughFake installs the fake plugin with a Responses model
// that wants requests as sent, its vendor standing for the reporter's
// Responses gateway: it refuses a compaction item magpie sealed as
// unreadable, and answers anything else completed, its text "SUMMARY". It
// gives back what the vendor was asked, and the provider's id.
func compactPassthroughFake(t *testing.T) (func() []string, string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	t.Setenv("FAKE_PASSTHROUGH", "1")
	pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(b), magpieCompaction) {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"code":"invalid_encrypted_content","message":"The encrypted content for item ic_1 could not be verified. Reason: Encrypted content could not be decrypted or parsed."}}`)
			return
		}
		io.WriteString(w, `{"id":"r1","object":"response","status":"completed","output":[{"type":"message","id":"m1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"SUMMARY","annotations":[]}]}],"usage":{"input_tokens":5,"output_tokens":1}}`)
	}))
	return func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), got...) }, pid
}

// The plugin is sent magpie's summary as the text it holds, not the
// sealed item the agent was given back.
func TestPluginPassthroughRestoresMagpiesSummaries(t *testing.T) {
	seen, pid := compactPassthroughFake(t)
	sum := magpieCompaction + base64.StdEncoding.EncodeToString([]byte("did X, next Y"))
	code, body := post(t, "/v1/responses", `{"model":"`+pid+`/fake-resp","stream":false,"input":[
	  {"type":"compaction","encrypted_content":"`+sum+`"},
	  {"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}]}`)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	got := seen()
	if len(got) != 1 {
		t.Fatalf("vendor asked %d times", len(got))
	}
	if strings.Contains(got[0], magpieCompaction) {
		t.Fatalf("the vendor got magpie's sealed compaction item: %s", got[0])
	}
	if !strings.Contains(got[0], "did X, next Y") {
		t.Fatalf("the vendor got no summary restored: %s", got[0])
	}
}

// The reporter's sequence on the real /v1/responses entry: Codex compacts
// (a compaction_trigger last in the input), is given a compaction item of
// magpie's, and sends it back with the next turn. The turn goes, the
// plugin's vendor never asked to read what only magpie can.
func TestCompactThroughPassthroughPluginContinues(t *testing.T) {
	seen, pid := compactPassthroughFake(t)
	code, body := post(t, "/v1/responses", `{"model":"`+pid+`/fake-resp","stream":true,
	  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"pick a reference"}]},
	    {"type":"compaction_trigger"}]}`)
	if code != 200 {
		t.Fatalf("the compaction failed: %d %s", code, body)
	}
	enc := ""
	for _, e := range events(body) {
		if e["type"] == "response.output_item.done" {
			if item, ok := e["item"].(map[string]any); ok && item["type"] == "compaction" {
				enc, _ = item["encrypted_content"].(string)
			}
		}
	}
	if !strings.HasPrefix(enc, magpieCompaction) {
		t.Fatalf("no compaction item of magpie's came back: %s", body)
	}
	// Codex sends the item back with the next turn, as it came.
	code, body = post(t, "/v1/responses", `{"model":"`+pid+`/fake-resp","stream":false,"input":[
	  {"type":"compaction","encrypted_content":"`+enc+`"},
	  {"type":"message","role":"user","content":[{"type":"input_text","text":"what was the reference"}]}]}`)
	if code != 200 {
		t.Fatalf("the turn after the compaction failed: %d %s", code, body)
	}
	for i, b := range seen() {
		if strings.Contains(b, magpieCompaction) {
			t.Fatalf("ask %d carried magpie's sealed item: %s", i+1, b)
		}
	}
}
