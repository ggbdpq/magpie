package gateway

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// #5085: A is at its cap. B's last reading put it at 30%, but is
// hours old. A request goes to B only once /usage has read it anew.
func TestCarefulRoutesToSavedClaude(t *testing.T) {
	claudeMythosAccounts(t, false)
	const a, b = "a@example.com", "b@example.com"
	old := allowances
	allowances = provider.Allowances
	t.Cleanup(func() {
		allowances = old
		provider.LoginUsageVia(nil)
		provider.UsageClaudeVia(nil)
		provider.ForgetAllowances()
		provider.ForgetClaudeLimitsForTest(b)
	})
	carefulTried.Lock()
	carefulTried.at = nil
	carefulTried.Unlock()
	if err := provider.SetRouting("claude", provider.Pace); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetAffinity("claude", provider.AffinityStrict); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetCapStop("claude", true); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{a, b} {
		if err := provider.SetWindowCap("claude", u, "5 hours", 90); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SetCapCareful("claude", true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	stale := now.Add(-3 * time.Hour)
	end := now.Add(2 * time.Hour)
	provider.ForgetAllowances()
	provider.LoginUsageVia(func(_ context.Context, agent string) map[string]provider.SubscriptionQuota {
		if agent != "claude" {
			return nil
		}
		return map[string]provider.SubscriptionQuota{
			a: {Provider: "claude", Windows: []provider.QuotaWindow{{Name: "5 hours", Span: 5 * time.Hour, Used: 95, ResetsAt: &end}}},
			b: {Provider: "claude", AsOf: &stale, Windows: []provider.QuotaWindow{{Name: "5 hours", Span: 5 * time.Hour, Used: 30, ResetsAt: &end}}},
		}
	})
	provider.Allowances("claude")
	provider.LoginUsageVia(nil)
	if at, _, ok := provider.UsageRead("claude", b); !ok || !at.Equal(stale) {
		t.Fatalf("B read at %v, want %v", at, stale)
	}
	var runs atomic.Int32
	provider.UsageClaudeVia(func(_ context.Context, dir string) (string, error) {
		if dir != "" {
			runs.Add(1)
		}
		return "Current session: 30% used · resets " + end.UTC().Format("Jan 2 at 3:04pm") + " (UTC)\nCurrent week (all models): 12% used · resets " + now.Add(72*time.Hour).UTC().Format("Jan 2 at 3:04pm") + " (UTC)", nil
	})
	if code, got := claudeAsk(t, New(), "claude-sonnet-5"); code != 200 || got != "tok-b claude-sonnet-5" || runs.Load() != 1 {
		t.Fatalf("got %d %q, saved /usage runs %d; want B after one run", code, got, runs.Load())
	}
}
