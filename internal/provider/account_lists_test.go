package provider

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

const accountListAgent = "example-agent"

func accountListHome(t testing.TB) {
	t.Helper()
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
}

func writeAccountList(t testing.TB, ls []savedLogin) {
	t.Helper()
	b, err := json.Marshal(ls)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(loginsPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loginsPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func accountListFixture(t testing.TB, n int) Provider {
	t.Helper()
	ls := make([]savedLogin, n)
	for i := range ls {
		ls[i] = savedLogin{
			Agent: accountListAgent,
			User:  fmt.Sprintf("user-%06d@example.com", i),
			ID:    fmt.Sprintf("id-%06d", i),
			Plan:  "plan",
		}
	}
	writeAccountList(t, ls)
	return Provider{ID: "example", Account: &Account{Agent: accountListAgent}}
}

// Both public account lists keep the active account's own spelling first,
// then the saved order. A case- or space-alike saved name is not another
// account, and an id always comes from the first saved record of its name.
func TestAccountListsKeepOrderSpellingAndIDs(t *testing.T) {
	accountListHome(t)
	writeAccountList(t, []savedLogin{})
	empty := Provider{ID: "example", Account: &Account{Agent: accountListAgent}}
	if got := empty.AccountRefs(); got != nil {
		t.Fatalf("no accounts: refs = %#v, want nil", got)
	}
	if got := empty.AccountIDs(); got != nil {
		t.Fatalf("no accounts: ids = %#v, want nil", got)
	}
	keys := Provider{}
	if got := keys.AccountRefs(); got != nil {
		t.Fatalf("no keys: refs = %#v, want nil", got)
	}
	if got := keys.AccountIDs(); got != nil {
		t.Fatalf("no keys: ids = %#v, want nil", got)
	}

	writeAccountList(t, []savedLogin{
		{Agent: "another-agent", User: "not-listed", ID: "id-other"},
		{Agent: accountListAgent, User: "Second@Example.com", ID: "id-second", Plan: "second-plan"},
		{Agent: accountListAgent, User: "First@Example.com", ID: "id-first", Plan: "first-plan"},
		{Agent: accountListAgent, User: " first@example.com ", ID: "id-duplicate", Plan: "duplicate-plan"},
		{Agent: accountListAgent, User: "active@example.com", ID: "id-active", Plan: "saved-active-plan"},
	})
	p := Provider{ID: "example", Account: &Account{
		Agent: accountListAgent,
		User:  " ACTIVE@Example.com ",
		Plan:  "active-plan",
	}}
	wantIDs := []AccountRef{
		{ID: "id-active", User: " ACTIVE@Example.com ", Plan: "active-plan"},
		{ID: "id-second", User: "Second@Example.com", Plan: "second-plan"},
		{ID: "id-first", User: "First@Example.com", Plan: "first-plan"},
	}
	if got := p.AccountIDs(); !reflect.DeepEqual(got, wantIDs) {
		t.Fatalf("account ids:\n got: %#v\nwant: %#v", got, wantIDs)
	}
	wantRefs := []string{" ACTIVE@Example.com ", "Second@Example.com", "First@Example.com"}
	if got := p.AccountRefs(); !reflect.DeepEqual(got, wantRefs) {
		t.Fatalf("account refs: got %#v, want %#v", got, wantRefs)
	}
	if got := LoginID(accountListAgent, " FIRST@example.com "); got != "id-first" {
		t.Fatalf("a duplicate name took id %q, want the first record's id-first", got)
	}
}

// AccountIDs uses one read-only saved-login snapshot for all of its ids.
// Looking up each name through LoginID used to clone and scan the complete
// saved list again for every account.
func TestAccountIDsUseOneSavedLoginSnapshot(t *testing.T) {
	accountListHome(t)
	p := accountListFixture(t, 8)
	release := Hold()
	defer release()
	p.AccountIDs() // warm the request's public list and the file cache
	reads, copies := loginsSeen.Load(), loginsCopied.Load()
	if got := p.AccountIDs(); len(got) != 8 {
		t.Fatalf("listed %d accounts, want 8", len(got))
	}
	if n := loginsSeen.Load() - reads; n != 1 {
		t.Errorf("8 account ids read the saved list %d times, want 1", n)
	}
	if n := loginsCopied.Load() - copies; n != 0 {
		t.Errorf("8 account ids copied the saved list %d times, want 0", n)
	}
}

// LoginID only looks at the shared saved accounts; its caller never changes
// them, so it does not need a complete clone for one name.
func TestLoginIDDoesNotCopySavedLogins(t *testing.T) {
	accountListHome(t)
	accountListFixture(t, 8)
	LoginID(accountListAgent, "user-000003@example.com") // warm the file cache
	copies := loginsCopied.Load()
	if got := LoginID(accountListAgent, "user-000003@example.com"); got != "id-000003" {
		t.Fatalf("id = %q, want id-000003", got)
	}
	if n := loginsCopied.Load() - copies; n != 0 {
		t.Fatalf("one id lookup copied the saved list %d times, want 0", n)
	}
}

// Listing more accounts grows the output and its indexes, not the number of
// complete saved-login copies. This is an allocation-count bound, not a
// timing threshold.
func TestAccountIDsAllocationsStayBounded(t *testing.T) {
	if raceOn {
		t.Skip("the race detector allocates")
	}
	one, many := 0.0, 0.0
	for _, c := range []struct {
		n   int
		got *float64
	}{
		{1, &one},
		{100, &many},
	} {
		t.Run(strconv.Itoa(c.n), func(t *testing.T) {
			accountListHome(t)
			p := accountListFixture(t, c.n)
			release := Hold()
			defer release()
			p.AccountIDs() // start from the warm request state being measured
			*c.got = testing.AllocsPerRun(30, func() { _ = p.AccountIDs() })
		})
	}
	if many > one+24 {
		t.Fatalf("100 accounts allocated %.0f objects per list, one allocated %.0f; growth above 24 means per-account full-list copies remain", many, one)
	}
}

func BenchmarkAccountIDs(b *testing.B) {
	for _, n := range []int{0, 1, 100, 830, 1660} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			accountListHome(b)
			p := accountListFixture(b, n)
			release := Hold()
			b.Cleanup(release)
			p.AccountIDs() // warm the public list and file cache equally in every run
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_ = p.AccountIDs()
			}
		})
	}
}
