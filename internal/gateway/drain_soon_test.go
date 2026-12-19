package gateway

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// hefengdea's two OpenCode Go keys under Before expiry, one by one
// (#10582): A's month is 98% used and renews in 6.2 hours, its five hours
// and week fresh with no reset told; B is at 8% of its five hours
// (renewing in 3.5h), 22% of its week (69h) and 63% of its month (18
// days). A month's share all but used up counts as used up only when
// more than half of what is left is lost by its reset at the month's own
// pace: A has 2% left and the month's pace spends 0.86% of it by then,
// against B's 37% for 18 days, spent long before, so A is picked first
// by each of Quota first, Use before expiry and Before expiry, one by
// one, and a new conversation kept for the session may go to it. A month
// all but used up with days to run, a five hours at 98%, and a window
// whose reset isn't told are kept for last still.
func TestOpenCodeGoMonthAt98IsDrainedByPace(t *testing.T) {
	now := time.Now().UTC()
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	reply := func(five, week, month float64, fiveIn, weekIn, monthIn time.Duration) provider.Allowance {
		q := func(p float64, in time.Duration) string {
			if in <= 0 {
				return fmt.Sprintf(`"percent":%v`, p)
			}
			return fmt.Sprintf(`"percent":%v,"resetsAt":%q`, p, at(in))
		}
		b := fmt.Sprintf(`{"usage":{"rolling":{%s},"weekly":{%s},"monthly":{%s}}}`,
			q(five, fiveIn), q(week, weekIn), q(month, monthIn))
		a := provider.OpenCodeGoAllowanceForTest([]byte(b), now)
		if a == nil {
			t.Fatalf("unread: %s", b)
		}
		return a
	}
	day := 24 * time.Hour
	keyWindows(t, map[string]provider.Allowance{
		"a": reply(0, 0, 98, 0, 0, 6*time.Hour+12*time.Minute),
		"b": reply(8, 22, 63, 3*time.Hour+30*time.Minute, 69*time.Hour, 18*day),
		// pins: a month all but used up with 18 days to run has 2% left
		// for 432 hours, 0.005% an hour, well behind B's pace; a five
		// hours at 98% is a rate cap; a month at 98% with no reset told
		// can't say what it would lose. Each is kept for last
		"c": reply(0, 0, 98, 0, 0, 18*day),
		"d": reply(98, 0, 0, 3*time.Hour+30*time.Minute, 0, 0),
		"e": reply(0, 0, 98, 0, 0, 0),
	})
	key := func(id, k string) candidate {
		return candidate{p: provider.Provider{ID: id, Key: k}, model: "deepseek-v4.1-flash", rest: id + "#" + k}
	}
	order := func(id, routing, k1, k2 string) string {
		p := provider.Provider{ID: id, Routing: routing}
		got, _ := weigh(p, []candidate{key(id, k1), key(id, k2)}, "deepseek-v4.1-flash", provider.Chat)
		var s []string
		for _, c := range got {
			s = append(s, c.p.Key)
		}
		return strings.Join(s, "")
	}
	// A's month renews in 6.2 hours with 2% left, more per hour of the
	// month than B's 37% has of its 18 days; A's fresh five hours and
	// week tell no reset and hold nothing back. Quota first puts A first
	// by its month's renewal, Use before expiry by what it has left per
	// hour, and Before expiry, one by one, picks A and stays on it
	for _, routing := range []string{provider.PaceDrain, provider.Pace, ""} {
		id := "go10582" + routing
		p := provider.Provider{ID: id, Routing: routing}
		got, wg := weigh(p, []candidate{key(id, "a"), key(id, "b")}, "deepseek-v4.1-flash", provider.Chat)
		var s []string
		var ws []Weighed
		for _, c := range got {
			s = append(s, c.p.Key)
			ws = append(ws, weighed(c, p, wg, false, provider.Chat))
		}
		if order := strings.Join(s, ""); order != "ab" {
			t.Fatalf("%s: a month at 98%% renewing in 6.2h went %s, want a b", nameOf(routing), order)
		}
		// A's month is what is drained; B's is days from anything like it
		if !ws[0].DrainSoon || ws[1].DrainSoon {
			t.Fatalf("%s: drainSoon %v %v, want A only", nameOf(routing), ws[0].DrainSoon, ws[1].DrainSoon)
		}
		// a new conversation kept for the session may go to A, all but
		// used up as its month is, for what it has left is lost in hours
		if !readyForNew([]Weighed{ws[1], ws[0]}, 1) {
			t.Fatalf("%s: A isn't ready for a new conversation", nameOf(routing))
		}
	}
	// a month at 98% with 18 days to run isn't drained by its pace
	if got := order("go10582-pin-month", provider.PaceDrain, "c", "b"); got != "bc" {
		t.Fatalf("month at 98%% with 18 days to run went %s, want b c", got)
	}
	// a five hours at 98% is a rate cap, not a window to spend down
	if got := order("go10582-pin-5h", provider.PaceDrain, "d", "b"); got != "bd" {
		t.Fatalf("five hours at 98%% went %s, want b d", got)
	}
	// a month at 98% whose reset isn't told can't be spent by its pace
	if got := order("go10582-pin-noreset", provider.PaceDrain, "e", "b"); got != "be" {
		t.Fatalf("month at 98%% with no reset told went %s, want b e", got)
	}
	// and a new conversation kept for the session doesn't go to a window
	// all but used up that isn't drained by its pace, by its month's days
	// to run or by its five hours near full
	for _, k := range []string{"c", "d"} {
		p := provider.Provider{ID: "go10582-pin-ready-" + k, Routing: provider.PaceDrain}
		got, wg := weigh(p, []candidate{key(p.ID, "b"), key(p.ID, k)}, "deepseek-v4.1-flash", provider.Chat)
		ws := []Weighed{weighed(got[0], p, wg, false, provider.Chat), weighed(got[1], p, wg, false, provider.Chat)}
		if ws[1].DrainSoon {
			t.Fatalf("%s is drained by its pace", nameOfKey(k))
		}
		if readyForNew(ws, 1) {
			t.Fatalf("%s is ready for a new conversation", nameOfKey(k))
		}
	}
}

// nameOfKey names a key of the pins for a test's failure line.
func nameOfKey(k string) string {
	switch k {
	case "c":
		return "a month at 98% with 18 days to run"
	case "d":
		return "a five hours at 98%"
	}
	return "a month at 98% with no reset told"
}

// nameOf names a routing for a test's failure line.
func nameOf(routing string) string {
	switch routing {
	case provider.PaceDrain:
		return "pace-drain"
	case provider.Pace:
		return "pace"
	}
	return "smart"
}
