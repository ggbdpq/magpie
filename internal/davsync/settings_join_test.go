package davsync

import (
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// serverSettings is the server bundle's settings, or the zero one when it
// carries none, so a test's assertions read it without a nil deref.
func serverSettings(t *testing.T, fake *fakeDAV) settings.Settings {
	t.Helper()
	var s settings.Settings
	if b := serverBundle(t, fake).Settings; b != nil {
		s = *b
	}
	return s
}

// Two computers on one sync each change a different setting: the settings
// part changed on both sides is joined key by key against the server's
// file as the last sync left it, so one computer's switch stands while
// the other's setting comes in (#8844). Taken whole, the newer side's
// settings.json went over the older's, and a switch the newer side never
// touched — noAutoUpdate, left out of its file as a false default is —
// was lost with the rest.
func TestSyncSettingsChangedOnBothSidesJoin(t *testing.T) {
	fake, cfg := scopeServer(t)

	// a puts up the baseline both computers start from
	a := newComputer(t)
	a.use(t)
	if err := settings.Save(settings.Settings{Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	Configure(cfg)
	syncOK(t)

	b := newComputer(t)
	b.use(t)
	Configure(cfg)
	syncOK(t)

	// a turns automatic updates off alone: its upload carries the switch
	a.use(t)
	if err := settings.Save(settings.Settings{Theme: "dark", NoAutoUpdate: true}); err != nil {
		t.Fatal(err)
	}
	syncOK(t)

	// b changes its theme and syncs: a's switch must stand beside it
	b.use(t)
	if err := settings.Save(settings.Settings{Theme: "light"}); err != nil {
		t.Fatal(err)
	}
	syncOK(t)
	if s := settings.Load(); !s.NoAutoUpdate || s.Theme != "light" {
		t.Fatalf("b after its sync: noAutoUpdate=%t theme=%q, want true and light", s.NoAutoUpdate, s.Theme)
	}

	// a syncs again: b's theme comes in, a's switch stays
	a.use(t)
	syncOK(t)
	if s := settings.Load(); !s.NoAutoUpdate || s.Theme != "light" {
		t.Fatalf("a after b's sync: noAutoUpdate=%t theme=%q, want true and light", s.NoAutoUpdate, s.Theme)
	}
	if s := serverSettings(t, fake); !s.NoAutoUpdate || s.Theme != "light" {
		t.Fatalf("server: noAutoUpdate=%t theme=%q, want true and light", s.NoAutoUpdate, s.Theme)
	}

	// b changes its theme again while a turns the switch back off: the
	// explicit return to the default goes to b as the deletion it is,
	// beside b's theme
	b.use(t)
	if err := settings.Save(settings.Settings{Theme: "dark", NoAutoUpdate: true}); err != nil {
		t.Fatal(err)
	}
	a.use(t)
	if err := settings.Save(settings.Settings{Theme: "light"}); err != nil {
		t.Fatal(err)
	}
	syncOK(t)
	b.use(t)
	syncOK(t)
	if s := settings.Load(); s.NoAutoUpdate || s.Theme != "dark" {
		t.Fatalf("b after a's restore: noAutoUpdate=%t theme=%q, want false and dark", s.NoAutoUpdate, s.Theme)
	}
	if s := serverSettings(t, fake); s.NoAutoUpdate || s.Theme != "dark" {
		t.Fatalf("server after a's restore: noAutoUpdate=%t theme=%q, want false and dark", s.NoAutoUpdate, s.Theme)
	}

	// both change the theme: the one changed later stays, as the whole
	// part always went to the newer side
	a.use(t)
	if err := settings.Save(settings.Settings{Theme: "system", NoAutoUpdate: true}); err != nil {
		t.Fatal(err)
	}
	syncOK(t)
	b.use(t)
	if err := settings.Save(settings.Settings{Theme: "light", NoAutoUpdate: true}); err != nil {
		t.Fatal(err)
	}
	syncOK(t)
	if s := settings.Load(); !s.NoAutoUpdate || s.Theme != "light" {
		t.Fatalf("b after both changed the theme: noAutoUpdate=%t theme=%q, want true and light", s.NoAutoUpdate, s.Theme)
	}
	a.use(t)
	syncOK(t)
	if s := settings.Load(); !s.NoAutoUpdate || s.Theme != "light" {
		t.Fatalf("a after b's later theme: noAutoUpdate=%t theme=%q, want true and light", s.NoAutoUpdate, s.Theme)
	}
}

// A computer that syncs without its keys never sends its credentials
// (backup.Collect): joined key by key, the keyed side's stand, as take
// keeps the server's for an upload sent without keys.
func TestSyncSettingsJoinKeepsTheKeyedSidesCredentials(t *testing.T) {
	fake, cfg := scopeServer(t)

	a := newComputer(t)
	a.use(t)
	if err := settings.Save(settings.Settings{Theme: "dark", GitHubToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	Configure(cfg)
	syncOK(t)

	keyless := cfg
	keyless.Keys = false
	b := newComputer(t)
	b.use(t)
	Configure(keyless)
	syncOK(t)

	// b changes its theme alone: the upload carries a's token, as take
	// keeps the server's for an upload sent without keys
	b.use(t)
	if err := settings.Save(settings.Settings{Theme: "light"}); err != nil {
		t.Fatal(err)
	}
	syncOK(t)

	// a changes another setting: joined against the server's file, b's
	// theme comes in and a's token stays
	a.use(t)
	if err := settings.Save(settings.Settings{Theme: "dark", GitHubToken: "tok", Lang: "zh"}); err != nil {
		t.Fatal(err)
	}
	syncOK(t)
	if s := settings.Load(); s.GitHubToken != "tok" || s.Lang != "zh" || s.Theme != "light" {
		t.Fatalf("a after the join: token=%q lang=%q theme=%q, want tok, zh and light", s.GitHubToken, s.Lang, s.Theme)
	}
	if s := serverSettings(t, fake); s.GitHubToken != "tok" || s.Theme != "light" {
		t.Fatalf("server after the join: token=%q theme=%q, want tok and light", s.GitHubToken, s.Theme)
	}
}
