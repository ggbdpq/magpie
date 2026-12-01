package agent

import (
	"testing"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

// A threshold the user set on a Claude-named model is theirs even while
// Claude Code runs each model at its own window (writeWindow's budgeted,
// #2025): desktopPlan left every Claude model out before work() could read
// provider.CompactSet, and writeCompact drops the env then, so the panel's
// threshold went nowhere (#8421, DreamCats). A Claude model with none is
// still left to its own window (#1741).
func TestClaudeCompactClaudeModelBudgeted(t *testing.T) {
	home, path := desktopWindowSandbox(t)
	a := claude(home)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	budget := func(key string) string {
		v, _ := edit.GetJSON(path, budgetPath(key))
		return v
	}
	ids := map[string]string{}
	for _, e := range provider.Catalog() {
		ids[e.ID] = gateway.DesktopID(e)
	}
	// the id Desktop's Code tab hands Claude Code reads as a Claude model's
	claudeID := budgetKey(ids["v/claude-opus-4-6"])
	if claudeName(ids["v/claude-opus-4-6"]) == "" || claudeID == "" {
		t.Fatalf("v/claude-opus-4-6 is listed as %q, not a Claude model's", ids["v/claude-opus-4-6"])
	}

	// Desktop on magpie: each model gets its own window under modelSettings
	must(claudeDesktop(home).Field("provider").Set("magpie"))
	if budget(claudeID) != "" {
		t.Fatalf("no threshold set, yet %s has %q: %s", claudeID, budget(claudeID), readFile(path))
	}

	// the user's threshold is written for the id Claude Code is handed
	must(provider.SetModelCompacts("v", map[string]int{"claude-opus-4-6": 100000}))
	must(a.Sync())
	if v := budget(claudeID); v != "100000" {
		t.Fatalf("the user's 100000 on a Claude model: %s has %q: %s", claudeID, v, readFile(path))
	}
	// and it is not the env, which would take precedence over every
	// model's own entry
	if v, _ := edit.GetJSON(path, "env."+claudeCompactEnv); v != "" {
		t.Fatalf("%s %q would take precedence over every model's own", claudeCompactEnv, v)
	}

	// the same for a Claude model the main one runs on
	must(a.Field("model").Set("v/claude-opus-4-6"))
	if v := budget("v/claude-opus-4-6"); v != "100000" {
		t.Fatalf("the main Claude model's 100000: %q: %s", v, readFile(path))
	}

	// the one for every model is not the user's on a Claude model: none
	// set, it still runs to its own window (#1741)
	must(provider.SetModelCompacts("v", nil))
	must(provider.SetCompactAt(400000))
	must(a.Sync())
	if v := budget(claudeID); v != "" {
		t.Fatalf("every model's 400000 was put on a Claude model: %q: %s", v, readFile(path))
	}
}
