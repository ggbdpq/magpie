package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

// A read of quota-history.json that failed while the file was there (not
// the missing file a cold start starts with, which is no history as it
// should be) must not end in the file written over with a history read as
// empty: a merge that arrived while the file couldn't be read waits, and
// its flush must not write what it held over what the file held.
func TestQuotaHistoryReadFailureKeepsTheFile(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	quotaHistWindow(t, time.Hour) // the merged history waits; the flush writes it
	t0 := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	r5 := t0.Add(5 * time.Hour)
	path := quotaHistPath()

	// A's history, on disk, written as the history writes itself: this
	// process hasn't written it (nothing is held as quotaHistOwn) and no
	// flush waits, so the next reading reads the file
	a := quotaHist{quotaHistKey("codex", "a@x.com"): {"5 hours": {{At: t0, Left: 80, ResetsAt: &r5}}}}
	b, err := marshalQuotaHist(a)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	// the file can't be read while the merge arrives, and is back before
	// the flush writes: what it holds must come out of this whole
	other := quotaHist{quotaHistKey("codex", "b@x.com"): {"5 hours": {{At: t0.Add(5 * time.Minute), Left: 50, ResetsAt: &r5}}}}
	data, _ := json.Marshal(other)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	if err := MergeQuotaHistory(data, t0.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	FlushQuotaHistory()

	quotaHistMu.Lock()
	quotaHistOwn = quotaHistMine{} // read the file itself
	quotaHistMu.Unlock()
	hs := QuotaHistories(t0.Add(-time.Hour), "", "")
	if p := lineOf(t, hs, "a@x.com", "5 hours"); len(p) != 1 || p[0].Left != 80 {
		t.Fatalf("a's history lost over the read that failed: %+v", p)
	}
	if p := lineOf(t, hs, "b@x.com", "5 hours"); len(p) != 1 || p[0].Left != 50 {
		t.Fatalf("b's merged points = %+v", p)
	}
}

// A file that isn't there is no history, as a cold start starts: a merge
// writes what it got, and nothing waits for a read that can't happen.
func TestQuotaHistoryMissingFileIsNoHistory(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t0 := time.Now().UTC().Truncate(time.Minute)
	other := quotaHist{quotaHistKey("codex", "b@x.com"): {"5 hours": {{At: t0, Left: 50}}}}
	data, _ := json.Marshal(other)
	if err := MergeQuotaHistory(data, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	hs := QuotaHistories(t0.Add(-time.Hour), "", "")
	if p := lineOf(t, hs, "b@x.com", "5 hours"); len(p) != 1 || p[0].Left != 50 {
		t.Fatalf("b's points after a cold start = %+v", p)
	}
}

// A file that doesn't parse is kept aside before it is written over, as it
// was: the write goes on once the original is kept.
func TestQuotaHistoryUnparsableFileKeptAside(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t0 := time.Now().UTC().Truncate(time.Minute)
	path := quotaHistPath()
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := quotaHist{quotaHistKey("codex", "b@x.com"): {"5 hours": {{At: t0, Left: 50}}}}
	data, _ := json.Marshal(other)
	if err := MergeQuotaHistory(data, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	kept, err := filepath.Glob(path + ".bad-*")
	if err != nil || len(kept) != 1 {
		t.Fatalf("the unparsable file kept aside = %v, %v", kept, err)
	}
	if raw, err := os.ReadFile(kept[0]); err != nil || string(raw) != "{nope" {
		t.Fatalf("what was kept aside = %q, %v", raw, err)
	}
	if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), "b@x.com") {
		t.Fatalf("the file after the write = %q, %v", raw, err)
	}
}

// The same for quota-misses.json: stretches noted while the file couldn't
// be read must not write over the stretches it held.
func TestQuotaMissesReadFailureKeepsTheFile(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t0 := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	path := quotaMissesPath()
	key := quotaHistKey("codex", "a@x.com")
	b, err := json.Marshal(map[string][]QuotaMiss{key: {{From: t0, To: t0.Add(10 * time.Minute), Why: "dial tcp: i/o timeout"}}})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	noteQuotaMisses([]SubscriptionQuota{{Provider: "codex", Name: "Codex", User: "b@x.com", ReadError: "connect: connection refused"}}, t0.Add(20*time.Minute))
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	quotaHistMu.Lock()
	defer quotaHistMu.Unlock()
	var m map[string][]QuotaMiss
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &m) != nil {
		t.Fatalf("quota-misses.json unreadable: %v, %v", m, err)
	}
	if len(m[key]) != 1 || m[key][0].Why != "dial tcp: i/o timeout" {
		t.Fatalf("a's stretch lost over the read that failed: %+v", m[key])
	}
}

// The same for balance-history.json, read to be changed and written back
// (as a fold of keys is): a history read as empty because the file
// couldn't be read must not be written over the file when it is back.
func TestBalanceHistoryReadFailureKeepsTheFile(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t0 := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	path := balanceHistPath()
	a := balanceHist{quotaHistKey("codex", "a@x.com"): {{At: t0, Amount: 5}}}
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	balanceHistMu.Lock()
	h := readBalanceHist() // the file can't be read: empty
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	// it is back before the write, as a transient failure's is
	key := quotaHistKey("codex", "b@x.com")
	h[key] = append(h[key], BalancePoint{At: t0.Add(time.Minute), Amount: 3})
	writeBalanceHist(h)
	balanceHistMu.Unlock()

	var m balanceHist
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &m) != nil {
		t.Fatalf("balance-history.json unreadable: %v, %v", m, err)
	}
	if pts := m[quotaHistKey("codex", "a@x.com")]; len(pts) != 1 || pts[0].Amount != 5 {
		t.Fatalf("a's balance history lost over the read that failed: %+v", pts)
	}
}
