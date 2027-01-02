package provider

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

// An edit made on another computer and one made here change different
// parts of the same file. Neither may replace the other's generation.
func TestMirrorChoicesAndAccountCap(t *testing.T) {
	for _, order := range []string{"cap then mirror", "mirror then cap", "cap held", "mirror held"} {
		t.Run(order, func(t *testing.T) {
			providersLockHome(t)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Error(err)
				}
			}
			check(Save(Provider{ID: "local", Name: "Local", Chat: "http://localhost:11434/v1", Key: "test"}))
			check(SetAutoGroupSkip([]string{"local"}))
			check(SetAccountCap("codex", "new@example.com", 51.2))
			check(SetWindowCap("codex", "me@example.com", "weekly", 43.5))
			c := AutoGroupChoices{Off: true, OfOne: true, Skip: []string{"remote", "", "remote"}}
			mirror := func() { check(MirrorAutoGroupChoices(c)) }
			cap := func() { check(SetAccountCap("codex", "me@example.com", 70.3)) }
			switch order {
			case "cap then mirror":
				cap()
				mirror()
			case "mirror then cap":
				mirror()
				cap()
			case "cap held":
				interleave(t, cap, mirror)
			case "mirror held":
				interleave(t, mirror, cap)
			}
			got, err := StoredAutoGroupChoices()
			check(err)
			if !got.Off || !got.OfOne || !slices.Equal(got.Skip, []string{"remote", "local"}) {
				t.Errorf("mirrored choices: %+v", got)
			}
			want := func(ref, window string, v float64) {
				t.Helper()
				if s, _ := AccountCapsOf("codex", ref).Of(window); s != v {
					t.Errorf("%s %s: got %v, want %v", ref, window, s, v)
				}
			}
			want("me@example.com", "5 hours", 70.3)
			want("new@example.com", "5 hours", 51.2)
			want("me@example.com", "weekly", 43.5)
			before, err := os.Stat(Path())
			if err != nil {
				t.Fatal(err)
			}
			mirror()
			after, err := os.Stat(Path())
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
				t.Error("unchanged choices rewrote providers.json")
			}
			check(SetAccountCap("codex", "me@example.com", 0))
			want("me@example.com", "5 hours", 0)
			want("me@example.com", "weekly", 43.5)
		})
	}
}
func TestMirrorChoicesPreservesUnreadable(t *testing.T) {
	providerFileHome(t)
	bad := []byte("{broken")
	writeProviderFile(t, string(bad))
	if err := MirrorAutoGroupChoices(AutoGroupChoices{Off: true}); err == nil {
		t.Fatal("accepted an unreadable file")
	}
	if b, err := os.ReadFile(Path()); err != nil || !bytes.Equal(b, bad) {
		t.Errorf("changed unreadable file: %v", err)
	}
}
func TestProviderOldEditor(t *testing.T) {
	for _, action := range []string{"edited", "removed"} {
		t.Run(action, func(t *testing.T) {
			providerFileHome(t)
			if err := Save(Provider{ID: "example", Name: "First", Chat: "https://example.com/v1", Key: "test"}); err != nil {
				t.Fatal(err)
			}
			old, err := Find("example")
			if err != nil {
				t.Fatal(err)
			}
			if action == "edited" {
				newer, err := Find("example")
				if err != nil {
					t.Fatal(err)
				}
				newer.Name = "New name"
				if err := Save(*newer); err != nil {
					t.Fatal(err)
				}
			} else if err := Delete("example"); err != nil {
				t.Fatal(err)
			}
			old.Unlisted = true
			err = Save(*old)
			f, readErr := read()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if action == "removed" {
				if err == nil || len(f.Providers) != 0 {
					t.Errorf("old save after removal: err=%v records=%d", err, len(f.Providers))
				}
			} else if len(f.Providers) != 1 || f.Providers[0].Name != "New name" || (err == nil && !f.Providers[0].Unlisted) {
				t.Errorf("old save lost an edit: %v", err)
			}
		})
	}
}
