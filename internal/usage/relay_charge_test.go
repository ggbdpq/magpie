package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A call whose relay says what it deducted for it costs that, over what
// the call said of itself and over the official price's estimate; a call
// the relay says nothing of prices as it did (#8454).
func TestCostAtTheRelaysCharge(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	pr := Pricer()(Record{Time: now, Provider: "openai", Model: "m", Input: 1, Status: 200})
	if pr == nil {
		t.Fatal("no price")
	}
	restore := provider.SetRelayChargeForTest("np", provider.KeyID("sk-a"), "rid-9", 100000, 500000, "")
	defer restore()
	matched := Record{Time: now, Provider: "np", ProviderKeyID: provider.KeyID("sk-a"), RequestID: "rid-9", Input: 1e6, Output: 1e6, Status: 200}
	if got := matched.CostAt(*pr); !near(got, 0.2) {
		t.Errorf("matched: $%v, want the relay's 0.2, not the estimate's 10", got)
	}
	own := 4.0
	said := matched
	said.OwnCost = &own
	if got := said.CostAt(*pr); !near(got, 0.2) {
		t.Errorf("a call that said its own cost too: $%v, want the relay's 0.2", got)
	}
	unmatched := matched
	unmatched.RequestID = "rid-8"
	if got := unmatched.CostAt(*pr); !near(got, 10) {
		t.Errorf("unmatched: $%v, want the estimate's 10", got)
	}
	none := unmatched
	none.OwnCost = &own
	if got := none.CostAt(*pr); got != own {
		t.Errorf("unmatched and its own cost said: $%v, want $%v", got, own)
	}
	restore()
	if got := matched.CostAt(*pr); !near(got, 10) {
		t.Errorf("no provider asks: $%v, want the estimate's 10", got)
	}
}

// The Requests tab prices a gateway block's rows each at what its relay
// deducted for it: a matched row at the charge and marked as one the
// source said, an unmatched row of the same shape (only its request id
// apart) at the estimate — the rows' shared price is not the place the
// charges meet.
func TestBlockRowsTakeTheRelaysCharge(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	restore := provider.SetRelayChargeForTest("openai", provider.KeyID("sk-a"), "rid-9", 100000, 500000, "")
	defer restore()
	var probe Row
	if rowText(&probe)[rowRequestID] != &probe.RequestID {
		t.Fatal("rowRequestID is not the row's request id")
	}
	key := provider.KeyID("sk-a")
	var raw rowChunk
	raw.add(Row{Record: Record{Time: now, Provider: "openai", ProviderKeyID: key, RequestID: "rid-9", Model: "m", Input: 1e6, Status: 200}}, "", 0, false)
	raw.add(Row{Record: Record{Time: now, Provider: "openai", ProviderKeyID: key, RequestID: "rid-8", Model: "m", Input: 1e6, Status: 200}}, "", 1, false)
	raw.add(Row{Record: Record{Time: now, Provider: "openai", ProviderKeyID: provider.KeyID("sk-b"), RequestID: "rid-9", Model: "m", Input: 1e6, Status: 200}}, "", 2, false)
	c, _ := newBlockPricerWithWindows(provider.Renames{}, nil, pricerWithWindows()).priceBlock(raw.pack())
	if c == nil {
		t.Fatal("no block")
	}
	r0, r1, r2 := c.row(0), c.row(1), c.row(2)
	if !near(r0.Cost, 0.2) || c.Rows[0].Flags&rowOwnCost == 0 || !r0.Priced {
		t.Errorf("matched: $%v flags %#x, want 0.2 marked as the source's", r0.Cost, c.Rows[0].Flags)
	}
	if !near(r1.Cost, 2) || c.Rows[1].Flags&rowOwnCost != 0 {
		t.Errorf("unmatched, its id apart: $%v flags %#x, want the estimate's 2 unmarked", r1.Cost, c.Rows[1].Flags)
	}
	if !near(r2.Cost, 2) || c.Rows[2].Flags&rowOwnCost != 0 {
		t.Errorf("unmatched, its key apart: $%v flags %#x, want the estimate's 2 unmarked", r2.Cost, c.Rows[2].Flags)
	}
}

// A session of the gateway counts each call of it at what the relay
// deducted, a call the relay says nothing of at nothing when no price
// names it, and says so (Priced) — with no price and no charge, not at 0
// as if that were the cost.
func TestGatewaySessionCostIsTheRelaysCharge(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	restore := provider.SetRelayChargeForTest("np", provider.KeyID("sk-a"), "rid-9", 100000, 500000, "")
	defer restore()
	key := provider.KeyID("sk-a")
	rs := []Record{
		{Time: now.Add(-time.Minute), Agent: "codex", Provider: "np", ProviderKeyID: key, RequestID: "rid-9", Model: "x", Session: "s1", Input: 1000, Output: 500, Status: 200},
		{Time: now.Add(-2 * time.Minute), Agent: "codex", Provider: "np", ProviderKeyID: key, RequestID: "rid-8", Model: "x", Session: "s1", Input: 1000, Output: 500, Status: 200},
	}
	writeRelayLog(t, rs)
	g, ok := GatewaySessionByID("codex", "s1", nil)
	if !ok {
		t.Fatal("no session")
	}
	if !near(g.Cost, 0.2) {
		t.Errorf("session: $%v, want the relay's 0.2 alone", g.Cost)
	}
	if len(g.Models) != 1 || !near(g.Models[0].Cost, 0.2) {
		t.Fatalf("model: %+v, want the relay's 0.2 alone", g.Models)
	}
	if g.Models[0].Priced {
		t.Error("a call neither priced nor charged read as priced")
	}
}

func writeRelayLog(t *testing.T, rs []Record) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(Path())
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for i := len(rs) - 1; i >= 0; i-- { // the oldest first, as the log has them
		if err := enc.Encode(rs[i]); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// The request index is built again when the charges read change, and
// kept when a read finds nothing new: a page's costs are the charges as
// they are now.
func TestRequestStateRebuiltWhenTheChargesChange(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	before := readRequestState(now).meta
	if got := readRequestState(now).meta; got != before {
		t.Fatal("nothing read, and the index's name moved")
	}
	restore := provider.SetRelayChargeForTest("np", provider.KeyID("sk-a"), "rid-9", 100000, 500000, "")
	defer restore()
	first := readRequestState(now).meta
	if first == before {
		t.Fatal("a charge read kept the index built without it")
	}
	if got := readRequestState(now).meta; got != first {
		t.Fatal("the same charges named anew moved the index")
	}
	restore2 := provider.SetRelayChargeForTest("np", provider.KeyID("sk-a"), "rid-9", 250000, 500000, "")
	defer restore2()
	if readRequestState(now).meta == first {
		t.Fatal("a charge that changed kept the index")
	}
}
