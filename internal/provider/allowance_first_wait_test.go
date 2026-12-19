package provider

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// #6227: a group can ask the same plugin for its allowances at each
// member and again at the group. One outstanding reading gets one wait.
func TestAllowanceFirstWaitPerRead(t *testing.T) {
	sandboxHome(t)
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		LoginUsageVia(func(ctx context.Context, agent string) map[string]SubscriptionQuota {
			<-hold
			return nil
		})
		defer func() {
			close(hold)
			synctest.Wait()
			LoginUsageVia(nil)
			usedCache.Lock()
			defer usedCache.Unlock()
			for _, agent := range []string{"first-a", "first-b"} {
				delete(usedCache.m, agent)
				delete(usedCache.at, agent)
			}
		}()
		// Discovering a model doesn't use up the first routing wait.
		resume := Unwaited()
		Allowances("first-a")
		resume()
		time.Sleep(firstWait)
		start := time.Now()
		go func() { Allowances("first-a") }()
		synctest.Wait()
		time.Sleep(firstWait / 2)
		Allowances("first-a")
		if d := time.Since(start); d != firstWait {
			t.Errorf("concurrent lookup finished at %v, want the first wait %v", d, firstWait)
		}
		again := time.Now()
		Allowances("first-a")
		if d := time.Since(again); d != 0 {
			t.Errorf("another member waited %v again on the same reading", d)
		}
		other := time.Now()
		Allowances("first-b")
		if d := time.Since(other); d != firstWait {
			t.Errorf("another agent waited %v, want its own %v", d, firstWait)
		}
	})
}
