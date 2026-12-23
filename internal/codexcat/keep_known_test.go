package codexcat

import (
	"encoding/json"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

// KeepKnown carries a gone entry over from the catalog on disk only when
// Codex reads it whole: Codex fails the whole catalog on an entry that
// lacks a field it requires ("missing field `truncation_policy`",
// LemonFish233 on X), so an entry carried from an older magpie's file —
// one that passed a vendor's short list through before entries were
// completed — would take every thread down with it, worse than the one
// gone id (#4864) it was carried for. complete fills such fields of an
// entry magpie makes from magpie's own entry for the model; a carried one
// has nothing of the model left to fill it from, so it is left: the
// thread on it stays as it is today, and the rest go on sending.
func TestKeepKnownCarriesOnlyWhatCodexCanRead(t *testing.T) {
	b := Catalog([]catalog.Model{{ID: "relay/live", Name: "Live", Efforts: []string{"high"}}})
	// a gone entry as magpie writes one: whole, Codex reads it
	was := codexParses(t, Catalog([]catalog.Model{{ID: "relay/gone-ok", Name: "Gone OK", Efforts: []string{"low"}}}))["relay/gone-ok"]
	if was == nil {
		t.Fatal("no entry to carry")
	}
	w, err := json.Marshal(was)
	if err != nil {
		t.Fatal(err)
	}
	// a gone entry an older magpie passed through from a relay's short
	// list, before entries were completed: no truncation_policy, nor the
	// rest of what Codex requires with it (LemonFish233 on X)
	short := []byte(`{"slug":"relay/gone-short","display_name":"Gone Short","supported_reasoning_levels":[{"effort":"low","description":"Quick"}],"shell_type":"shell_command","support_verbosity":false,"base_instructions":"You are a coding agent."}`)
	cur := []byte(`{"models":[` + string(w) + `,` + string(short) + `]}`)
	by := codexParses(t, KeepKnown(cur, b))
	if by["relay/live"] == nil {
		t.Errorf("the list served now is not there:\n%s", b)
	}
	if e := by["relay/gone-ok"]; e == nil || e["visibility"] != "hide" {
		t.Errorf("the gone entry Codex reads whole was not carried:\n%s", b)
	}
	if e := by["relay/gone-short"]; e != nil {
		t.Errorf("an entry Codex fails the whole catalog on was carried:\n%s", b)
	}
}
