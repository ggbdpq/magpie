package usage

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// yinwu01 (#8710): a window a vendor binds to its own id of a model
// counts, in the ledger's window holds, the calls of it the user lists
// by another id (SetModelID) — countsAs. Read by the listed id alone,
// the hold says the calls drew on no window, and the card says not
// enough data while the window is the one spent.
func TestWindowHoldsCountAListedID(t *testing.T) {
	holdsHome(t)
	now := holdClock(t, time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC))
	readAt := now.Add(-2 * time.Minute)
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	if err := provider.Save(provider.Provider{ID: "or", Name: "OR", Key: "k1", Chat: "https://or.example.com/v1",
		Models: []string{"openrouter-4o", "openrouter-4o-mini"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := provider.SetModelID("or/openrouter-4o", "claude-opus-5-5"); err != nil {
		t.Fatal(err)
	}
	Append(Record{Time: now.Add(-8 * 24 * time.Hour), Agent: "claude-code", Provider: "or",
		ProviderAccount: "dee@example.com", Model: "claude-opus-5-5", Status: 200, Input: 10, Output: 10})
	Append(Record{Time: now.Add(-time.Hour), Agent: "claude-code", Provider: "or",
		ProviderAccount: "dee@example.com", Model: "claude-opus-5-5", Status: 200, Input: 1000, Output: 2000})
	qs := []provider.SubscriptionQuota{{
		Provider: "or", User: "dee@example.com", ReadAt: &readAt,
		Windows: []provider.QuotaWindow{
			{Name: "week", Used: 50, ResetsAt: at(3 * 24 * time.Hour), Span: 7 * 24 * time.Hour, Model: "openrouter-4o"},
		},
	}}
	got := WithWindowHolds(qs, now)
	w := got[0].Windows[0]
	if w.Holds == nil || w.Holds.Routed.Calls != 1 {
		t.Fatalf("the window counts the call by the id it is listed by: holds %+v", w.Holds)
	}
}
