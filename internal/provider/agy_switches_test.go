package provider

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The record of agy's switches names the account a call at a time was
// made on (Q_in_Atl on X) only where it knows it: from a switch to the
// next one that found agy still on it. Before the first switch, between
// two that don't chain (agy was signed in by hand between them), around
// a line it can't read, and when the record can't be read at all, it
// names none.
func TestAgySignedInAt(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
	write := func(t *testing.T, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(agySwitchesPath()), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(agySwitchesPath(), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(t *testing.T) []AgySwitch {
		t.Helper()
		sw, err := AgySwitches()
		if err != nil {
			t.Fatal(err)
		}
		return sw
	}
	want := func(t *testing.T, sw []AgySwitch, cases map[int]string) {
		t.Helper()
		for h, w := range cases {
			if got := AgySignedInAt(sw, at(h).Add(30*time.Minute)); got != w {
				t.Errorf("at %d:30 agy was on %q, want %q", 8+h, got, w)
			}
		}
	}

	t.Run("none", func(t *testing.T) {
		ownHome(t)
		if sw, err := AgySwitches(); err != nil || sw != nil {
			t.Fatalf("no record reads as %+v, %v", sw, err)
		}
	})
	t.Run("noted", func(t *testing.T) {
		ownHome(t)
		for _, s := range []AgySwitch{{At: at(0), To: "a@x.com"}, {At: at(2), From: "a@x.com", To: "b@x.com"}, {At: at(4), From: "B@x.com", To: "a@x.com"}} {
			if err := noteAgySwitch(s); err != nil {
				t.Fatal(err)
			}
		}
		sw := read(t)
		if len(sw) != 3 {
			t.Fatalf("the record: %+v", sw)
		}
		want(t, sw, map[int]string{-1: "", 0: "a@x.com", 1: "a@x.com", 2: "b@x.com", 3: "b@x.com", 4: "a@x.com", 40: "a@x.com"})
		if got := AgySignedInAt(sw, at(2)); got != "b@x.com" {
			t.Errorf("at the switch itself agy was on %q, want the account it went to", got)
		}
	})
	t.Run("signed in by hand between", func(t *testing.T) {
		ownHome(t)
		write(t, `{"at":"2026-11-30T08:00:00Z","from":"a@x.com","to":"b@x.com"}
{"at":"2026-11-30T10:00:00Z","from":"c@x.com","to":"a@x.com"}
{"at":"2026-11-30T12:00:00Z","from":"a@x.com","to":"b@x.com"}
`)
		want(t, read(t), map[int]string{-1: "", 0: "", 1: "", 2: "a@x.com", 3: "a@x.com", 4: "b@x.com"})
	})
	t.Run("a line cut short", func(t *testing.T) {
		ownHome(t)
		write(t, `{"at":"2026-11-30T08:00:00Z","from":"a@x.com","to":"b@x.com"}
{"at":"2026-11-30T10:00:00Z","fr
{"at":"2026-11-30T12:00:00Z","from":"b@x.com","to":"a@x.com"}
{"at":"2026-11-30T14:00:00Z","from":"a@x.com","to":"b@x.com"}
{"at":"2026-11-30T16:00`)
		sw := read(t)
		// the switch the cut line was is unknown, so from the one before it
		// to the one after; and the last, whose line was cut as it was
		// written, may have moved agy on
		want(t, sw, map[int]string{0: "", 2: "", 4: "a@x.com", 6: "", 8: "", 400: ""})
		// the next switch starts on a line of its own
		if err := noteAgySwitch(AgySwitch{At: at(10), From: "c@x.com", To: "a@x.com"}); err != nil {
			t.Fatal(err)
		}
		sw = read(t)
		want(t, sw, map[int]string{4: "a@x.com", 6: "", 8: "", 10: "a@x.com"})
	})
	t.Run("unreadable", func(t *testing.T) {
		ownHome(t)
		// a folder where the record goes: a read that fails is no record
		// to name a call by, not an empty one
		if err := os.MkdirAll(agySwitchesPath(), 0o700); err != nil {
			t.Fatal(err)
		}
		if sw, err := AgySwitches(); err == nil {
			t.Fatalf("an unreadable record reads as %+v", sw)
		}
	})
}

// ownHome is a home of the test's own, magpie's folder in it.
func ownHome(t *testing.T) {
	t.Helper()
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
}

// A fresh reading for the Accounts page can find agy on another
// account after the last switch (#9536). It doesn't say when agy left
// the old one. Usage reads the record alone, even after a restart.
func TestAgySignedInAfterOutsideSignIn(t *testing.T) {
	w := agyWorld(t, true)
	now := time.Now().UTC()
	for _, s := range []AgySwitch{
		{At: now.Add(-3 * time.Hour), To: "a@x.com"},
		{At: now.Add(-time.Hour), From: "a@x.com", To: "old@x.com"},
	} {
		if err := noteAgySwitch(s); err != nil {
			t.Fatal(err)
		}
	}
	check := func(gap, after string, n int) {
		t.Helper()
		sw, err := AgySwitches()
		if err != nil {
			t.Fatal(err)
		}
		for at, want := range map[time.Time]string{
			now.Add(-2 * time.Hour): "a@x.com",
			now.Add(-time.Minute):   gap,
			time.Now():              after,
		} {
			if got := AgySignedInAt(sw, at); got != want {
				t.Errorf("agy at %v: %q, want %q", at, got, want)
			}
		}
		if len(sw) != n {
			t.Errorf("got %d records, want %d: %+v", len(sw), n, sw)
		}
	}
	w.kr.value = agyValue("OLD@x.com", "ro", "acc-o", now.Add(time.Hour))
	MarkAgyOn(nil)
	check("old@x.com", "old@x.com", 2)

	w.kr.readErr = os.ErrPermission
	forgetAgyOn()
	if s := MarkAgyOn(nil); s.Unread == "" {
		t.Fatal("no error for an unreadable sign-in")
	}
	check("", "", 3)
	forgetAgyOn()
	check("old@x.com", "old@x.com", 2) // the failed read recorded no switch
	w.kr.readErr = nil

	w.kr.value = agyValue("new@x.com", "rn", "acc-n", now.Add(time.Hour))
	if s := MarkAgyOn(nil); s.On != "new@x.com" {
		t.Fatalf("agy on %+v", s)
	}
	check("", "new@x.com", 3)
	forgetAgyOn()
	MarkAgyOn(nil) // another fresh look must not move the boundary
	forgetAgyOn()
	check("", "new@x.com", 3)
	if len(w.kr.writes) != 0 || w.google.Load() != 0 || !AgySwitchedAt().IsZero() {
		t.Fatal("observing the sign-in changed it or counted as a switch")
	}
}

// A switch recorded by another process while the keyring read is out
// is newer evidence than that read.
func TestAgySwitchDuringReading(t *testing.T) {
	w := agyWorld(t, true)
	old := agyKeyringHere
	t.Cleanup(func() { agyKeyringHere = old })
	agyKeyringHere = func() (agyKeyring, error) {
		if err := noteAgySwitch(AgySwitch{At: time.Now().UTC(), From: "a@x.com", To: "b@x.com"}); err != nil {
			t.Fatal(err)
		}
		return w.kr, nil // still answers a
	}
	MarkAgyOn(nil)
	sw, err := AgySwitches()
	if err != nil || AgySignedInAt(sw, time.Now()) != "b@x.com" {
		t.Fatalf("a slow reading hid the switch to b: %+v, %v", sw, err)
	}
}

// The newer poll confirmed the recorded account, so no line on disk
// alone tells that the older poll's answer is stale.
func TestAgyReadingOvertakenByAnother(t *testing.T) {
	agyWorld(t, true)
	if err := noteAgySwitch(AgySwitch{At: time.Now().Add(-time.Hour), To: "a@x.com"}); err != nil {
		t.Fatal(err)
	}
	old := agyKeyringHere
	agyKeyringHere = func() (agyKeyring, error) {
		agyKeyringHere = old
		if s := MarkAgyOn(nil); s.On != "a@x.com" {
			t.Fatalf("second reading: %+v", s)
		}
		return &agyFakeKeyring{value: agyValue("b@x.com", "rb", "acc-b", time.Now().Add(time.Hour))}, nil
	}
	MarkAgyOn(nil)
	if s := MarkAgyOn(nil); s.On != "a@x.com" {
		t.Errorf("the next poll kept the older reading: %+v", s)
	}
	sw, err := AgySwitches()
	if err != nil || len(sw) != 1 || AgySignedInAt(sw, time.Now()) != "a@x.com" {
		t.Fatalf("the first reading arrived last: %+v, %v", sw, err)
	}
}
