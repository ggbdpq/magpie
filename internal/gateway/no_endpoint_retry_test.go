package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// #9436: a picked model survived a failed plugin listing without a usable
// endpoint. No request went out, but the gateway tried the member seven times.
func TestNoEndpointIsNotBusy(t *testing.T) {
	const why = "Acme has no endpoint configured"
	busy := reply{502, "", `{"error":{"message":"` + why + `"}}`}
	ok := reply{200, "", chatOK}
	for _, tc := range []struct {
		name string
		next []reply
	}{
		{"alone", nil},
		{"next member", []reply{ok}},
		{"next member busy", []reply{busy, ok}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			scaled(t, time.Second)
			bg := plugin.ListInBackground(false)
			t.Cleanup(func() { plugin.ListInBackground(bg) })
			if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
				t.Fatal(err)
			}
			for path, data := range map[string]string{
				"plugins.json":     `{"plugins":[{"spec":"acme-auth"}]}`,
				"plugin-auth.json": `{"acme":{"type":"api","key":"k"}}`,
			} {
				if err := os.WriteFile(filepath.Join(settings.Dir(), path), []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// A previously cached listing, with no package or URL to infer an endpoint from.
			plugin.UseCached([]plugin.Provider{{
				ID: "acme", Name: "Acme", Spec: "acme-auth",
				Methods: []plugin.Method{{Type: "api"}}, ListError: "offline",
			}})
			t.Cleanup(func() { plugin.UseCached(nil) })
			if err := provider.Save(provider.Provider{ID: "acme", Models: []string{"m"}}); err != nil {
				t.Fatal(err)
			}
			model, want := "acme/m", 502
			if tc.next != nil {
				scriptedOn(t, "b", provider.Chat, &scripted{replies: tc.next})
				if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"acme/m", "b/m"}, Routing: provider.Ordered, Patience: 4}); err != nil {
					t.Fatal(err)
				}
				model, want = "group/g", 200
			}
			s := New()
			code, body := postAs(t, s, "", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
			tries := lastRoute(s).Tries
			var path []string
			for _, tr := range tries {
				path = append(path, tr.ID)
			}
			if code != want || strings.Join(path, ",") != "acme"+strings.Repeat(",b", len(tc.next)) {
				t.Fatalf("status %d, route %v; want %d, one local attempt and %d on b: %.120s", code, path, want, len(tc.next), body)
			}
			first := tries[0]
			if first.Status != 502 || first.Again != 0 || first.Replan != 0 || !strings.Contains(first.Error, why) {
				t.Errorf("local failure: %+v", first)
			}
		})
	}
	// An actual upstream 502 with the same words is still transient.
	t.Run("upstream", func(t *testing.T) {
		fresh(t)
		scaled(t, time.Second)
		scriptedOn(t, "acme", provider.Chat, &scripted{replies: []reply{busy, ok}})
		s := New()
		code, body := postAs(t, s, "", `{"model":"acme/m","messages":[{"role":"user","content":"hi"}]}`)
		if tr := lastRoute(s).Tries; code != 200 || len(tr) != 2 || tr[0].Status != 502 {
			t.Fatalf("status %d, tries %d, want successful retry: %.120s", code, len(tr), body)
		}
	})
}
