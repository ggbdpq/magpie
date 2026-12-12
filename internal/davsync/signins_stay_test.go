package davsync

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// The stay and local lists of sign-ins travel with a sync's snapshot
// (LingYingNX #9862): the computer that receives it learns which
// providers are signed in where the sign-ins came from — a rotating one
// on the machine that signed in, one taken from the vendor's app —
// instead of the accounts looking lost there. A later sign-in to a
// rotating plugin alone must still go up: a snapshot's records don't
// change, so the sign-ins part counts the lists as its change. The
// rotating sign-ins themselves never travel, and a computer joining
// carries the lists on for the next one.
func TestSyncSignInsCarryStayAndLocal(t *testing.T) {
	fake := &fakeDAV{files: map[string][]byte{}, etags: map[string]string{}, dirs: map[string]bool{"/dav": true}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	cfg := Config{URL: srv.URL + "/dav/", User: "me", Password: "pw", Passphrase: "correct horse", SignIns: true}
	now := func(t *testing.T) {
		t.Helper()
		if err := Now(context.Background()); err != nil {
			t.Fatal(err)
		}
		if v := Status(); v.Error != "" {
			t.Fatal(v.Error)
		}
	}
	logins := func(t *testing.T, rows ...string) {
		t.Helper()
		if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(settings.Dir(), "logins.json"), []byte("["+strings.Join(rows, ",")+"]"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gemini := func(user, token string, exp int) string {
		b, _ := json.Marshal(map[string]any{"agent": "gemini", "user": user,
			"auth": map[string]any{"access_token": token, "refresh_token": "r-" + token, "expiry_date": exp}})
		return string(b)
	}
	pluginAuth := func(t *testing.T, key, raw string) {
		t.Helper()
		if err := plugin.EditAuth(func(m map[string]json.RawMessage) (bool, error) {
			if raw == "" {
				delete(m, key)
			} else {
				m[key] = json.RawMessage(raw)
			}
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	here := func(t *testing.T) string {
		t.Helper()
		var all strings.Builder
		for _, p := range []string{filepath.Join(settings.Dir(), "logins.json"), plugin.AuthPath()} {
			b, _ := os.ReadFile(p)
			all.Write(b)
		}
		return all.String()
	}
	// snapshot opens the file on the server, as the report did: the lists
	// are read from the decrypted snapshot, never from this computer.
	snapshot := func(t *testing.T) backup.Bundle {
		t.Helper()
		fake.mu.Lock()
		data := fake.files["/dav/magpie/magpie.magpie-backup"]
		fake.mu.Unlock()
		b, err := backup.Open(data, "correct horse")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	wantStay := func(t *testing.T, b backup.Bundle, ids ...string) {
		t.Helper()
		if b.SignIns == nil {
			t.Fatal("the snapshot on the server holds no sign-ins at all")
		}
		for _, id := range ids {
			if b.SignIns.Stay[id] == "" {
				t.Fatalf("the snapshot on the server doesn't name %q in stay, so the computer that receives it never learns it must be signed in there (#9862): stay=%v local=%v", id, b.SignIns.Stay, b.SignIns.Local)
			}
		}
	}
	wantLocal := func(t *testing.T, b backup.Bundle, ids ...string) {
		t.Helper()
		if b.SignIns == nil {
			t.Fatal("the snapshot on the server holds no sign-ins at all")
		}
		for _, id := range ids {
			if b.SignIns.Local[id] == "" {
				t.Fatalf("the snapshot on the server doesn't name %q in local, so the computer that receives it never learns it signs in from the vendor's app elsewhere (#9862): stay=%v local=%v", id, b.SignIns.Local, b.SignIns.Stay)
			}
		}
	}

	// a syncs what it carries; nothing rotates yet, so the lists are empty
	a, b := newComputer(t), newComputer(t)
	a.use(t)
	logins(t, gemini("a@x.com", "gem-a-1", 2000))
	pluginAuth(t, "zed", `{"type":"api","key":"zed-key"}`)
	if err := Configure(cfg); err != nil {
		t.Fatal(err)
	}
	now(t)

	// a signs in to a rotating plugin (MiniMax Code, whose refresh token
	// the vendor spends once) and takes one from the vendor's app
	// (CodeArts): both are named in the snapshot, their tokens are not
	pluginAuth(t, "minimax-code", `{"type":"oauth","access":"mmx-1","refresh":"mmx-r1","expires":3000,"accountId":"m@x.com"}`)
	pluginAuth(t, "codearts", `{"type":"oauth","access":"{\"source\":\"codearts-agent-ide\",\"account\":\"ca\"}","refresh":"car-1","expires":3000,"accountId":"ca@x.com"}`)
	now(t)
	sb := snapshot(t)
	wantStay(t, sb, "minimax-code")
	wantLocal(t, sb, "codearts")
	if sb.SignIns.Plugins["minimax-code"] != nil || sb.SignIns.Plugins["codearts"] != nil {
		t.Fatalf("a rotating sign-in went up: the second computer becomes the token's second owner (#5583): %v", sb.SignIns.Plugins)
	}

	// b joins: it is signed in to what a carries, never to what stays on
	// a, and the lists it received go on up for the next computer
	b.use(t)
	logins(t, gemini("b@x.com", "gem-b-1", 5000))
	if err := Configure(cfg); err != nil {
		t.Fatal(err)
	}
	now(t)
	if h := here(t); !strings.Contains(h, "gem-a-1") || !strings.Contains(h, "zed-key") {
		t.Fatalf("b didn't get the sign-ins a carries:\n%s", h)
	}
	if h := here(t); strings.Contains(h, "mmx-1") || strings.Contains(h, "mmx-r1") || strings.Contains(h, "ca@x.com") {
		t.Fatalf("b was signed in to a sign-in that stays on a:\n%s", h)
	}
	sb = snapshot(t)
	wantStay(t, sb, "minimax-code")
	wantLocal(t, sb, "codearts")
}
