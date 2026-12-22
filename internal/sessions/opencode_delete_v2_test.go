package sessions

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenCodeDeleteV2UsesMatchingCLI(t *testing.T) {
	data, _ := setupMore(t)
	ocMakeV2(t, filepath.Join(data, "opencode", "opencode.db"))
	t.Cleanup(ForceCLIGone())
	old := OpenCode2CLI
	t.Cleanup(func() { OpenCode2CLI = old })
	OpenCode2CLI = func(bin string) string { return "rune/opencode-cli.exe" }
	called := false
	stubOpenCodeDelete(t, func(_ context.Context, bin, id string) error {
		called = true
		if bin != "rune/opencode-cli.exe" || id != ocMain {
			t.Fatalf("wrong CLI or session: %s %s", bin, id)
		}
		return errors.New("synthetic lock")
	})
	if _, err := Delete("opencode", ocMain); !called || err == nil || !strings.Contains(err.Error(), "synthetic lock") {
		t.Fatalf("Delete called = %v, error = %v", called, err)
	}
	if len(keptSources()) != 0 {
		t.Fatal("failed v2 delete kept calls")
	}
}
