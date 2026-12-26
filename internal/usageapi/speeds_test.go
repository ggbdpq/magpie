package usageapi

import (
	"cmp"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/usage"
)

// TestLedgerSendsTheModelSpeedRanking: the Requests tab's ranking reads each
// model's median speed, first token and whole request's time (Jiabubu on
// Discord) off the ledger page, with the least
// tokens a request wrote to count; an empty ledger sends a list, not null.
func TestLedgerSendsTheModelSpeedRanking(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	empty, _ := json.Marshal(LedgerPage(usage.All, usage.Filter{}, 0, 100))
	if !strings.Contains(string(empty), `"speeds":[]`) {
		t.Fatalf("an empty ledger sends %s", empty)
	}
	now := time.Now()
	for i := range 3 {
		usage.Append(usage.Record{Time: now.Add(-time.Duration(i+1) * time.Minute), Agent: "codex", Provider: "openai", Model: "gpt-5.5", Status: 200, Input: 10, Output: 500, TTFT: 2000, Millis: 12000})
	}
	usage.Append(usage.Record{Time: now.Add(-10 * time.Minute), Agent: "codex", Provider: "openai", Model: "gpt-5.5", Status: 500, Error: "boom", Output: 500, TTFT: 100, Millis: 200})
	l := LedgerPage(usage.All, usage.Filter{}, 0, 100)
	if l.SpeedMin != usage.MinRankTokens || len(l.Speeds) != 1 {
		t.Fatalf("speeds %+v, min %d", l.Speeds, l.SpeedMin)
	}
	s := l.Speeds[0]
	// 500 tokens in the 10 s after the first token: 50 tok/s, within a bin
	if s.Requests != 3 || s.Speed < 49 || s.Speed > 51 || s.TTFT < 1950 || s.TTFT > 2050 || s.Took < 11800 || s.Took > 12200 || s.Name == "" {
		t.Fatalf("%+v", s)
	}
	// each speed's own ms, not a row's
	if b, _ := json.Marshal(l.Speeds); !strings.Contains(string(b), `"ms":1`) {
		t.Fatalf("the ranking lacks its duration: %s", b)
	}
	b, _ := json.Marshal(l)
	for _, k := range []string{`"speeds":[{`, `"tps":`, `"ttft_ms":`, `"requests":3`, `"speed_min":100`} {
		if !strings.Contains(string(b), k) {
			t.Fatalf("the page lacks %s", k)
		}
	}
}

// #11043: count the whole request, not just the time after the first
// token. A short reply without a first-token time still belongs in it.
func TestLedgerGatewayTimingAcrossPages(t *testing.T) {
	now := time.Now()
	recapHome(t, now)
	for i, r := range []usage.Record{
		{Output: 500, TTFT: 1000, Millis: 11000, Tries: 2},
		{Output: 4, Millis: 1000},
		{Output: 50, Millis: 200, Status: 500},
		{Output: 50, Millis: 200, Status: 499, Error: usage.AgentCanceled},
		{Output: 50, Millis: 200, HandedOn: true},
		{Output: 50, Millis: 200, Source: usage.SourceReported},
		{Output: 50}, {Millis: 200},
		{Output: 50, Millis: 200, Provider: "other"},
		{Output: 50, Millis: 200, Model: "other"},
	} {
		r.Time, r.Agent = now.Add(-time.Duration(i+1)*time.Minute), "codex"
		r.Status = cmp.Or(r.Status, 200)
		r.Provider = cmp.Or(r.Provider, "p")
		r.Model = cmp.Or(r.Model, "m")
		usage.Append(r)
	}
	for _, offset := range []int{0, 1} {
		page := LedgerPage(usage.All, usage.Filter{Provider: "p", Model: "m"}, offset, 1)
		if len(page.Rows) != 1 || page.Offset != offset {
			t.Fatalf("page at %d: got %d rows at %d", offset, len(page.Rows), page.Offset)
		}
		b, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Timing struct{ Requests, Out, Ms int } `json:"gateway_timing"`
		}
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if g := got.Timing; g.Requests != 2 || g.Out != 504 || g.Ms != 12000 {
			t.Fatalf("gateway timing at offset %d: %+v, want 2 requests, 504 tokens in 12000 ms", offset, g)
		}
	}
}
