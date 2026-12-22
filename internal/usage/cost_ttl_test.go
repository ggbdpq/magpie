package usage

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

// OpenAI bills a Responses cache write kept 12 hours at 2.5× input, where a
// 30-minute one (the cache_write the record aggregates) is 1.25× (#9784). A
// record that keeps the split bills its 12-hour writes at theirs and the
// rest at the 30-minute price; one that names no split (a record from before
// it was kept) bills whole as it did.
func TestCostAtCacheWriteTTLSplit(t *testing.T) {
	// built out of the wire forms, as a record saved and a price given come
	// back: the 12-hour price and count ride their cache_write_12h names
	var p catalog.Price
	if err := json.Unmarshal([]byte(`{"input":4,"output":10,"cache_read":0.4,"cache_write":5,"cache_write_12h":10}`), &p); err != nil {
		t.Fatal(err)
	}
	var split, whole Record
	if err := json.Unmarshal([]byte(`{"cache_write":3000,"cache_write_12h":2000}`), &split); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"cache_write":3000}`), &whole); err != nil {
		t.Fatal(err)
	}
	split.Time, whole.Time = time.Now(), time.Now()

	// 1000 written for 30 minutes at 5, 2000 for 12 hours at 10
	if got, want := split.CostAt(p), (1000*5+2000*10)/1e6; math.Abs(got-want) > 1e-9 {
		t.Errorf("split record costs %v, want %v (1000 at the 30-minute price, 2000 at 2.5× input)", got, want)
	}
	// a record with the aggregate alone: all 3000 at the 30-minute price,
	// as it always was
	if got, want := whole.CostAt(p), 3000*5/1e6; math.Abs(got-want) > 1e-9 {
		t.Errorf("aggregate record costs %v, want %v", got, want)
	}
	if math.Abs(split.CostAt(p)-whole.CostAt(p)-2000*5/1e6) > 1e-9 {
		t.Errorf("two records of the same aggregate write but another TTL cost the same: %v vs %v",
			split.CostAt(p), whole.CostAt(p))
	}
}
