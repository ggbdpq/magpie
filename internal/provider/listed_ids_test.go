package provider

import (
	"testing"
	"time"
)

// yinwu01 (#8710): a key's card can carry a window the vendor binds to
// its own id of a model, while the user lists that model by an id of
// theirs (SetModelID). Read by the listed id alone, the full window
// counts nothing, so routing sends the key what its vendor would refuse.
// The allowance counts a model by either of its ids (countsAs): the
// listed one, the vendor's own behind it. A quota group's window, bound
// by the listed id, matches as before, and a provider whose models the
// user hasn't given ids reads as it did.
func TestKeyAllowanceCountsAListedID(t *testing.T) {
	foldHome(t)
	or := Provider{ID: "or", Name: "OR", Key: "k1", Chat: "https://or.example.com/v1",
		Models: []string{"openrouter-4o", "openrouter-4o-mini"}}
	saveAll(t, or)
	if _, _, err := SetModelID("or/openrouter-4o", "claude-opus-5-5"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	t0 := now.Add(24 * time.Hour)
	a := keyAllowanceOf(or, []QuotaWindow{
		{Name: "week", Used: 100, Model: "openrouter-4o", ResetsAt: &t0, Span: 7 * 24 * time.Hour},
	}, now)
	if used, _ := a.For("claude-opus-5-5", now); used != 100 {
		t.Errorf("read by the id it is listed by: %g used, want 100", used)
	}
	if used, _ := a.For("openrouter-4o", now); used != 100 {
		t.Errorf("read by the vendor's own id still: %g used, want 100", used)
	}
}

func TestRoutedAllowanceCountsAListedID(t *testing.T) {
	foldHome(t)
	cursor := Provider{ID: "wflow", Name: "Cursor", Key: "k2", Chat: "https://cursor.example.com/v1",
		Models: []string{"grok-max"}}
	saveAll(t, cursor)
	if _, _, err := SetModelID("cursor/grok-max", "work-horse"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	t0 := now.Add(24 * time.Hour)
	q := SubscriptionQuota{Provider: "wflow", User: "dee@example.com", Windows: []QuotaWindow{
		{Name: "week", Used: 100, Model: "grok-max", ResetsAt: &t0, Span: 7 * 24 * time.Hour},
	}}
	a, ok := routedAllowance("wflow", "dee@example.com", q, now)
	if !ok {
		t.Fatal("the account is not known")
	}
	if used, _ := a.For("work-horse", now); used != 100 {
		t.Errorf("read by the id it is listed by: %g used, want 100", used)
	}
	if used, _ := a.For("grok-max", now); used != 100 {
		t.Errorf("read by the vendor's own id still: %g used, want 100", used)
	}
}
