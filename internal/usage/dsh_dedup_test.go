package usage

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// A dsh call through magpie's gateway is logged by the gateway, and read
// again from dsh's session file, which sends the gateway no session header
// (calls_dsh.go): the two records were left to the fallback pairing, which
// a gateway record of dsh's can make nothing of — dsh names no session it
// was sent — and the call was counted twice, once by the gateway with the
// provider that answered, once as a Local session (provider
// session-unknown) (#9990). Both name the reply by the response id the
// gateway released it with, as Codex's two records do, so they pair by it
// and the call counts once.
func TestDshCallsThroughGatewayCountedOnce(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local))
	// the gateway's own record, under a provider of the user's own — not
	// one of the names magpie writes a route of dsh's under, so the file's
	// call is read as a call of its own (dshGatewayProvider)
	Append(Record{Time: now.Add(-time.Hour), Agent: "dsh", Provider: "mymagpie", Model: "hy4flash", Input: 700, Output: 70, CacheRead: 300, Millis: 9000, Status: 200, ResponseID: "2b3b423e47a2447c85338589e9e0c254"})
	old := LogCalls
	LogCalls = func(time.Time) []sessions.Call {
		return []sessions.Call{
			{Time: now.Add(-time.Hour).Add(9500 * time.Millisecond), Agent: "dsh", Session: "dsh-s1", Model: "hy4flash",
				ResponseID: "2b3b423e47a2447c85338589e9e0c254", Tokens: sessions.Tokens{Input: 700, Output: 70, CacheRead: 300}},
		}
	}
	t.Cleanup(func() { LogCalls = old })

	rows, sum, _ := Ledger(Month, Filter{})
	if len(rows) != 1 {
		t.Fatalf("the ledger holds %d rows of one call through the gateway, want 1: sources %v", len(rows), sourcesOf(rows))
	}
	if rows[0].Source == "log" {
		t.Fatalf("the row kept is the file's, not the gateway's: %+v", rows[0])
	}
	if sum.Calls != 1 || sum.Input != 700 || sum.Output != 70 {
		t.Fatalf("totals %+v, want the call once", sum)
	}
	if p := QueryPage(Month, Filter{}, 0, 10); p.Total != 1 {
		t.Fatalf("the page holds %d rows of one call through the gateway, want 1", p.Total)
	}
}

// The page's pairs say which local chunk a poll reads and which of its rows
// a gateway record matched: a dsh call's response id is looked up among the
// picks the gateway named, and the two pair as dsh's own. A dsh id on
// another agent's record pairs none: the pair is one agent's own, both
// sides of it (#9990).
func TestPairsDshCallsByResponseID(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	gateway, local := &rowChunk{}, &rowChunk{}
	gateway.add(Row{Record: Record{Time: now, Agent: "dsh", Model: "hy4flash", ResponseID: "resp-dsh-1"}}, "", 0, false)
	local.add(Row{Record: Record{Time: now, Agent: "dsh", Model: "hy4flash", ResponseID: "resp-dsh-1"}, Source: "log"}, "", 0, false)
	// the id another agent's record names is none of dsh's to pair by, and
	// one of dsh's records is none of Codex's
	gateway.add(Row{Record: Record{Time: now, Agent: "codex", Model: "gpt-6", ResponseID: "resp-x"}}, "", 1, false)
	local.add(Row{Record: Record{Time: now, Agent: "dsh", Model: "hy4flash", ResponseID: "resp-x"}, Source: "log"}, "", 1, false)
	locals := []*rowChunk{local}
	foldCodexRows(locals) // a poll folds the chunks first
	pairs, _ := codexChunkResponsePairs([]*rowChunk{gateway}, locals, nil)
	if got, ok := pairs[rowRef{gateway, 0}]; !ok || got != (rowRef{local, 0}) {
		t.Fatalf("dsh's pair: %v ok %v, want the file's own call", got, ok)
	}
	if _, ok := pairs[rowRef{gateway, 1}]; ok {
		t.Fatal("a dsh id on a Codex record's call paired")
	}
}

func sourcesOf(rows []Row) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Source)
	}
	return out
}
