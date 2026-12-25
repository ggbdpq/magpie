package usage

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/sessions"
)

// Antigravity and dsh calls name a deployment but no other model for
// Usage to price them as (#11502).
func TestUsageDeploymentPrices(t *testing.T) {
	sessionHome(t)
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), []byte(`{
        "google":{"models":{"gemini-4-neon":{"id":"gemini-4-neon","cost":{"input":3,"output":15,"cache_read":0.15}}}},
        "anthropic":{"models":{"claude-opus-4-6":{"id":"claude-opus-4-6","cost":{"input":5,"output":25,"cache_read":0.5}}}},
        "deepseek":{"models":{"deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash","cost":{"input":0.15,"output":0.6,"cache_read":0.003}}}}
    }`), 0600); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)

	now := holdClock(t, time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC))
	tok := sessions.Tokens{Input: 100000, Output: 20000, CacheRead: 400000}
	const flash = "deepseek-v4.1-flash-expires-on-0910"
	old := LogCalls
	LogCalls = func(time.Time) []sessions.Call {
		return []sessions.Call{
			{Time: now.Add(-time.Minute), Agent: "antigravity", Session: "a", Model: "gemini-4-neon-control", Tokens: tok},
			{Time: now.Add(-2 * time.Minute), Agent: "antigravity", Session: "b", Model: "claude-opus-4-6-thinking", Tokens: tok},
			{Time: now.Add(-2 * time.Hour), Agent: "dsh", Session: "c", Model: flash, Requested: flash, Upstream: "deepseek", Tokens: tok},
		}
	}
	t.Cleanup(func() { LogCalls = old })

	want := map[string]float64{
		"gemini-4-neon-control":    0.66,
		"claude-opus-4-6-thinking": 1.20,
		flash:                      2 * 0.0282, // peak
	}
	rows, total, _ := Ledger(Month, Filter{})
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d", len(rows), len(want))
	}
	for _, r := range rows {
		cost, ok := want[r.Model]
		if !ok || !r.Priced || math.Abs(r.Cost-cost) > 1e-9 {
			t.Errorf("%s: priced %v cost %v, want %v", r.Model, r.Priced, r.Cost, cost)
		}
		delete(want, r.Model)
	}
	if total.Unpriced != 0 || math.Abs(total.Cost-1.9164) > 1e-9 {
		t.Errorf("cost %v unpriced %d, want 1.9164 and 0", total.Cost, total.Unpriced)
	}
}
