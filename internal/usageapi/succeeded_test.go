package usageapi

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/usage"
)

// Succeeded goes by the final reply, not what it cost or whether it
// reported any tokens. A retry that answered belongs under both filters.
func TestRequestsSucceeded(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	at := time.Now().Add(-time.Hour)
	free := 0.0
	for i, r := range []usage.Record{
		{Status: 200, Output: 4, OwnCost: &free},
		{Status: 200, HandedOn: true},
		{Status: 200, Tries: 2, Output: 3},
		{Status: 200, Error: "empty reply", Output: 5},
		{Status: 204},
		{Status: 205},
		{Status: 302},
		{Status: 502, Tries: 2},
		{Status: usage.StatusCanceled, Error: usage.AgentCanceled},
		{Status: 200, FirstText: 10},
	} {
		r.Time, r.Agent, r.Provider, r.Model = at.Add(time.Duration(i)*time.Second), "codex", "relay", "m"
		usage.Append(r)
	}

	req := httptest.NewRequest("GET", "/api/usage/requests?period=all&succeeded=1", nil)
	f := FilterIn(req)
	l := LedgerPage(usage.All, f, 1, 1)
	if l.Total != 3 || l.Calls != 3 || l.Output != 7 || l.Retried != 1 || len(l.Rows) != 1 || l.Rows[0].Tries != 2 {
		t.Fatalf("Succeeded kept %d rows, %d calls, %d output; want 3, 3, 7 with the retry on page two", l.Total, l.Calls, l.Output)
	}
	rows, _, _ := usage.Ledger(usage.All, f)
	if len(rows) != 3 || rows[0].FirstText != 10 || rows[1].Tries != 2 || rows[2].Output != 4 {
		t.Fatalf("Succeeded export: %+v", rows)
	}
	q, err := ReadRequestsQuery(req.URL)
	if err != nil || LedgerPage(q.Period, q.Filter, 0, 10).Total != 3 {
		t.Fatalf("gateway Succeeded filter: %+v, %v", q, err)
	}
	req.URL.RawQuery = "succeeded=maybe"
	if _, err := ReadRequestsQuery(req.URL); err == nil || err.Param != "succeeded" {
		t.Fatalf("bad succeeded flag: %v", err)
	}
}
