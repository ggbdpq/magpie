package gateway

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// bohr's account_inactive: the 403 baijiu666's three accounts answered the
// same request with (#10532).
const accountInactive403 = `{"error":{"code":"account_inactive","message":"account is not active","param":null,"type":"permission_error"}}`

// Two accounts of a provider answer the same request 403 account_inactive:
// the accounts' state, not the request (#10532). Read as a plain 403 it
// was forbiddenAlike's alike refusal — the first account's rest taken back
// (unforbid), the second never rested — and the inactive accounts were on
// again for every request that followed (20 of the report's next 28 routes
// tried them again). Each rests as one its vendor restricted
// (failRestricted), the account after them answers, and the next request
// asks neither again.
func TestAccountInactiveRestsTheAccount(t *testing.T) {
	forgetRouting()
	codexSignedIn(t, "b@example.com", "c@example.com")
	if err := provider.SetRouting("codex", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	var tried []string
	chatgptRefusing(t, &tried, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, accountInactive403)
	}, "acct-2")
	s := New()
	code, body := codexAskOn(s, `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
	if code != 200 || !strings.Contains(body, "pong") {
		t.Fatalf("status %d: %s (tried %v)", code, body, tried)
	}
	// the next request asks neither inactive account again
	tried = tried[:0]
	code, body = codexAskOn(s, `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
	if code != 200 || !strings.Contains(body, "pong") {
		t.Fatalf("the next request: status %d: %s (tried %v)", code, body, tried)
	}
	for _, acct := range []string{"acct-1", "acct-2"} {
		if slices.Contains(tried, acct) {
			t.Fatalf("the inactive account %s was asked again (tried %v)", acct, tried)
		}
	}
	if !slices.Contains(tried, "acct-3") {
		t.Fatalf("the account after them wasn't asked (tried %v)", tried)
	}
	// each inactive account rests, as one its vendor restricted
	for _, who := range []string{"codex@me@example.com", "codex@b@example.com"} {
		r, ok := restOf(who)
		if !ok || r.Why != failRestricted {
			t.Fatalf("%s rests %v, why %q; want it resting as restricted", who, ok, r.Why)
		}
	}
}
