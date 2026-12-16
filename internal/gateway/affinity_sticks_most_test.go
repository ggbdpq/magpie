package gateway

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// A rush of conversations nobody comes back to — the report's workload,
// some ten or fifteen single-turn requests a second — filled sticks.m past
// what stickKeep's sweep could take (nothing was thirty days old), and kept
// it growing, every answer scanning the whole map under sticks for nothing
// (#10395). What the memory keeps is bounded now, at what a write of the
// file keeps twice over: past it the oldest go, the newest stay, and one
// let go is read from the file again when its conversation comes back, as
// after a restart.
func TestSticksBoundedInMemory(t *testing.T) {
	fresh(t)
	was := sticksFlushAfter
	sticksFlushAfter = time.Hour // none of this flood written while it runs
	t.Cleanup(func() {
		flushSticks()
		sticksFlushAfter = was
		sticks.Lock()
		sticks.m, sticks.opening, sticks.forks = map[string]stick{}, map[string]stick{}, map[string]string{}
		sticks.Unlock()
	})
	sticks.Lock()
	sticks.m, sticks.opening, sticks.forks = map[string]stick{}, map[string]stick{}, map[string]string{}
	sticks.Unlock()
	c := candidate{p: provider.Provider{ID: "a", Key: "k"}, model: "m", rest: "a"}
	// every conversation fresh: the 30 days of stickKeep takes none of
	// them, as the report had it
	for i := range sticksMost + 64 {
		answered(fmt.Sprintf("conv-%d", i), c, 1, Usage{})
	}
	sticks.Lock()
	n := len(sticks.m)
	st, ok := stickOf(fmt.Sprintf("conv-%d", sticksMost+63))
	sticks.Unlock()
	if n > sticksMost {
		t.Fatalf("sticks.m holds %d conversations, want no more than sticksMost (%d): nothing bounded the memory, and every answer scanned it all under sticks (#10395)", n, sticksMost)
	}
	if !ok || st.model != "m" || st.who != c.who() {
		t.Fatalf("the conversation answered last is not known as it was: %+v, %v", st, ok)
	}
}

// The seals an account refused are bounded as the sticks are: a rush of
// conversations filled refusedSeals.m past the 30 days stickKeep sweeps
// too, and every refusal scanned it all under refusedSeals (#10395).
func TestRefusedSealsBounded(t *testing.T) {
	fresh(t)
	t.Cleanup(func() {
		refusedSeals.Lock()
		refusedSeals.m = map[string]sealsRefused{}
		refusedSeals.Unlock()
	})
	refusedSeals.Lock()
	refusedSeals.m = map[string]sealsRefused{}
	refusedSeals.Unlock()
	for i := range refusedMost + 64 {
		ss := sha256.Sum256([]byte(fmt.Sprintf("sealed-%d", i)))
		noteRefused(fmt.Sprintf("conv-%d", i), "b#k", [][sha256.Size]byte{ss})
	}
	refusedSeals.Lock()
	n := len(refusedSeals.m)
	r, ok := refusedSeals.m[fmt.Sprintf("conv-%d|b#k", refusedMost+63)]
	refusedSeals.Unlock()
	if n > refusedMost {
		t.Fatalf("refusedSeals.m holds %d conversations, want no more than refusedMost (%d): nothing bounded the memory, and every refusal scanned it all under refusedSeals (#10395)", n, refusedMost)
	}
	if !ok || len(r.seals) != 1 {
		t.Fatalf("the conversation refused last is not known as it was: %+v, %v", r, ok)
	}
}

// A group's rules keep what they decided of a conversation bounded as the
// sticks are, at twice what the file keeps (#10395).
func TestTurnRulesBounded(t *testing.T) {
	fresh(t)
	was := sticksFlushAfter
	sticksFlushAfter = time.Hour // no turn-rules.json written while it runs
	t.Cleanup(func() {
		flushSticks()
		sticksFlushAfter = was
		turnRules.Lock()
		turnRules.m = map[string]turnRule{}
		turnRules.Unlock()
	})
	turnRules.Lock()
	turnRules.m = map[string]turnRule{}
	turnRules.Unlock()
	g := provider.Group{ID: "r", Rules: []provider.Rule{{Use: "a/small", Tokens: 1000}}}
	req := &Request{Messages: []Message{{Role: "user", Parts: []Part{{Kind: Text, Text: "hi"}}}}}
	ask := func(access.Identity, string, []string, before, bool, string) (verdict, error) {
		t.Error("the classifier was asked")
		return verdict{}, nil
	}
	// every conversation fresh: the 30 days of stickKeep takes none of them
	for i := range rulesMost + 64 {
		key := fmt.Sprintf("s%d|conv-%d", i%3, i)
		ruleFor(key, g, nil, req, "claude", ask, "")
	}
	turnRules.Lock()
	n := len(turnRules.m)
	_, ok := turnRules.m[fmt.Sprintf("s%d|conv-%d", (rulesMost+63)%3, rulesMost+63)]
	turnRules.Unlock()
	if n > rulesMost {
		t.Fatalf("turnRules.m holds %d conversations, want no more than rulesMost (%d): nothing bounded the memory, and every turn decided scanned it all under turnRules (#10395)", n, rulesMost)
	}
	if !ok {
		t.Fatal("the conversation decided last is not known")
	}
}
