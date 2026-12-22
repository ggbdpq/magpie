package agent

import (
	"os"
	"path/filepath"
	"testing"
)

// The profile in Desktop's configLibrary holds settings of the user's own
// (#2035), and Desktop can die mid-write: off then finds a file there it
// can't read as an object. What it holds is unknown, never nothing: off
// keeps the bytes aside instead of making their loss final, and goes on
// with the rest of the off.
func TestClaudeDesktopOffKeepsAnUnparsedProfile(t *testing.T) {
	home, p := desktopSandbox(t)
	os.MkdirAll(p.dir, 0o755)
	a := claudeDesktop(home)
	f := a.Field("provider")
	if err := f.Set("magpie"); err != nil {
		t.Fatal(err)
	}
	// the user's own settings, cut short where Desktop died
	cut := `{"inferenceProvider":"gateway","inferenceGatewayBaseUrl":"http://old:1","sshHostAllowlist":["corp.example"],"chatTabEnabled":true,"defaultModelEffort":`
	desktopWrite(t, p.prof, cut)
	if err := f.Set(""); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p.prof); err == nil {
		t.Fatalf("the profile is still there after off:\n%s", b)
	}
	kept, _ := filepath.Glob(p.prof + ".bad-*")
	if len(kept) != 1 {
		t.Fatalf("the cut-short profile was not kept aside: %v", kept)
	}
	if b, err := os.ReadFile(kept[0]); err != nil || string(b) != cut {
		t.Fatalf("what was kept aside is not what was there:\n%s\nwant\n%s", b, cut)
	}
	// off went on: magpie is out, and on again works from a clean slate
	if f.Get() != "" {
		t.Fatalf("get after off: %q", f.Get())
	}
	if err := f.Set("magpie"); err != nil {
		t.Fatal(err)
	}
	if m := desktopJSON(t, p.prof); m["inferenceProvider"] != "gateway" {
		t.Errorf("profile after on again: %v", m)
	}
}
