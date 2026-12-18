package agent

import (
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/edit"
)

// The stream_idle_timeout_ms the user set in magpie's provider table stays
// when the table is written again (TheRealKamisama on #10420): Codex's own
// 300000 default gives up on a response whose first parsable event is late,
// and a slow upload of many images crosses it while only the gateway's
// keepalive comments have come. The workaround the report verified — 900000
// under [model_providers.magpie] — is a hand edit made after the takeover,
// and putProvider rewrote the table from its predefined fields alone and
// dropped it: a value the user set is not magpie's to take back.
func TestPutProviderKeepsUserStreamIdleTimeout(t *testing.T) {
	const taken = `model_provider = "magpie"
model = "fake/m1"

[model_providers.magpie]
name = "magpie"
base_url = "http://127.0.0.1:1/v1"
wire_api = "responses"
experimental_bearer_token = "k"
stream_idle_timeout_ms = 900000
`
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, taken)
	path := filepath.Join(home, ".codex", "config.toml")
	cx := codex(home)
	if !cx.Wired() {
		t.Fatalf("fixture is not wired:\n%s", read())
	}
	// a Sync that rewrites the table: the sign-in wants requires_openai_auth
	// on a table that has none of it (authStale), so putProvider runs
	if err := cx.Sync(); err != nil {
		t.Fatal(err)
	}
	table, err := edit.GetTOMLTable(path, "model_providers.magpie")
	if err != nil {
		t.Fatal(err)
	}
	// the rewrite happened: the sign-in's requires_openai_auth is there now
	if table["requires_openai_auth"] != "true" {
		t.Fatalf("the table was not rewritten:\n%s", read())
	}
	if table["stream_idle_timeout_ms"] != "900000" {
		t.Fatalf("stream_idle_timeout_ms dropped by the rewrite:\n%s", read())
	}
}

// The profile wiring rewrites [model_providers.magpie] of
// magpie.config.toml too, and the stream_idle_timeout_ms the user set there
// is kept as well (#10420).
func TestCodexProfilePutKeepsUserStreamIdleTimeout(t *testing.T) {
	home, _ := codexHome(t, "", "")
	cx := codex(home)
	if err := cx.Field("scope").Set("profile"); err != nil {
		t.Fatal(err)
	}
	cx = codex(home)
	if err := cx.Apply("model", "fake/m1"); err != nil {
		t.Fatal(err)
	}
	path := cx.Path
	// the user's own timeout, and a stale base_url beside it, set by hand
	// after the take: the stale base_url is what the rewrite is seen by
	if err := edit.SetTOMLKey(path, "model_providers.magpie", "stream_idle_timeout_ms", 900000); err != nil {
		t.Fatal(err)
	}
	if err := edit.SetTOMLKey(path, "model_providers.magpie", "base_url", "https://stale.example/v1"); err != nil {
		t.Fatal(err)
	}
	if err := cx.Apply("model", "fake/m1"); err != nil {
		t.Fatal(err)
	}
	table, err := edit.GetTOMLTable(path, "model_providers.magpie")
	if err != nil {
		t.Fatal(err)
	}
	if table["base_url"] == "https://stale.example/v1" || table["base_url"] == "" {
		t.Fatalf("the table was not rewritten:\n%s", fileBytes(path))
	}
	if table["stream_idle_timeout_ms"] != "900000" {
		t.Fatalf("stream_idle_timeout_ms dropped by the rewrite:\n%s", fileBytes(path))
	}
}
