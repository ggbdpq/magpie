package provider

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// new-api's own replies: the key's calls with their quota, each named by
// the request id its reply carried, and the quota unit (docs: 500000 a
// dollar).
const (
	relayLogSKA    = `{"data":[{"request_id":"rid-1","quota":125000,"created_at":1},{"request_id":"rid-2","quota":250000},{"request_id":"","quota":5},{"request_id":"rid-3","quota":-1}]}`
	relayLogSKB    = `{"data":[{"request_id":"rid-2","quota":400000}]}`
	relayStatusOK  = `{"data":{"quota_per_unit":500000}}`
	relayStatusBad = `{"version":"v1"}`
)

// relayPanel is a fake new-api panel: what each key's log says, what the
// status query answers, and what it was asked with.
type relayPanel struct {
	sync.Mutex
	log    map[string]func(http.ResponseWriter)
	status string
	calls  []string
}

func (f *relayPanel) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.Lock()
		defer f.Unlock()
		switch r.URL.Path {
		case relayLogQuery:
			bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			f.calls = append(f.calls, "log "+bearer)
			do := f.log[bearer]
			if do == nil {
				http.Error(w, `{"error":"invalid token"}`, http.StatusUnauthorized)
				return
			}
			do(w)
		case relayStatusQuery:
			f.calls = append(f.calls, "status")
			if f.status == "" {
				http.Error(w, "broken", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(f.status))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *relayPanel) setLog(key, body string) {
	f.Lock()
	defer f.Unlock()
	f.log[key] = func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func (f *relayPanel) asked() []string {
	f.Lock()
	defer f.Unlock()
	return append([]string{}, f.calls...)
}

// relayChargeHome is a sandbox home with a priced model, a relay on
// loopback that may be asked, and the charges store empty.
func relayChargeHome(t *testing.T) {
	t.Helper()
	priceHome(t)
	priceCatalog(t)
	probeLocal = true
	t.Cleanup(func() { probeLocal = false })
	wipe := SetRelayChargeForTest("zz-no-provider", "k", "r", 1, 1, "")
	wipe()
}

func TestParseRelayLog(t *testing.T) {
	es, err := parseRelayLog([]byte(relayLogSKA))
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 || es[0].RequestID != "rid-1" || es[0].Quota != 125000 || es[1].RequestID != "rid-2" {
		t.Fatalf("read %+v: an entry without a request id or a charge under 0 is no call", es)
	}
	for _, in := range []string{``, `<html>`, `{}`, `{"data":null}`, `{"error":{"message":"no"}}`} {
		if es, err := parseRelayLog([]byte(in)); err == nil {
			t.Errorf("%q read as %v", in, es)
		}
	}
}

func TestParseRelayUnit(t *testing.T) {
	for in, want := range map[string]float64{relayStatusOK: 500000, `{"data":{"quota_per_unit":2.5}}`: 2.5} {
		got, err := parseRelayUnit([]byte(in))
		if err != nil || got != want {
			t.Errorf("%s: %v %v, want %v", in, got, err, want)
		}
	}
	for _, in := range []string{``, `[]`, `{}`, relayStatusBad, `{"data":{"quota_per_unit":0}}`, `{"data":{"quota_per_unit":-5}}`} {
		if u, err := parseRelayUnit([]byte(in)); err == nil {
			t.Errorf("%q read as %v", in, u)
		}
	}
}

func TestReadsRelayCharges(t *testing.T) {
	if !readsRelayCharges(Provider{RelayCharge: true}) {
		t.Fatal("a provider set to it is not read")
	}
	for _, p := range []Provider{
		{},                                       // not set
		{RelayCharge: true, Account: &Account{}}, // a subscription has no keys to read a log for
		{RelayCharge: true, Off: true},
		{RelayCharge: true, Hidden: true},
	} {
		if readsRelayCharges(p) {
			t.Errorf("%+v read", p)
		}
	}
}

// A relay set to RelayCharge is asked each key's log at its panel, the
// unit once, and what a key's log says is kept for pricing: each call at
// its quota over the unit, a call that is not a call left out, the file
// beside providers.json written, and the gate on from the save alone.
func TestRelayChargeReadKept(t *testing.T) {
	relayChargeHome(t)
	f := &relayPanel{log: map[string]func(http.ResponseWriter){}, status: relayStatusOK}
	f.setLog("sk-a", relayLogSKA)
	f.setLog("sk-b", relayLogSKB)
	srv := f.serve(t)
	if RelayChargesAsked() {
		t.Fatal("on before a provider says so")
	}
	if err := Save(Provider{ID: "np", Name: "NewAPI", Chat: srv.URL + "/v1", Key: "sk-a",
		Keys: []KeyAccount{{Name: "B", Key: "sk-b"}}, RelayCharge: true}); err != nil {
		t.Fatal(err)
	}
	if !RelayChargesAsked() {
		t.Fatal("a save that set it left the gate off")
	}
	readRelayCharges(t.Context())
	if c, ok := RelayChargeCost("np", keyID("sk-a"), "rid-1"); !ok || !near(c, 0.25) {
		t.Errorf("sk-a's rid-1: %v %v, want 0.25", c, ok)
	}
	if c, ok := RelayChargeCost("np", keyID("sk-a"), "rid-2"); !ok || !near(c, 0.5) {
		t.Errorf("sk-a's rid-2: %v %v, want 0.5", c, ok)
	}
	if c, ok := RelayChargeCost("np", keyID("sk-b"), "rid-2"); !ok || !near(c, 0.8) {
		t.Errorf("sk-b's rid-2: %v %v, want 0.8", c, ok)
	}
	if _, ok := RelayChargeCost("np", keyID("sk-a"), "rid-3"); ok {
		t.Error("a charge under 0 was read as a call")
	}
	if _, ok := RelayChargeCost("other", keyID("sk-a"), "rid-1"); ok {
		t.Error("another provider's name matched the call")
	}
	if _, ok := RelayChargeCost("np", keyID("sk-nope"), "rid-1"); ok {
		t.Error("another key's id matched the call")
	}
	asked := f.asked()
	if len(asked) != 3 || !strings.Contains(strings.Join(asked, ";"), "log sk-a") || !strings.Contains(strings.Join(asked, ";"), "log sk-b") {
		t.Fatalf("asked %v: each key's log once, the unit once", asked)
	}
	if _, err := os.Stat(relayChargesPath()); err != nil {
		t.Fatalf("no store beside providers.json: %v", err)
	}
	if ChargesKey() == "" {
		t.Error("a store with calls read is not named")
	}
	// a read that finds a charge changed names it anew, for the pages'
	// caches to be built again
	before := ChargesKey()
	f.setLog("sk-a", `{"data":[{"request_id":"rid-1","quota":250000}]}`)
	readRelayCharges(t.Context())
	if c, ok := RelayChargeCost("np", keyID("sk-a"), "rid-1"); !ok || !near(c, 0.5) {
		t.Errorf("after the read: %v %v, want 0.5", c, ok)
	}
	if ChargesKey() == before {
		t.Error("a charge that changed kept the caches' name")
	}
}

// The unit not told (the panel's status query failing) leaves every call
// unmatched — nothing prices at 0 — and says why; a later read that tells
// it clears that.
func TestRelayChargeUnitErrorSaysWhy(t *testing.T) {
	relayChargeHome(t)
	f := &relayPanel{log: map[string]func(http.ResponseWriter){}}
	f.setLog("sk-a", relayLogSKA)
	srv := f.serve(t)
	if err := Save(Provider{ID: "np", Name: "NewAPI", Chat: srv.URL + "/v1", Key: "sk-a", RelayCharge: true}); err != nil {
		t.Fatal(err)
	}
	readRelayCharges(t.Context())
	if _, ok := RelayChargeCost("np", keyID("sk-a"), "rid-1"); ok {
		t.Error("a call priced with no unit read")
	}
	e := ChargeErr("np", "")
	if e == "" {
		t.Fatal("the read said nothing of why")
	}
	if strings.Contains(e, "sk-a") {
		t.Errorf("the error names the key: %q", e)
	}
	f.status = relayStatusOK
	readRelayCharges(t.Context())
	if c, ok := RelayChargeCost("np", keyID("sk-a"), "rid-1"); !ok || !near(c, 0.25) {
		t.Errorf("after the unit was told: %v %v, want 0.25", c, ok)
	}
	if ChargeErr("np", "") != "" {
		t.Errorf("a read that answered left why said: %q", ChargeErr("np", ""))
	}
}

// One key's log refusing leaves that key's calls unmatched and says why,
// the key masked, and the keys that answered are priced as read.
func TestRelayChargeKeyErrorSaysWhy(t *testing.T) {
	relayChargeHome(t)
	f := &relayPanel{log: map[string]func(http.ResponseWriter){}, status: relayStatusOK}
	f.setLog("sk-b", relayLogSKB)
	srv := f.serve(t)
	if err := Save(Provider{ID: "np", Name: "NewAPI", Chat: srv.URL + "/v1", Key: "sk-a",
		Keys: []KeyAccount{{Name: "B", Key: "sk-b"}}, RelayCharge: true}); err != nil {
		t.Fatal(err)
	}
	readRelayCharges(t.Context())
	if _, ok := RelayChargeCost("np", keyID("sk-a"), "rid-1"); ok {
		t.Error("a key whose read refused priced a call")
	}
	if c, ok := RelayChargeCost("np", keyID("sk-b"), "rid-2"); !ok || !near(c, 0.8) {
		t.Errorf("the key that answered: %v %v, want 0.8", c, ok)
	}
	e := ChargeErr("np", keyID("sk-a"))
	if e == "" || !strings.Contains(e, "401") {
		t.Fatalf("why: %q, want the read's refusal", e)
	}
	if strings.Contains(e, "sk-a") {
		t.Errorf("the error names the key: %q", e)
	}
	if ChargeErr("np", keyID("sk-b")) != "" {
		t.Errorf("the key that answered left why said: %q", ChargeErr("np", keyID("sk-b")))
	}
	f.setLog("sk-a", relayLogSKA)
	readRelayCharges(t.Context())
	if c, ok := RelayChargeCost("np", keyID("sk-a"), "rid-1"); !ok || !near(c, 0.25) {
		t.Errorf("after the key answered: %v %v, want 0.25", c, ok)
	}
	if ChargeErr("np", keyID("sk-a")) != "" {
		t.Errorf("a read that answered left why said: %q", ChargeErr("np", keyID("sk-a")))
	}
}

// What was read is kept on disk and read back: a magpie that starts again
// prices at the charges read before, named the same for the caches.
func TestRelayChargesKeptOnDisk(t *testing.T) {
	relayChargeHome(t)
	f := &relayPanel{log: map[string]func(http.ResponseWriter){}, status: relayStatusOK}
	f.setLog("sk-a", relayLogSKA)
	srv := f.serve(t)
	if err := Save(Provider{ID: "np", Name: "NewAPI", Chat: srv.URL + "/v1", Key: "sk-a", RelayCharge: true}); err != nil {
		t.Fatal(err)
	}
	readRelayCharges(t.Context())
	before := ChargesKey()
	relayCharges.Lock()
	relayCharges.units, relayCharges.m, relayCharges.errs, relayCharges.path, relayCharges.digest = nil, nil, nil, "", ""
	relayCharges.Unlock()
	if ChargesKey() != before {
		t.Errorf("read back %q, want %q", ChargesKey(), before)
	}
	if c, ok := RelayChargeCost("np", keyID("sk-a"), "rid-1"); !ok || !near(c, 0.25) {
		t.Errorf("read back: %v %v, want 0.25", c, ok)
	}
}

// Nothing read yet is no name: a magpie that never read a charge prices
// as it did, and its caches are keyed as before.
func TestChargesKeyEmptyUntilRead(t *testing.T) {
	relayChargeHome(t)
	if k := ChargesKey(); k != "" {
		t.Errorf("nothing read: %q", k)
	}
}

// One read of a relay answered but left the store as it was: the pages
// are not built again for it. (readRelayCharges with a panel that says
// nothing new.)
func TestRelayChargeSameReadKeepsTheName(t *testing.T) {
	relayChargeHome(t)
	f := &relayPanel{log: map[string]func(http.ResponseWriter){}, status: relayStatusOK}
	f.setLog("sk-a", relayLogSKA)
	srv := f.serve(t)
	if err := Save(Provider{ID: "np", Name: "NewAPI", Chat: srv.URL + "/v1", Key: "sk-a", RelayCharge: true}); err != nil {
		t.Fatal(err)
	}
	readRelayCharges(t.Context())
	before := ChargesKey()
	f.Lock()
	f.calls = nil
	f.Unlock()
	readRelayCharges(t.Context())
	if ChargesKey() != before {
		t.Error("a read that found the same charges named them anew")
	}
}

// The gate is off again when no provider asks any more, so pricing asks
// nothing of the store.
func TestRelayChargeGateOffWhenUnset(t *testing.T) {
	relayChargeHome(t)
	f := &relayPanel{log: map[string]func(http.ResponseWriter){}, status: relayStatusOK}
	f.setLog("sk-a", relayLogSKA)
	srv := f.serve(t)
	if err := Save(Provider{ID: "np", Name: "NewAPI", Chat: srv.URL + "/v1", Key: "sk-a", RelayCharge: true}); err != nil {
		t.Fatal(err)
	}
	readRelayCharges(t.Context())
	if !RelayChargesAsked() {
		t.Fatal("off while a provider asks")
	}
	p, err := Find("np")
	if err != nil {
		t.Fatal(err)
	}
	p.RelayCharge = false
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	if RelayChargesAsked() {
		t.Error("on after the last provider unset it")
	}
	if _, ok := RelayChargeCost("np", keyID("sk-a"), "rid-1"); ok {
		t.Error("a gate off matched a call")
	}
}
