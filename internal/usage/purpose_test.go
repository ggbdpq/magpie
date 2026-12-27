package usage

import (
	"slices"
	"testing"
	"time"
)

func TestPurposeFilter(t *testing.T) {
	for _, tc := range []struct {
		purpose string
		kinds   []string
	}{
		{"kind:thread_title", []string{"thread_title", "thread_title_reconsideration", "title_generation", "title"}},
		{"kind:guardian", []string{"guardian", "auto_review", "guardian_review"}},
		{"kind:memory_consolidation", []string{"memory_consolidation", "memgen", "memory"}},
		{"kind:collab_spawn", []string{"collab_spawn", "thread_spawn", "agent_job"}},
		{"kind:ambient_suggestions", []string{"ambient_suggestions", "ambient_suggestion_safety"}},
		{"kind:commit_message", []string{"commit_message", "pull_request_message", "commit_pull_request_message"}},
		{"kind:future_kind", []string{"future_kind"}},
		{"kind:unmarked", []string{"unmarked"}},
		{"unmarked", []string{""}},
	} {
		t.Run(tc.purpose, func(t *testing.T) {
			f := Filter{Purpose: tc.purpose, Agent: "codex", Failed: true}
			for _, kind := range tc.kinds {
				r := Record{Kind: kind, Agent: "codex", Status: 429}
				if !f.keeps(r) {
					t.Fatalf("%q did not keep %q", tc.purpose, kind)
				}
				r.Status = 200
				if f.keeps(r) {
					t.Fatal("purpose bypassed the failure filter")
				}
			}
			if f.keeps(Record{Kind: "different_unknown", Agent: "codex", Status: 429}) {
				t.Fatal("unknown purposes were combined")
			}
		})
	}
}

func TestDescriptionPurposeLabel(t *testing.T) {
	p := PurposeKinds()["thread_description"]
	if p.Purpose != "kind:thread_description" || p.Name != "Description" {
		t.Fatalf("description purpose: %+v", p)
	}
}

// TestCodexSidePurposeLabels: the Codex app's thread summary and its
// commit and pull request text are named, not "Unrecognized request
// purpose" (CyberCaius on Discord)
func TestCodexSidePurposeLabels(t *testing.T) {
	for kind, want := range map[string]PurposeKind{
		"thread_summary":              {"kind:thread_summary", "Summary"},
		"commit_message":              {"kind:commit_message", "Commit & PR text"},
		"pull_request_message":        {"kind:commit_message", "Commit & PR text"},
		"commit_pull_request_message": {"kind:commit_message", "Commit & PR text"},
	} {
		if p := PurposeKinds()[kind]; p != want {
			t.Errorf("%s: %+v, want %+v", kind, p, want)
		}
	}
}

func TestGroupReviewPurpose(t *testing.T) {
	f := Filter{Purpose: "kind:group_review"}
	if !f.keeps(Record{Kind: "group_review"}) || f.keeps(Record{Kind: "review"}) || f.keeps(Record{}) {
		t.Fatal("group reviews must be filterable apart from agent reviews and turns")
	}
	p := PurposeKinds()["group_review"]
	if p.Name != "Group review" || p.Purpose != "kind:group_review" {
		t.Fatalf("group review purpose: %+v", p)
	}
}

func TestPurposeRequestPages(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	start := Today.Since(now).Add(time.Second)
	kinds := []string{"thread_title", "review", "thread_title_reconsideration", "future_kind", "", "title_generation", "unmarked"}
	for i, kind := range kinds {
		Append(Record{Time: start.Add(time.Duration(i) * time.Second), Agent: "codex", Provider: "openai", Model: "m",
			Kind: kind, Input: 10, Output: 2, CacheRead: 3, CacheWrite: 4, Status: 200})
	}
	for _, purpose := range []string{"", "kind:thread_title", "kind:review", "kind:future_kind", "unmarked", "kind:unmarked", "kind:absent"} {
		for _, f := range []Filter{{Purpose: purpose}, {Purpose: purpose, Provider: "absent"}, {Purpose: purpose, Day: start.Format(time.DateOnly)}} {
			for _, offset := range []int{0, 1, 100} {
				got := QueryPage(Today, f, offset, 1)
				want := pageFromLedger(Today, f, offset, 1, LedgerOf(Today, Filter{}))
				equalPage(t, got, want)
			}
		}
	}
	first := QueryPage(Today, Filter{Purpose: "kind:thread_title"}, 0, 1)
	second := QueryPage(Today, Filter{Purpose: "kind:thread_title"}, 1, 1)
	if first.Total != 3 || first.Sum.Calls != 3 || first.Sum.Input != 30 || first.Sum.Output != 6 || first.Sum.CacheRead != 9 || first.Sum.CacheWrite != 12 || first.Sum.Cost <= 0 {
		t.Fatalf("title totals: %+v", first)
	}
	if second.Total != first.Total || second.Sum != first.Sum || len(first.Rows) != 1 || len(second.Rows) != 1 || first.Rows[0].Kind != "title_generation" || second.Rows[0].Kind != "thread_title_reconsideration" {
		t.Fatalf("pagination changed totals or raw kinds: first %+v, second %+v", first, second)
	}
	if !slices.Equal(first.Purposes, []string{"kind:future_kind", "kind:review", "kind:thread_title", "kind:unmarked", "unmarked"}) {
		t.Fatalf("filter options lost other purposes: %v", first.Purposes)
	}
}

// Tern's background requests interleaved with OMP's model calls (#7637).
// The pick is not a price check and applies before counting and paging.
func TestModelCallsOnly(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	for i, r := range []Record{
		{Agent: "tern", Operation: "native"},
		{Agent: "omp", Model: "free", OwnCost: new(float64)},
		{Agent: "tern", Operation: "native"},
		{Agent: "omp", CacheRead: 17, Kind: "review"},
	} {
		r.Time, r.Status = now.Add(-time.Duration(i+1)*time.Minute), 200
		Append(r)
	}
	f := Filter{Purpose: "model-calls"}
	if f.keepsRow(&Row{Source: SourceMCP, Record: Record{Requested: "tool", Kind: KindMCP}}) ||
		f.keepsRow(&Row{Source: SourceSearch, Record: Record{Requested: "api", Kind: "web_search"}}) {
		t.Error("a tool or search API name is not a model")
	}
	if !f.keeps(Record{Requested: "asked", Rejected: true}) {
		t.Error("lost the requested model of a rejected call")
	}
	first, second := QueryPage(Today, f, 0, 1), QueryPage(Today, f, 1, 1)
	if first.Total != 2 || first.Sum.Calls != 2 || first.Sum.CacheRead != 17 || second.Total != first.Total || second.Sum != first.Sum {
		t.Fatalf("model calls: %d and %d rows, want 2 with 17 cache reads on both pages", first.Total, second.Total)
	}
	if len(first.Rows) != 1 || first.Rows[0].Model != "free" || len(second.Rows) != 1 || second.Rows[0].CacheRead != 17 {
		t.Fatal("want the free model followed by the cache-only call")
	}
	if got := LedgerOf(Today, f).Rows; len(got) != 2 || got[0].Model != "free" || got[1].CacheRead != 17 {
		t.Fatal("CSV ledger disagrees with the page")
	}
	if got := QueryPage(Today, Filter{}, 0, 10).Total; got != 4 {
		t.Fatalf("clearing the pick left %d rows, want all 4", got)
	}
}
