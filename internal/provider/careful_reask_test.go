package provider

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// #5085: a saved Claude account at 30% of a 90% cap has a reading
// hours old. Only a fresh reading can give it back to careful routing.
func TestCarefulReaskReadsASavedClaudeAccount(t *testing.T) {
	claudeThree(t) // team@ and max@ saved, Claude Code on pro@
	setClaudeReads(t, "asked")
	t.Cleanup(func() { setClaudeReads(t, "") })
	saved := "max@x.com"

	// B's reading, as a restart leaves it: hours old, 30% of the window
	now := time.Now()
	claudeUsage.Lock()
	if claudeUsage.m == nil {
		claudeUsage.m = map[string]claudeUsageEntry{}
	}
	claudeUsage.m[strings.ToLower(saved)] = claudeUsageEntry{
		at: now.Add(-3 * time.Hour), tried: now.Add(-3 * time.Hour), whole: true,
		ws: []QuotaWindow{{Name: "Current session", Used: 30}, {Name: "Current week (all models)", Used: 12}},
	}
	claudeUsage.Unlock()
	t.Cleanup(func() {
		claudeUsage.Lock()
		delete(claudeUsage.m, strings.ToLower(saved))
		claudeUsage.Unlock()
	})

	// the resets /usage names, in the zone it names them in: the
	// session's inside its 5-hour span, the week's days out
	dubai, err := time.LoadLocation("Asia/Dubai")
	if err != nil {
		t.Fatal(err)
	}
	resetAt := func(d time.Duration) string { return now.In(dubai).Add(d).Format("Jan 2 at 3:04pm") }
	text := "Current session: 30% used · resets " + resetAt(2*time.Hour) + " (Asia/Dubai)\n" +
		"Current week (all models): 12% used · resets " + resetAt(72*time.Hour) + " (Asia/Dubai)"

	var mu sync.Mutex
	var dirs []string
	UsageClaudeVia(func(_ context.Context, dir string) (string, error) {
		mu.Lock()
		dirs = append(dirs, dir)
		mu.Unlock()
		return text, nil
	})
	t.Cleanup(func() { UsageClaudeVia(nil) })

	// A careful read must not override "When I ask".
	Allowances("claude")
	ReadUsageNow(context.Background(), "claude", saved)
	mu.Lock()
	manual := slices.Clone(dirs)
	mu.Unlock()
	if len(manual) != 0 {
		t.Fatalf("manual mode ran /usage for %v", manual)
	}
	setClaudeReads(t, "")
	if !ReadUsageNow(context.Background(), "claude", saved) {
		t.Fatal("the re-read came back with nothing")
	}
	mu.Lock()
	ran := slices.Clone(dirs)
	mu.Unlock()
	// B is read in its own directory; neither the active nor the
	// other saved account was asked for.
	if !slices.Equal(ran, []string{claudeAccountDir(saved)}) {
		t.Fatalf("/usage ran for %v, want only %s", ran, claudeAccountDir(saved))
	}
	at, failed, ok := UsageRead("claude", saved)
	if !ok || failed || time.Since(at) >= claudeAskFloor {
		t.Fatalf("B's reading after the re-read: at %v failed %v ok %v", at, failed, ok)
	}
	al, known := Allowances("claude")[saved]
	if !known {
		t.Fatal("B's allowance is missing after the re-read")
	}
	used := 0.0
	for _, l := range al {
		used = max(used, l.Used)
	}
	if used != 30 {
		t.Fatalf("B reads %.0f%% used, want the fresh 30%%: %+v", used, al)
	}

	// the floor between readings holds for the careful ask too: a second
	// ask at once is answered by the reading just taken, not the vendor
	if !ReadUsageNow(context.Background(), "claude", saved) {
		t.Fatal("the second re-read came back with nothing")
	}
	mu.Lock()
	ran = slices.Clone(dirs)
	mu.Unlock()
	if !slices.Equal(ran, []string{claudeAccountDir(saved)}) {
		t.Fatalf("/usage ran again inside the floor: %v", ran)
	}

	// A failed reading must not turn the last good 30% into permission.
	claudeUsage.Lock()
	e := claudeUsage.m[saved]
	e.tried = now.Add(-time.Hour)
	claudeUsage.m[saved] = e
	claudeUsage.Unlock()
	UsageClaudeVia(func(context.Context, string) (string, error) { return "", errClaudeCannotRun })
	if !ReadUsageNow(t.Context(), "claude", saved) {
		t.Fatal("the failed re-read never returned")
	}
	if _, failed, ok := UsageRead("claude", saved); !ok || !failed {
		t.Fatal("the failed reading let the account through")
	}
}
