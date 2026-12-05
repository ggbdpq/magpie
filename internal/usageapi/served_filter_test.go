package usageapi

import (
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

// A pick in the served split keeps the calls the member that answered made:
// the Requests page's ?served= reads as the split's rows do, a routed call
// by its member, any other by its model (#8753).
func TestLedgerKeepsTheServedPick(t *testing.T) {
	h := t.TempDir()
	testenv.SetHome(t, h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	now := time.Now()
	usage.Append(usage.Record{Time: now.Add(-2 * time.Minute), Agent: "codex", Provider: "remote-magpie", Model: "group/hard", Served: "deepseek-x", Input: 100, Status: 200})
	usage.Append(usage.Record{Time: now.Add(-time.Minute), Agent: "codex", Provider: "remote-magpie", Model: "group/hard", Served: "glm-x", Input: 10, Status: 200})
	usage.Append(usage.Record{Time: now.Add(-30 * time.Second), Agent: "codex", Provider: "relay", Model: "sol", Input: 5, Status: 200})

	l := LedgerPage(usage.All, FilterOf(url.Values{"served": []string{"deepseek-x"}}), 0, 100)
	if l.Calls != 1 || len(l.Rows) != 1 || l.Rows[0].Served != "deepseek-x" {
		t.Fatalf("the served pick kept %d calls: %+v", l.Calls, l.Rows)
	}
	if l := LedgerPage(usage.All, FilterOf(url.Values{}), 0, 100); l.Calls != 3 {
		t.Fatalf("no pick keeps them all: %d", l.Calls)
	}
}
