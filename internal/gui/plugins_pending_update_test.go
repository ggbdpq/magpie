package gui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
)

// The last update look survives a restart in plugin-updates.json, but the
// process-local git head cache does not. The installed list must still carry
// the waiting commit, so its update controls paint before /api/plugins/git
// answers, or when that ask never answers.
func TestPluginsStateKeepsPendingGitUpdateWhenHeadCacheIsCold(t *testing.T) {
	cfg := pluginsSandbox(t)
	const (
		spec = "github:issue-8282/repository"
		pkg  = "magpie-issue-8282"
		have = "fdaa691"
		next = "3b411a5"
	)
	writeJSON := func(path string, v any) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeJSON(filepath.Join(plugin.Dir(), "package.json"), map[string]any{
		"dependencies": map[string]string{pkg: spec},
	})
	writeJSON(filepath.Join(plugin.Target(spec), "package.json"), map[string]any{
		"name": pkg, "version": "1.0.0",
	})
	if err := os.WriteFile(filepath.Join(plugin.Target(spec), ".bun-tag"), []byte("issue-8282-repository-"+have), 0o644); err != nil {
		t.Fatal(err)
	}
	writeJSON(filepath.Join(cfg, "plugins.json"), map[string]any{
		"plugins": []map[string]any{{"spec": spec}},
	})
	writeJSON(filepath.Join(cfg, "plugin-updates.json"), map[string]any{
		"waiting": []map[string]any{{
			"spec": spec, "package": pkg, "version": have, "latest": next, "git": true,
		}},
		"updated": []any{},
	})

	var got *pluginEntryJSON
	state := pluginsState(context.Background(), nil)
	for i := range state.Plugins {
		if e := &state.Plugins[i]; e.Spec == spec {
			got = e
			break
		}
	}
	if got == nil {
		t.Fatalf("%s isn't in the installed list", spec)
	}
	if got.Commit != have || got.Head != next {
		t.Fatalf("pending git update = %s -> %s, want %s -> %s", got.Commit, got.Head, have, next)
	}
}

// An auto-update can outlive its three-day chip, but belongs to neither
// a different installed version nor a later installation of the same one.
func TestPluginsStateInstalledDates(t *testing.T) {
	cfg := pluginsSandbox(t)
	t.Setenv("MAGPIE_BUN", "")
	defer plugin.ListInBackground(plugin.ListInBackground(false))
	write := func(dir, file, body string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(cfg, "plugins.json", `{"plugins":[{"spec":"one"},{"spec":"two"},{"spec":"three","addedAt":"2025-04-01T00:00:00Z"}]}`)
	write(cfg, "plugin-updates.json", `{"updated":[
		{"package":"one","to":"2.0.0","at":"2025-02-01T00:00:00Z"},
		{"package":"two","to":"1.0.0","at":"2025-02-01T00:00:00Z"},
		{"package":"three","to":"2.0.0","at":"2025-02-01T00:00:00Z"}
	]}`)
	for _, spec := range []string{"one", "two", "three"} {
		write(plugin.Target(spec), "package.json", `{"version":"2.0.0"}`)
	}
	b, err := json.Marshal(pluginsState(t.Context(), nil).Plugins)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Spec, UpdatedAt string
		AutoUpdated     *plugin.Updated
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("installed rows: %+v", rows)
	}
	want := map[string]string{"one": "2025-02-01T00:00:00Z"}
	for _, r := range rows {
		if r.UpdatedAt != want[r.Spec] || r.AutoUpdated != nil {
			t.Errorf("%s: local update date %q, chip %+v; want %q and no chip", r.Spec, r.UpdatedAt, r.AutoUpdated, want[r.Spec])
		}
	}
}
