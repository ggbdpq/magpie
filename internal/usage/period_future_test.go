package usage

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// A period that runs up to now — a preset (today) or a rolling window
// (last:24h) — counts no call stamped past now (#10031): what keys a call
// another computer made is its clock (#542), so one a little ahead of this
// computer's is a call made now read by a machine a little behind, while
// one two days ahead is of no window that has ended. All has no end and
// keeps them all; the summary's funnel is what the CLI, the GUI, the TUI and
// the usage API read, and the agents' own calls read the same bound.
func TestPeriodsCountNoCallPastNow(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local))
	call := Record{Agent: "claude", Provider: "openai", Model: "m", Input: 5, Output: 2, Status: 200}
	// the report's fixture, and the edges of the bound: ten days back, the
	// window's last instant, a minute past (a fast clock), the bound's last
	// instant counted, the bound itself not counted, two days past. The
	// bound's five minutes are spelled out, as period_range.go keeps them
	// (feedSkew's five), so the test stands on the base alone.
	for _, d := range []time.Duration{
		-10 * 24 * time.Hour,
		0,
		time.Minute,
		5*time.Minute - time.Second,
		5 * time.Minute,
		48 * time.Hour,
	} {
		at := call
		at.Time = now.Add(d)
		Append(at)
	}
	last24, _ := LastOf(24 * time.Hour)
	if s := Summarize(Today); s.Calls != 3 {
		t.Errorf("Summarize(today): %d calls, want 3 (now, a minute past and a second inside the bound, not the bound's own nor two days past)", s.Calls)
	}
	if s := Summarize(last24); s.Calls != 3 {
		t.Errorf("Summarize(%s): %d calls, want 3 (not the two days past one)", last24, s.Calls)
	}
	if s := Summarize(All); s.Calls != 6 {
		t.Errorf("Summarize(all): %d calls, want 6 (all has no end)", s.Calls)
	}

	// the calls read from the agents' own session files say the same
	old := LogCalls
	LogCalls = func(time.Time) []sessions.Call {
		return []sessions.Call{
			{Time: now, Agent: "codex", Session: "c1", Model: "m", Tokens: sessions.Tokens{Input: 20}},
			{Time: now.Add(48 * time.Hour), Agent: "codex", Session: "c2", Model: "m", Tokens: sessions.Tokens{Input: 20}},
		}
	}
	t.Cleanup(func() { LogCalls = old })
	if d := Direct(Today); d.Calls != 1 || d.Input != 20 {
		t.Errorf("Direct(today): %d calls of %d in, want 1 call of 20 (not the two days past one)", d.Calls, d.Input)
	}
	if d := Direct(last24); d.Calls != 1 {
		t.Errorf("Direct(%s): %d calls, want 1 (not the two days past one)", last24, d.Calls)
	}
}
