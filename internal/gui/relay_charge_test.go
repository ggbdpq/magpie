package gui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #8454: the editor's "Price calls at the relay's own charge" is saved on
// a preset and on a provider the user typed in, given back by
// /api/providers for the editor to open with, turned off by a save that
// says so, and why a read went without said beside it.
func TestProviderSaveKeepsRelayCharge(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	do := func(method, path, body string) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	do("POST", "/api/provider/save", `{"id":"zhipu","name":"Zhipu","preset":"zhipu","key":"zk","relayCharge":true,"new":true}`)
	if p, err := provider.Find("zhipu"); err != nil || !p.RelayCharge {
		t.Fatalf("the preset's mark wasn't kept: %+v %v", p, err)
	}
	if !strings.Contains(do("GET", "/api/providers", ""), `"relayCharge":true`) {
		t.Fatal("/api/providers doesn't give the mark back")
	}
	do("POST", "/api/provider/save", `{"id":"zhipu","from":"zhipu","name":"Zhipu","preset":"zhipu","key":"","relayCharge":false}`)
	if p, err := provider.Find("zhipu"); err != nil || p.RelayCharge {
		t.Fatalf("turned off, it stayed: %+v %v", p, err)
	}
	do("POST", "/api/provider/save", `{"id":"np","name":"NewAPI","chat":"http://127.0.0.1:9/v1","key":"k","relayCharge":true,"new":true}`)
	if p, err := provider.Find("np"); err != nil || !p.RelayCharge {
		t.Fatalf("a typed-in provider's mark wasn't kept: %+v %v", p, err)
	}
	// a read that went without an answer says why beside the mark
	restore := provider.SetRelayChargeForTest("np", provider.KeyID("k"), "rid", 1, 1, "Get /api/status: 403 Forbidden")
	defer restore()
	if !strings.Contains(do("GET", "/api/providers", ""), `"chargeErr":"Get /api/status: 403 Forbidden"`) {
		t.Fatal("/api/providers doesn't say why a read went without")
	}
}
