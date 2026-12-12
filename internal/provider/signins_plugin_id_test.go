package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
)

// #9863: plugin accounts of one provider are matched by record id, and
// the id is built from the identity the sign-in states alone. Two keys
// saying one identity were left out both, dropping the account silently
// out of every sync — and the other computer's copy with it — and a
// sign-in stating no identity was matched by its key alone, which the
// second and later accounts of a provider carry only as a random suffix,
// so the same account on two computers never matched.

// Two keys of one provider say one identity: one record stands for it —
// the later renewed, what the merge would keep across computers — not
// neither. The other sign-in is not taken away; it only stays out of the
// records here.
func TestPluginRecordsKeepOneOfOneIdentity(t *testing.T) {
	old := json.RawMessage(`{"type":"oauth","access":"a1","refresh":"r1","expires":1000,"accountId":"x@z.com"}`)
	later := json.RawMessage(`{"type":"oauth","access":"a2","refresh":"r2","expires":2000,"accountId":"x@z.com"}`)
	s := &SignIns{Plugins: map[string]json.RawMessage{"loomy": old, "loomy#k2": later}}
	hs := s.Hashes()
	if len(hs) != 1 {
		t.Fatalf("two sign-ins of one identity left %d records, both dropped out of the sync: %v", len(hs), hs)
	}
	if h := hs["plugin|loomy|x@z.com"]; h != credHash(later) {
		t.Fatalf("the identity isn't carried by the later renewed sign-in: %v", hs)
	}

	// the same credential under two keys is one account: one record for it
	same := json.RawMessage(`{"type":"api","key":"sk-same-12345678"}`)
	s = &SignIns{Plugins: map[string]json.RawMessage{"loomy#k1": same, "loomy#k2": same}}
	hs = s.Hashes()
	if len(hs) != 1 {
		t.Fatalf("one sign-in held twice left %d records: %v", len(hs), hs)
	}
	if hs["plugin|loomy|#"+credHash(same)] != credHash(same) {
		t.Fatalf("the duplicated credential isn't carried by its credential's id: %v", hs)
	}
}

// One account, no identity it states, the same api key pasted on two
// computers: each keeps it under a key of its own (the second and later
// accounts of a provider take a random suffix), and the credential is the
// only identity there is — the same credential is the same account,
// whatever its key is called.
func TestPluginSignInWithoutAnIdentityIsItsCredential(t *testing.T) {
	api := json.RawMessage(`{"type":"api","key":"sk-test-1234567890"}`)
	other := json.RawMessage(`{"type":"api","key":"sk-other-9876543210"}`)
	a := &SignIns{Plugins: map[string]json.RawMessage{"loomy#a1b2c3": api, "loomy": other}}
	b := &SignIns{Plugins: map[string]json.RawMessage{"loomy#d4e5f6": api}}

	var shared []string
	for id, h := range a.Hashes() {
		if h != "" && b.Hashes()[id] == h {
			shared = append(shared, id)
		}
	}
	if len(shared) != 1 {
		t.Fatalf("the same api sign-in on two computers matches %d record ids, never the same one: %v / %v",
			len(shared), a.Hashes(), b.Hashes())
	}
}

// A sign-in that states no identity but renews (an expiry to renew
// against) keeps its key: a renewal must not turn the account into a
// remove-and-add on the other computers, so the credential doesn't stand
// in for its id.
func TestPluginSignInThatRenewsKeepsItsKey(t *testing.T) {
	oauth := json.RawMessage(`{"type":"oauth","access":"a","refresh":"r","expires":1234}`)
	s := &SignIns{Plugins: map[string]json.RawMessage{"kiro#qq1": oauth}}
	if h, ok := s.Hashes()["plugin|kiro#qq1"]; !ok || h != credHash(oauth) {
		t.Fatalf("a renewing sign-in's id isn't its key: %v", s.Hashes())
	}
}

// The whole two-computer path: one computer's file holds two sign-ins of
// one identity (say, a copy renewed elsewhere landed beside its original).
// Their record going silent took the account out of the sync, and the
// other computer's copy was then taken away as one removed there — a
// two-sided loss with nothing reported. One record stands for the
// identity, it goes on up, and the other computer's copy stays.
func TestPluginSignInsOfOneIdentityAreNotTakenAwayBoth(t *testing.T) {
	signIn(t)
	old := json.RawMessage(`{"type":"oauth","access":"a1","refresh":"r1","expires":1000,"accountId":"x@z.com"}`)
	later := json.RawMessage(`{"type":"oauth","access":"a2","refresh":"r2","expires":2000,"accountId":"x@z.com"}`)
	id := "plugin|loomy|x@z.com"
	here := &SignIns{Plugins: map[string]json.RawMessage{"loomy": old, "loomy#k2": later}}
	server := &SignIns{Plugins: map[string]json.RawMessage{"loomy": old}} // the copy the other computer put up
	prev := map[string]string{id: credHash(old)}

	merged, _, hashes := MergeSignIns(here, server, prev)
	if hashes[id] == "" {
		t.Fatalf("two sign-ins of one identity go up as none, the account silently out of the sync: %v", hashes)
	}

	// the other computer, holding the copy in its plugin-auth.json, syncing
	// against what went up
	if err := os.MkdirAll(filepath.Dir(plugin.AuthPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plugin.AuthPath(), []byte(`{"loomy":`+string(old)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	other := &SignIns{Plugins: map[string]json.RawMessage{"loomy": old}}
	_, plan, _ := MergeSignIns(other, merged, prev)
	if _, err := ApplySignIns(plan); err != nil {
		t.Fatal(err)
	}
	m, err := plugin.AuthEntries()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m["loomy"]; !ok {
		t.Fatalf("the other computer's copy of the account was taken away as one removed there: %v", m)
	}
	if !strings.Contains(string(m["loomy"]), `"a2"`) && !strings.Contains(string(m["loomy"]), `"a1"`) {
		t.Fatalf("the account's sign-in is neither copy: %s", m["loomy"])
	}
}
