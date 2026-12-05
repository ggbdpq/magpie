package usage

import (
	"testing"
	"time"
)

// A call a remote routing group answered went out under the group's id and
// was answered by one of its members: its tokens were the member's, so the
// split by "served" names the member that answered (Routed), and any other
// call the model it went out on — a group with no member named stays under
// the group (#8753), and a vendor's swap is no group's routing.
func TestServedSplitNamesTheMemberThatAnswered(t *testing.T) {
	rows := []Row{
		{Record: Record{Provider: "remote-magpie", Model: "group/hard", Served: "deepseek-x", Input: 100, Output: 10, Status: 200}, Routed: true},
		{Record: Record{Provider: "remote-magpie", Model: "group/hard", Served: "glm-x", Input: 5, Output: 1, Status: 200}, Routed: true},
		{Record: Record{Provider: "remote-magpie", Model: "group/hard", Served: "", Input: 7, Output: 1, Status: 200}},
		{Record: Record{Provider: "relay", Model: "sol", Served: "luna", Input: 3, Output: 1, Status: 200}, Swapped: true},
	}
	by := Breakdown(rows, "served")
	if len(by) != 4 || by[0].ID != "deepseek-x" || by[0].Input != 100 || by[0].Calls != 1 {
		t.Fatalf("the member that answered leads the split: %+v", by)
	}
	if by[1].ID != "group/hard" || by[1].Input != 7 || by[2].ID != "glm-x" || by[2].Input != 5 || by[3].ID != "sol" {
		t.Fatalf("no member named stays under the group, a swap under its model: %+v", by)
	}
}

// The ledger marks a call a remote routing group answered as routed
// (GroupRouted), so its split and its series parts name the member that
// answered it.
func TestServedSplitOfTheLedgerAndItsSeries(t *testing.T) {
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	at := time.Date(now.Year(), now.Month(), now.Day(), 0, 10, 0, 0, now.Location())
	rec := func(served string, in, mins int) Record {
		return Record{Time: at.Add(time.Duration(mins) * time.Minute), Agent: "codex", Provider: "remote-magpie", Model: "group/hard", Served: served, Input: in, Output: 1, Status: 200}
	}
	rows, _, _, _ := ledgerWith(at.Add(-time.Hour), Filter{}, []Record{
		rec("deepseek-x", 100, 0),
		rec("glm-x", 10, 1),
		rec("", 7, 2),
	}, nil)
	if !rows[2].Routed || !rows[1].Routed {
		t.Fatalf("a call a remote group answered is routed: %+v %+v", rows[1], rows[2])
	}
	if rows[0].Routed || rows[0].Swapped {
		t.Fatalf("no member named: not routed, not a swap: %+v", rows[0])
	}
	by := Breakdown(rows, "served")
	if len(by) != 3 || by[0].ID != "deepseek-x" || by[0].AllTokens() != 100+1 || by[1].ID != "glm-x" || by[1].AllTokens() != 10+1 || by[2].ID != "group/hard" || by[2].AllTokens() != 7+1 {
		t.Fatalf("the ledger's served split: %+v", by)
	}
	_, pts := LedgerSeries(Today, rows)
	if got := pts[0].By["served"]; got["deepseek-x"].Calls != 1 || got["deepseek-x"].Tokens != 100+1 || got["glm-x"].Calls != 1 || got["glm-x"].Tokens != 10+1 || got["group/hard"].Calls != 1 || got["group/hard"].Tokens != 7+1 {
		t.Fatalf("the hours' parts by served: %+v", got)
	}
}

// The requests page's cells tell a routed call's rows apart by the member
// that answered, the same as the ledger's rows do: both splits read alike.
func TestRequestsPageServedSplit(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	Append(Record{Time: now.Add(-2 * time.Minute), Agent: "codex", Provider: "remote-magpie", Model: "group/hard", Served: "deepseek-x", Input: 100, Output: 2, Status: 200})
	Append(Record{Time: now.Add(-time.Minute), Agent: "codex", Provider: "remote-magpie", Model: "group/hard", Served: "glm-x", Input: 10, Status: 200})
	Append(Record{Time: now.Add(-30 * time.Second), Agent: "codex", Provider: "relay", Model: "sol", Input: 5, Status: 200})
	page := QueryPage(All, Filter{}, 0, 100)
	by := page.By["served"]
	if len(by) != 3 || by[0].ID != "deepseek-x" || by[0].AllTokens() != 100+2 || by[1].ID != "glm-x" || by[1].AllTokens() != 10 || by[2].ID != "sol" || by[2].AllTokens() != 5 {
		t.Fatalf("the requests page's served split: %+v", by)
	}
	equalPage(t, QueryPage(All, Filter{}, 0, 100), pageFromLedger(All, Filter{}, 0, 100, LedgerOf(All, Filter{})))
}
