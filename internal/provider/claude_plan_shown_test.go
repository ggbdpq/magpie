package provider

import "testing"

func TestClaudePlanShownTakesTheNewerNameOverAStaleTier(t *testing.T) {
	for _, c := range []struct{ sub, tier, shown, want string }{
		{"pro", "default", "max", "max"},
		{"pro", "pro", "max", "max"},
		{"pro", "", "max", "max"},
		{"pro", "default", "ultra", "ultra"},
		// a tier that names the max is finer than the name, and still wins
		{"pro", "max_5x", "ultra", "max"},
		{"pro", "max_20x", "max", "ultra"},
	} {
		if got := claudePlanShown(c.sub, c.tier, c.shown); got != c.want {
			t.Errorf("claudePlanShown(%q, %q, %q) = %q, want %q", c.sub, c.tier, c.shown, got, c.want)
		}
	}
}
