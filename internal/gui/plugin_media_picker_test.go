package gui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// A plugin lists its image and video models among the others. Only those
// with their own row and no other output leave the main picker (#11265).
func TestPluginMediaPicker(t *testing.T) {
	dir := pluginsSandbox(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins.json"), []byte(`{"plugins":[{"spec":"@example/acme"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-auth.json"), []byte(`{"acme":{"type":"api","key":"test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pp := plugin.Provider{
		ID: "acme", Spec: "@example/acme", Name: "Acme", NPM: "@ai-sdk/openai-compatible", Decide: true,
		Methods: []plugin.Method{{Type: "api"}}, Accounts: []plugin.Account{{Key: "acme", Type: "api", AccountID: "sample"}},
		Models: []plugin.Model{
			{ID: "picture", OutputsSaid: true, Outputs: []string{"image"}},
			{ID: "clip", OutputsSaid: true, Outputs: []string{"video"}},
			{ID: "both", OutputsSaid: true, Outputs: []string{"text", "video"}},
			{ID: "other", NPM: "@ai-sdk/anthropic", OutputsSaid: true, Outputs: []string{"image"}},
			{ID: "unknown"},
			{ID: "judge", Decides: true, OutputsSaid: true},
			{ID: "marked", Decides: true, OutputsSaid: true, Outputs: []string{"video"}},
		},
	}
	plugin.UseCached([]plugin.Provider{pp})
	t.Cleanup(func() { plugin.UseCached(nil) })
	p, err := provider.Find(pp.ID)
	if err != nil {
		t.Fatal(err)
	}
	info := providerInfo(*p, nil)
	if len(info.Models) != len(pp.Models) || !slices.Equal(info.DrawIDs, []string{"picture"}) || !slices.Equal(info.FilmIDs, []string{"clip", "both", "marked"}) ||
		info.Deciders == nil || !slices.Contains(*info.Deciders, "judge") {
		t.Fatalf("got %d models, image %v, video %v, deciders %v", len(info.Models), info.DrawIDs, info.FilmIDs, info.Deciders)
	}
	b, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		MediaOnly []string `json:"mediaOnly"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.MediaOnly, []string{"picture", "clip"}) {
		t.Fatalf("media-only picks = %v, want [picture clip]", got.MediaOnly)
	}
}
