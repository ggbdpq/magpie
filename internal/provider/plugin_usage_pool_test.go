package provider

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
)

// A plugin's usage says the pool a window is of and the family a model's
// window belongs to, as Antigravity's plugin says them: the pool's own
// windows are pools (PoolWindow) holding the models put in them, and a page
// of text names them with their pool in place of the models' own, as the
// built-in's quota did.
func TestPluginWindowsKeepPoolAndFamily(t *testing.T) {
	t.Cleanup(AntigravityBuiltinForTest()) // the retired built-in route
	week := float64(7 * 24 * 3600)
	q := quotaOfPlugin(SubscriptionQuota{Provider: "antigravity", User: "a@gmail.com"}, plugin.Usage{Windows: []plugin.UsageWindow{
		{Name: "Gemini 3.8 Flash", Model: "gemini-3.8-flash", Family: "gemini", Pool: "Gemini", Used: fptr(20), Span: week},
		{Name: "Claude Sonnet 4.6", Model: "claude-sonnet-4-6", Family: "claude", Used: fptr(5)},
		{Name: "7 days", Pool: "Gemini", Used: fptr(20), Span: week, Aside: true},
	}})
	if len(q.Windows) != 3 {
		t.Fatalf("windows %+v", q.Windows)
	}
	m, c, p := q.Windows[0], q.Windows[1], q.Windows[2]
	if m.Pool != "Gemini" || m.Family != "gemini" || c.Pool != "" || c.Family != "claude" || p.Pool != "Gemini" || p.Family != "" {
		t.Fatalf("pool/family %q/%q %q/%q %q/%q", m.Pool, m.Family, c.Pool, c.Family, p.Pool, p.Family)
	}
	if !p.PoolWindow() || m.PoolWindow() {
		t.Fatalf("PoolWindow: pool %v, model %v", p.PoolWindow(), m.PoolWindow())
	}
	if ms := PoolMembers(q.Windows, p); len(ms) != 1 || ms[0].Model != "gemini-3.8-flash" {
		t.Fatalf("members %+v", ms)
	}
	var names []string
	for _, w := range PooledWindows(q.Windows) {
		names = append(names, w.Name)
	}
	if len(names) != 2 || names[0] != "Claude Sonnet 4.6" || names[1] != "Gemini · 7 days" {
		t.Fatalf("pooled %q", names)
	}
	if p.Span != 7*24*time.Hour {
		t.Fatalf("span %v", p.Span)
	}
}

// Antigravity names a window after the vendor's id, but explicitly counts
// calls to the collapsed model too (#6188, Moody-Sin).
func TestPluginWindowCountsItsCollapsedModel(t *testing.T) {
	now := time.Date(2026, 11, 11, 20, 6, 17, 0, time.UTC)
	reset := now.Add(4 * 24 * time.Hour)
	u := usageOfJSON(t, `{"windows":[
		{"name":"Gemini 3.8 Flash (High)","used":100,"model":"gemini-3.8-flash-high","family":"Gemini",
		 "models":["gemini-3.8-flash-high","gemini-3.8-flash"],"resetsAt":"2026-11-15T20:06:17Z"},
		{"name":"7 days","used":100,"pool":"Gemini","aside":true}
	]}`)
	q := quotaOfPlugin(SubscriptionQuota{}, u)
	w := q.Windows[0]
	a := allowanceOf(q.Windows, now)
	for _, model := range []string{"gemini-3.8-flash", "gemini-3.8-flash-high"} {
		used, renews := a.For(model, now)
		if used != 100 || len(renews) != 1 || !renews[0].Equal(reset) || !a.Full(model, 98, now).Equal(reset) {
			t.Errorf("%s: used %v, renews %v, full until %v, want 100 until %v", model, used, renews, a.Full(model, 98, now), reset)
		}
		if !w.CountsIn(q.Windows, model) || len(a.capLimits(model)) != 2 {
			t.Errorf("%s: not counted by its own window and the pool", model)
		}
	}
	for _, model := range []string{"gemini-3.8-flash-low", "gemini-3.8-flash-lite"} {
		if w.Counts(model) || a.Scoped(model) {
			t.Errorf("counted unlisted model %s", model)
		}
	}
	// A list of exclusions alone does not say the family id counts.
	u.Windows[0].Models = nil
	u.Windows[0].NotModels = []string{"gemini-3.8-flash-high"}
	q = quotaOfPlugin(SubscriptionQuota{}, u)
	a = allowanceOf(q.Windows, now)
	for _, model := range []string{"gemini-3.8-flash", "gemini-3.8-flash-high"} {
		if q.Windows[0].Counts(model) || a.Scoped(model) {
			t.Errorf("notModels: counted %s", model)
		}
	}
}
