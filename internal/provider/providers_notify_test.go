package provider

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

// A catalog notification can read logins and start another edit.
// Keep a regression that deadlocks either lock in a separate process.
func TestProvidersNotifyAfterUnlock(t *testing.T) {
	if os.Getenv("MAGPIE_TEST_PROVIDERS_REENTER") == "" {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProvidersNotifyAfterUnlock$", "-test.count=1", "-test.timeout=20s")
		cmd.Env = append(os.Environ(), "MAGPIE_TEST_PROVIDERS_REENTER=1")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("catalog callback did not finish: %v\n%s", err, b)
		}
		return
	}
	t.Run("mirror", func(t *testing.T) {
		signIn(t)
		rememberLogins(true)
		old := catalog.Changed
		defer func() { catalog.Changed = old }()
		catalog.Changed = func() {
			catalog.Changed = old
			rememberLogins(true)
			if err := SetAccountCap("codex", "me@example.com", 70); err != nil {
				t.Error(err)
			}
		}
		if err := MirrorAutoGroupChoices(AutoGroupChoices{Off: true}); err != nil {
			t.Fatal(err)
		}
		choices, err := StoredAutoGroupChoices()
		got, _ := AccountCapsOf("codex", "me@example.com").Of("5 hours")
		if err != nil || !choices.Off || got != 70 {
			t.Fatalf("after callback: choices=%+v cap=%v err=%v", choices, got, err)
		}

	})
	// Listing the accounts moves an old enterprise login's settings
	// to its full name. A reader notified of that move can look again.
	t.Run("rename", func(t *testing.T) {
		oldGHEFiles(t, `{"providers":[{"id":"copilot","accountCaps":{"mona":60}}]}`)
		old := catalog.Changed
		defer func() { catalog.Changed = old }()
		notified := false
		catalog.Changed = func() {
			catalog.Changed = old
			rememberLogins(true)
			notified = true
		}
		if got := copilotNames(); got != "mona@a.ghe.com* hubot" {
			t.Fatalf("listed: %s", got)
		}
		if got := AccountCapOf("copilot", "mona@a.ghe.com"); got != 60 || !notified {
			t.Fatalf("after login rename: notified=%t cap=%v", notified, got)
		}
	})
}
