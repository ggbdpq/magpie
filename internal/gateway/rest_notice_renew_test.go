package gateway

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A 429 out of quota rests its account till the time the vendor named,
// and a notice on the row says so (limit_notice.go). A later reading of
// the windows can find the window full no more before that time —
// ChatGPT's week renewed days ahead of the reset the refusal named,
// reading 0% used with a later reset, the windows already on the new
// cycle when read (#10617). The rest stands (#2718): the vendor is asked
// once again instead (askOnRenewalLocked). But the notice kept saying
// the old cycle's reset, beside the row's renewed window: a notice whose
// time a reading has outlived is let go when the vendor is asked on the
// reading's word; refused again, it is noted again (noteLimit).
func TestStartedReadingLetsTheRefusalNoticeGo(t *testing.T) {
	fresh(t)
	// an agent no other test, nor an earlier run of this one, reads
	agent := fmt.Sprintf("plugin:agy-notice-%d", easedRuns.Add(1))
	const user, model = "me@example.com", "claude-opus-4-6"
	// the reset the windows read stands at: the vendor's windows moved to
	// the new cycle with the old one spent, days before the refusal's
	// own word (12-22 07:46) passes (#10617)
	later := time.Now().Add(8 * 24 * time.Hour).Truncate(time.Second)
	var mu sync.Mutex
	used, resets := 99.0, later
	provider.LoginUsageVia(func(_ context.Context, ag string) map[string]provider.SubscriptionQuota {
		if ag != agent {
			return map[string]provider.SubscriptionQuota{}
		}
		mu.Lock()
		defer mu.Unlock()
		r := resets
		return map[string]provider.SubscriptionQuota{user: {Provider: ag, Windows: []provider.QuotaWindow{
			{Name: "Claude Opus 4.6", Model: model, Used: used, Span: 7 * 24 * time.Hour, ResetsAt: &r},
		}}}
	})
	t.Cleanup(func() { provider.LoginUsageVia(nil) })
	readAs := func(u float64, at time.Time) {
		t.Helper()
		mu.Lock()
		used, resets = u, at
		mu.Unlock()
		provider.StaleAllowance(agent, user)
		for deadline := time.Now().Add(10 * time.Second); ; {
			if a := provider.Allowances(agent)[user]; len(a) > 0 && a[0].Used == u && a[0].Resets.Equal(at) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the reading never said %v%% till %s", u, at.Format(time.TimeOnly))
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	readAs(99, later) // as read when the account was refused: full, the new cycle already standing
	readAs(99, later)

	c := candidate{p: provider.Provider{ID: "agy-cli", Account: &provider.Account{Agent: agent, User: user}}, model: model, rest: "agy-cli@" + user}
	id := c.restID()
	// the refusal rests till the time it itself named (429, resets): the
	// old cycle's, already passed by the windows' new one
	old := time.Now().Add(115 * time.Hour).Truncate(time.Second)
	restingUntil.Lock()
	r := Rest{Why: failQuota, Status: http.StatusTooManyRequests, Until: old, By: "resets", Key: id, Model: model, agent: agent, user: user}
	restingUntil.m[id], restingUntil.note[id] = old, r
	restingUntil.Unlock()
	t.Cleanup(func() { clearRest(id) })
	noteLimit(r, http.Header{}, nil, time.Now())
	if _, ok := LimitNoticeOf(id); !ok {
		t.Fatal("the refusal was not noted")
	}
	held := func() bool {
		_, _, ok := timedHeld([]candidate{c})
		return ok
	}

	// the week reads 0% used on the new cycle (#10617), the refusal's own
	// time still standing: the vendor is asked once again, its rest
	// standing (#2718)
	readAs(0, later)
	for deadline := time.Now().Add(10 * time.Second); held(); {
		if time.Now().After(deadline) {
			t.Fatal("the window read started again, and the account is still held till the vendor's time: the vendor is never asked")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := restOf(id); !ok {
		t.Fatal("the reading lifted the rest itself; only the hold is let go (#2718)")
	}
	if _, ok := LimitNoticeOf(id); ok {
		t.Fatal("the notice still says the old cycle's reset, beside a row that reads the window started again")
	}
}

// The notice the reading let go stays let go only while the vendor's own
// word stands down: refused again on the ask, the refusal is noted again,
// and a further alike reading (the same hold, asked already) does not let
// the new notice go — #2718's lesson, the vendor's word over the
// reading's.
func TestARefusalAskedAgainKeepsItsNotice(t *testing.T) {
	fresh(t)
	// an agent no other test, nor an earlier run of this one, reads
	agent := fmt.Sprintf("plugin:agy-notice-%d", easedRuns.Add(1))
	const user, model = "me@example.com", "claude-opus-4-6"
	// the windows read on the new cycle, as #10617's did: full at the
	// refusal, 0% after, the refusal's own time still standing
	later := time.Now().Add(8 * 24 * time.Hour).Truncate(time.Second)
	var mu sync.Mutex
	used, resets := 99.0, later
	provider.LoginUsageVia(func(_ context.Context, ag string) map[string]provider.SubscriptionQuota {
		if ag != agent {
			return map[string]provider.SubscriptionQuota{}
		}
		mu.Lock()
		defer mu.Unlock()
		r := resets
		return map[string]provider.SubscriptionQuota{user: {Provider: ag, Windows: []provider.QuotaWindow{
			{Name: "Claude Opus 4.6", Model: model, Used: used, Span: 7 * 24 * time.Hour, ResetsAt: &r},
		}}}
	})
	t.Cleanup(func() { provider.LoginUsageVia(nil) })
	readAs := func(u float64, at time.Time) {
		t.Helper()
		mu.Lock()
		used, resets = u, at
		mu.Unlock()
		provider.StaleAllowance(agent, user)
		for deadline := time.Now().Add(10 * time.Second); ; {
			if a := provider.Allowances(agent)[user]; len(a) > 0 && a[0].Used == u && a[0].Resets.Equal(at) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the reading never said %v%% till %s", u, at.Format(time.TimeOnly))
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	readAs(99, later) // as read when the account was refused

	c := candidate{p: provider.Provider{ID: "agy-cli", Account: &provider.Account{Agent: agent, User: user}}, model: model, rest: "agy-cli@" + user}
	id := c.restID()
	// the refusal rests till the time it itself named: the old cycle's
	old := time.Now().Add(115 * time.Hour).Truncate(time.Second)
	restingUntil.Lock()
	r := Rest{Why: failQuota, Status: http.StatusTooManyRequests, Until: old, By: "resets", Key: id, Model: model, agent: agent, user: user}
	restingUntil.m[id], restingUntil.note[id] = old, r
	restingUntil.Unlock()
	t.Cleanup(func() { clearRest(id) })
	noteLimit(r, http.Header{}, nil, time.Now())
	if _, ok := LimitNoticeOf(id); !ok {
		t.Fatal("the refusal was not noted")
	}
	held := func() bool {
		_, _, ok := timedHeld([]candidate{c})
		return ok
	}

	readAs(0, later)
	for deadline := time.Now().Add(10 * time.Second); held(); {
		if time.Now().After(deadline) {
			t.Fatal("the window read started again, and the account is still held till the vendor's time: the vendor is never asked")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// refused again on the ask, till the same time: the rest holds again,
	// and the refusal is noted again
	r2 := r
	r2.askAt = time.Time{}
	restingUntil.Lock()
	restingUntil.m[id], restingUntil.note[id] = old, r2
	restingUntil.Unlock()
	noteLimit(r2, http.Header{}, nil, time.Now())
	if _, ok := LimitNoticeOf(id); !ok {
		t.Fatal("the refusal asked again was not noted again")
	}

	// a further reading alike asks no more of the same hold (renewAsked),
	// and the refusal's notice stands
	readAs(0, later.Add(-2*time.Hour))
	if _, ok := LimitNoticeOf(id); !ok {
		t.Fatal("the notice of the refusal asked again was let go on a reading alike, the vendor's word standing")
	}
}
