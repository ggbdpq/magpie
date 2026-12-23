package codexcat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

// The installed Codex CLI can be newer than both sources magpie's lookup
// reads: its bundled catalog then has the exact text of a model the
// account's cache and magpie's bundled copy miss (#11127), and a local
// catalog entry for that model takes the exact text instead of its
// generation's older one. Every other entry keeps what it took: one an
// exact source matched, one whose model the CLI's catalog misses, a
// routing group whose members resolve differently, and a failed or absent
// CLI, which leaves the fallbacks where they were.
func TestLocalCatalogUsesInstalledCodex(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the installed Codex is a shell script here")
	}
	// an account whose cache lists gpt-6.2-astra alone, as this Codex
	// version's list does: no 6.3 of magpie's anywhere, a 6.2 the sibling
	// fallback takes and an entry with an exact source keeps
	v1Home(t, `{"etag":"W/\"a\"","models":[{"slug":"gpt-6.2-astra","base_instructions":"6.2 from the account","model_messages":{"instructions_template":"6.2 from the account"}}]}`)
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	calls := filepath.Join(dir, "calls")
	t.Setenv("PROBE_CALLS", calls)
	bin := filepath.Join(dir, "codex")
	install := func(answer string) {
		t.Helper()
		script := `#!/bin/sh
[ "$*" = "debug models --bundled" ] || exit 1
echo called >> "$PROBE_CALLS"
echo '` + answer + `'
`
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	install(`{"models":[` +
		`{"slug":"gpt-6.3-astra","base_instructions":"legacy 6.3 of the CLI","model_messages":{"instructions_template":"exact 6.3 template of the CLI"}},` +
		`{"slug":"gpt-6.2-astra","model_messages":{"instructions_template":"exact 6.2 template of the CLI"}},` +
		`{"slug":"gpt-6.1-astra","base_instructions":"exact 6.1 base of the CLI"},` +
		`{"slug":"gpt-6.2-sol","base_instructions":"exact 6.2 sol of the CLI"}]}`)

	ms := []catalog.Model{
		{ID: "codex/gpt-6.3-astra", Name: "GPT-6.3-Astra"},
		{ID: "relay/gpt-6.3-astra", Name: "GPT-6.3-Astra"},
		{ID: "relay/gpt-6.3-astra-2026-12-01", Name: "GPT-6.3-Astra"},
		{ID: "auto/gpt-6.3-astra", Name: "GPT-6.3-Astra"},
		{ID: "group/same", Name: "Same", Members: []string{"a/gpt-6.3-astra", "b/gpt-6.3-astra"}},
		{ID: "relay/gpt-6.1-astra", Name: "GPT-6.1-Astra"},
		{ID: "relay/gpt-6.4-sol", Name: "GPT-6.4-Sol"},
		{ID: "relay/gpt-7-astra", Name: "GPT-7-Astra"},
		{ID: "group/mixed", Name: "Mixed", Members: []string{"a/gpt-6.3-astra", "b/gpt-6.4-sol"}},
		{ID: "relay/gpt-6.2-astra", Name: "GPT-6.2-Astra"},
		{ID: "vendor/gpt-6.3-astra", Name: "GPT-6.3-Astra", Codex: json.RawMessage(`{"slug":"gpt-6.3-astra","base_instructions":"6.3 from the vendor"}`)},
		{ID: "mycpa/claude-opus-5", Name: "Claude Opus 5"},
	}
	unknown, _ := os.ReadFile(codexDir + "prompt.md")
	exact := "exact 6.3 template of the CLI"
	probes := func(want int) {
		t.Helper()
		b, err := os.ReadFile(calls)
		if err != nil {
			t.Fatalf("reading the probe calls: %v", err)
		}
		if got := strings.Count(string(b), "called\n"); got != want {
			t.Fatalf("probe calls: got %d, want %d", got, want)
		}
	}
	got := entryBySlug(t, ms)
	for slug, want := range map[string]string{
		"codex/gpt-6.3-astra":            exact,
		"relay/gpt-6.3-astra":            exact,
		"relay/gpt-6.3-astra-2026-12-01": exact,
		"auto/gpt-6.3-astra":             exact,
		"group/same":                     exact,
		"relay/gpt-6.1-astra":            "exact 6.1 base of the CLI",
		// the model the CLI's catalog misses keeps its generation's text
		"relay/gpt-6.4-sol":   codexOwn(t)["gpt-6.2-sol"],
		"relay/gpt-7-astra":   string(unknown),
		"group/mixed":         string(unknown),
		"mycpa/claude-opus-5": string(unknown),
		// an exact source keeps what it said, whatever the CLI has
		"relay/gpt-6.2-astra":  "6.2 from the account",
		"vendor/gpt-6.3-astra": "6.3 from the vendor",
	} {
		e := got[slug]
		if e == nil {
			t.Fatalf("%s: no entry", slug)
		}
		if e["base_instructions"] != want {
			s, _ := e["base_instructions"].(string)
			t.Errorf("%s: base_instructions %.60q, want %.60q", slug, s, want)
		}
	}
	for _, slug := range []string{"codex/gpt-6.3-astra", "group/same"} {
		if _, ok := got[slug]["model_messages"]; ok {
			t.Errorf("%s: model_messages from the installed CLI, which an older Codex may not read", slug)
		}
	}
	probes(1)

	// concurrent writers share one offline probe
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			Catalog(ms)
		}()
	}
	wg.Wait()
	probes(1)

	// an npm update can change what the CLI at the same place says: the
	// next catalog writes with its newer text
	install(`{"models":[{"slug":"gpt-6.3-astra","model_messages":{"instructions_template":"upgraded 6.3 of the CLI"}}]}`)
	got = entryBySlug(t, ms)
	if e := got["relay/gpt-6.3-astra"]["base_instructions"]; e != "upgraded 6.3 of the CLI" {
		t.Errorf("after an upgrade: base_instructions %q", e)
	}
	probes(2)

	// a CLI that says nothing readable leaves the fallbacks where they were
	install(`this is not json`)
	got = entryBySlug(t, ms)
	if e := got["relay/gpt-6.3-astra"]["base_instructions"]; e != "6.2 from the account" {
		t.Errorf("after a failed probe: base_instructions %q", e)
	}
	if e := got["group/same"]["base_instructions"]; e != "6.2 from the account" {
		t.Errorf("after a failed probe: the group's base_instructions %q", e)
	}
	if e := got["relay/gpt-6.1-astra"]["base_instructions"]; e != codexOwn(t)["gpt-6-astra"] {
		t.Errorf("after a failed probe: 6.1's base_instructions %.60q", e)
	}
	probes(3)

	// no CLI at all probes nothing and keeps the fallbacks
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	got = entryBySlug(t, ms)
	if e := got["relay/gpt-6.3-astra"]["base_instructions"]; e != "6.2 from the account" {
		t.Errorf("with no CLI: base_instructions %q", e)
	}
	probes(3)
}
