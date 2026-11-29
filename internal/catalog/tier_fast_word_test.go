package catalog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// #8148: a reply (or a record) that says the call ran at Fast, in the
// word the ask used ("fast", what a client writes and Claude's speed
// says, bodyTier), wasn't priced at the maker's priority rate: the mode
// is listed under OpenAI's own word ("priority"), and nothing read the
// one as the other, so the call kept the standard price.
func TestTierPriceReadsFastAsPriority(t *testing.T) {
	freshCache(t)
	// models.dev's own bytes for gpt-6.2-astra (its Fast is twice the standard)
	os.MkdirAll(filepath.Dir(CachePath()), 0o755)
	if err := os.WriteFile(CachePath(), []byte(`{"openai":{"id":"openai","models":{`+
		`"gpt-6.2-astra":{"id":"gpt-6.2-astra","cost":{"input":8,"output":40,"cache_read":0.4,"cache_write":10},`+
		`"experimental":{"modes":{"fast":{"cost":{"input":16,"output":80,"cache_read":0.8,"cache_write":20},"provider":{"body":{"service_tier":"priority"}}},`+
		`"ultrafast":{"provider":{"body":{"service_tier":"ultrafast"}}}}}}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	Reset()
	t.Cleanup(Reset)
	std := Price{Input: 8, Output: 40, CacheRead: 0.4, CacheWrite: 10}
	tp, ok := TierPrice(std, "gpt-6.2-astra", "fast", time.Now())
	if !ok {
		t.Fatal("a Fast call on gpt-6.2-astra stays at the standard price: no priority price was found for the tier said as \"fast\"")
	}
	if tp.Input != 16 || tp.Output != 80 || tp.CacheRead != 0.8 || tp.CacheWrite != 20 {
		t.Fatalf("Fast priced %+v, want the maker's priority price 16/80/0.8/20", tp)
	}
	// OpenAI's own word for it, and Claude's speed mode, are as they were
	tp, ok = TierPrice(std, "gpt-6.2-astra", "priority", time.Now())
	if !ok || tp.Input != 16 || tp.Output != 80 {
		t.Fatalf("priority priced %+v (%v), want 16/80", tp, ok)
	}
}
