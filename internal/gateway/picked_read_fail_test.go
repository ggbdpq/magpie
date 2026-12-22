package gateway

import (
	"os"
	"testing"
	"time"
)

// A read of the picked-model file that fails for a reason other than the
// file's absence (permissions mid-restore, a half-written entry) must not
// be kept as if it were the file's contents: the pick is read again on the
// next request, so once the failure clears a request goes back to the
// model the user picked, not to the catalog's first entry until magpie
// restarts. The picks here are ids no catalog lists (one is not listed by
// its provider at all, one is), so a fall to the catalog's first entry
// never reads as the pick.
func TestPickedReadFailReread(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	outOfCatalog(t, "http://127.0.0.1:1")
	desktopPicked.Lock()
	desktopPicked.model, desktopPicked.from, desktopPicked.at = "", "", time.Time{}
	desktopPicked.Unlock()
	sciencePicked.Lock()
	sciencePicked.model, sciencePicked.from = "", ""
	sciencePicked.Unlock()
	// a Claude id of its own, named by no provider, that no catalog lists:
	// the fall is to another model, as before any pick
	const asked = "haiku"
	const sciPick = "other/not-listed" // its provider is on, so it is served
	const dskPick = "relay/claude-sonnet-5-5"
	turn := []byte(`{"max_tokens":32000,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":"hi"}]}`)

	// Science: only the first read fails — the pick file is a directory —
	// and the file is back for the next request, no restart between.
	spath := sciencePickedPath()
	if err := os.MkdirAll(spath, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := scienceTurn(asked, turn); got == asked || got == sciPick {
		t.Fatalf("science, the failed read: went to %q, want a fall to a listed model, not %q as asked and not the unlisted pick", got, asked)
	}
	if err := os.RemoveAll(spath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spath, []byte(sciPick+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := scienceTurn(asked, turn); got != sciPick {
		t.Errorf("science, after the failed read cleared: went to %q, want the pick %q read back", got, sciPick)
	}

	// Desktop: the same, its own pick file.
	dpath := desktopPickedPath()
	if err := os.MkdirAll(dpath, 0o755); err != nil {
		t.Fatal(err)
	}
	if to, why := desktopMove(asked, turn, false, false); why != movedGoneFirst || to == asked {
		t.Fatalf("desktop, the failed read: went to %q by %q, want a fall by %s to a listed model, not %q as asked", to, why, movedGoneFirst, asked)
	}
	if err := os.RemoveAll(dpath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dpath, []byte(dskPick+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if to, why := desktopMove(asked, turn, false, false); to != dskPick || why != movedGone {
		t.Errorf("desktop, after the failed read cleared: went to %q by %q, want the pick %q read back by %s", to, why, dskPick, movedGone)
	}
}
