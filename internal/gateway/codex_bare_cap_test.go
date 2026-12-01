package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Codex on a ChatGPT account (guanwenpeng2001-bot, #6214): once the
// conversation passed about 880 KB, ChatGPT answered every turn with a
// bare 400 and no field naming the size. A smaller body to the same
// endpoint was read and answered, so the bytes, not the model's window,
// were what the backend refused.
const codexBare400Said = `{"error":{"code":null,"message":"Codex: Bad Request","param":null,"type":"invalid_request_error"}}`

// bareCapSession is a long Codex conversation: an old screenshot in the
// history, an assistant reply, and a latest text ask. The oldest image
// can be left out without touching the latest turn or any text.
func bareCapSession() string {
	var b strings.Builder
	b.WriteString(`{"model":"fake/m1","stream":true,"input":[`)
	b.WriteString(`{"type":"message","role":"user","content":[{"type":"input_text","text":"older screenshot"},{"type":"input_image","image_url":"` + screenshot(0) + `"}]},`)
	b.WriteString(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"seen"}]},`)
	b.WriteString(`{"type":"message","role":"user","content":[{"type":"input_text","text":"the latest ask"}]}`)
	b.WriteString(`]}`)
	return b.String()
}

// bareCapLatestOnly puts the only image in the latest user message,
// which the byte cap keeps: there is no earlier image to leave out.
func bareCapLatestOnly() string {
	return `{"model":"fake/m1","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"look"},{"type":"input_image","image_url":"` + screenshot(0) + `"}]}]}`
}

// TestCodexBare400BigBodyIsFitted is #6214's exact shape on the gateway's
// real /v1/responses path: the first oversized turn gets the bare 400,
// magpie learns the cap, leaves the old image out and gets an answer.
// The cap is kept for the next turn, which goes out fitted at once.
func TestCodexBare400BigBodyIsFitted(t *testing.T) {
	fresh(t)
	up := &capped{proto: provider.Responses, most: 880_000, status: 400, ctype: "application/json", body: codexBare400Said}
	cappedOn(t, up)
	s := New()

	code, body := postResponses(t, s, bareCapSession())
	if code != 200 || !strings.Contains(body, "SUMMARY") {
		t.Fatalf("the oversized turn failed: %d %.400s", code, body)
	}
	calls := up.calls()
	if len(calls) != 2 || len(calls[0]) <= 880_000 || len(calls[1]) >= len(calls[0]) {
		t.Fatalf("asked %d times, sizes %d then %d", len(calls), len(calls[0]), len(calls[1]))
	}
	fit := string(calls[1])
	if strings.Contains(fit, "SHOT00") || !strings.Contains(fit, imageLeftOut) {
		t.Fatalf("the old image wasn't left out: %.300s", fit)
	}
	if !strings.Contains(fit, "the latest ask") || !strings.Contains(fit, "seen") {
		t.Fatalf("text was lost while fitting: %.300s", fit)
	}

	code, body = postResponses(t, s, bareCapSession())
	if code != 200 || !strings.Contains(body, "SUMMARY") {
		t.Fatalf("the next turn failed: %d %.400s", code, body)
	}
	if calls = up.calls(); len(calls) != 3 {
		t.Fatalf("the next turn was asked %d times, not once fitted", len(calls)-2)
	}
	if len(calls[2]) >= 880_000 || !strings.Contains(string(calls[2]), imageLeftOut) {
		t.Fatalf("the next turn wasn't fitted at once: %d bytes", len(calls[2]))
	}
}

// TestCodexBare400LatestOnlyIsSaidAs413: with no earlier image to leave
// out, the same bare 400 becomes an explicit too-large refusal with the
// vendor's own words kept, and the body isn't sent again unchanged.
func TestCodexBare400LatestOnlyIsSaidAs413(t *testing.T) {
	fresh(t)
	up := &capped{proto: provider.Responses, most: 880_000, status: 400, ctype: "application/json", body: codexBare400Said}
	cappedOn(t, up)

	code, body := postResponses(t, New(), bareCapLatestOnly())
	if code != 200 || failedCode(body) != "context_length_exceeded" {
		t.Fatalf("Codex wasn't told to compact: %d %.600s", code, body)
	}
	for _, want := range []string{"Bad Request", "over what 1017dp takes", "no earlier image"} {
		if !strings.Contains(body, want) {
			t.Errorf("the refusal lacks %q: %.600s", want, body)
		}
	}
	if n := len(up.calls()); n != 1 {
		t.Fatalf("the same body was sent %d times", n)
	}
}
