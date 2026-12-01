package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// copilotHome signs one Copilot account in without touching the real one,
// so the provider's own /models list and price tiers are the ones read.
func copilotHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("COPILOT_HOME", filepath.Join(home, ".copilot"))
	logins := filepath.Join(filepath.Dir(provider.Path()), "logins.json")
	if err := os.MkdirAll(filepath.Dir(logins), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logins, []byte(`[{"agent":"copilot","user":"octocat","seen":"2026-11-21T00:00:00Z","on":true,"auth":{"oauth_token":"gho_test"}}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)
}

// The Copilot tiered window is not what the vendor's list or models.dev
// say: 272K is Copilot's default price tier, and the model takes up to
// MaxContext at the long-context price. `magpie model context` must say
// so, or a user who asks for 600K has no way to learn where 272K came
// from (#6590).
func TestModelContextSaysCopilotPriceTierAndMost(t *testing.T) {
	copilotHome(t)
	catalog.Changed = nil
	// the model as copilotModels.apply leaves it: the default tier's
	// prompt is the window, the limits' prompt is the most it takes
	if err := catalog.SaveLive("copilot", "https://api.githubcopilot.com", []catalog.Model{{
		ID: "gpt-6-luna", Context: 272000, MaxContext: 872000,
		Price: &catalog.Price{Input: 0.1, Output: 0.5, Tiers: []catalog.Tier{{Above: 272000, Input: 0.2, Output: 0.75}}},
	}}); err != nil {
		t.Fatal(err)
	}
	out := saidArgs(t, "context", "copilot/gpt-6-luna")
	t.Logf("magpie model context copilot/gpt-6-luna:\n%s", out)
	if !strings.Contains(out, "272k") {
		t.Fatalf("context copilot/gpt-6-luna: %q; want the 272k working window", out)
	}
	if !strings.Contains(out, "default price tier") {
		t.Errorf("context copilot/gpt-6-luna: %q; want the window named as Copilot's default price tier", out)
	}
	if !strings.Contains(out, "872k") || !strings.Contains(out, "long-context price") {
		t.Errorf("context copilot/gpt-6-luna: %q; want the 872k most and the long-context price above 272K", out)
	}
	if strings.Contains(out, "what the vendor's list and models.dev say") {
		t.Errorf("context copilot/gpt-6-luna: %q; 272K is Copilot's price tier, not the vendor's list", out)
	}
}
