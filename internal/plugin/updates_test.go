package plugin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

// installedAt fakes the package installed at version v.
func installedAt(t *testing.T, pkg, v string) {
	t.Helper()
	dir := Target(pkg)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]string{"name": pkg, "version": v})
	if err := os.WriteFile(filepath.Join(dir, "package.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The community's plugins update by themselves; anyone else's, or one
// pinned to a version, waits for the reader, and waits no more once
// updated; one switched off is left alone.
func TestCheckUpdates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	const (
		ours   = "@magpie-community/opencode-zed-auth"
		pinned = "@magpie-community/opencode-kiro-auth"
		theirs = "opencode-gemini-auth"
		off    = "@magpie-community/opencode-qoder-auth"
		fresh  = "@magpie-community/opencode-grok-auth"
	)
	if err := save(List{Plugins: []Entry{{Spec: ours + "@latest"}, {Spec: pinned + "@0.1.2"}, {Spec: theirs + "@latest"}, {Spec: off + "@latest", Off: true}, {Spec: fresh}}}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{ours, pinned, theirs, off} {
		installedAt(t, p, "0.1.2")
	}
	installedAt(t, fresh, "0.2.0")
	latest := map[string]string{ours: "0.1.4", pinned: "0.1.4", theirs: "1.0.0", off: "0.1.4", fresh: "0.2.0"}
	var installed []string
	was, wasInstall := latestOf, installNewest
	t.Cleanup(func() { latestOf, installNewest = was, wasInstall })
	latestOf = func(context.Context, []string) map[string]NPM { return versionsOnly(latest) }
	installNewest = func(_ context.Context, pkg, _ string) error {
		installed = append(installed, pkg)
		installedAt(t, pkg, latest[pkg])
		return nil
	}

	u, err := CheckUpdates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(installed, ",") != ours {
		t.Fatalf("installed %v, want only %s", installed, ours)
	}
	if Installed(ours+"@latest") != "0.1.4" || len(u.Updated) != 1 || u.Updated[0].From != "0.1.2" || u.Updated[0].To != "0.1.4" {
		t.Fatalf("Updated = %+v", u.Updated)
	}
	p := PendingUpdates()
	var waiting []string
	for _, w := range p.Waiting {
		waiting = append(waiting, w.Package+"@"+w.Latest)
	}
	if strings.Join(waiting, ",") != pinned+"@0.1.4,"+theirs+"@1.0.0" {
		t.Fatalf("Waiting = %v", waiting)
	}
	if x, ok := LastUpdated(ours, time.Now().Add(-time.Hour)); !ok || x.To != "0.1.4" {
		t.Fatalf("LastUpdated = %+v, %v", x, ok)
	}
	if _, ok := LastUpdated(ours, time.Now().Add(time.Hour)); ok {
		t.Fatal("an update older than asked for was told")
	}

	// the reader updates theirs: it waits no more, before magpie looks again
	installedAt(t, theirs, "1.0.0")
	if p := PendingUpdates(); len(p.Waiting) != 1 || p.Waiting[0].Package != pinned {
		t.Fatalf("after updating %s, Waiting = %+v", theirs, p.Waiting)
	}
	// looking again updates nothing more, and keeps what it updated
	installed = nil
	if u, err := CheckUpdates(context.Background()); err != nil || len(installed) != 0 || len(u.Updated) != 1 {
		t.Fatalf("looking again: installed %v, %+v, %v", installed, u, err)
	}
}

func TestPinned(t *testing.T) {
	for spec, want := range map[string]bool{
		"@magpie-community/opencode-zed-auth":          false,
		"@magpie-community/opencode-zed-auth@latest":   false,
		"@magpie-community/opencode-zed-auth@0.1.2":    true,
		"@magpie-community/opencode-zed-auth@^0.1.0":   true,
		"opencode-gemini-auth@next":                    true,
		"opencode-gemini-auth":                         false,
		filepath.Join(os.TempDir(), "plugin/index.js"): false,
	} {
		if Pinned(spec) != want {
			t.Errorf("Pinned(%q) = %v, want %v", spec, !want, want)
		}
	}
}

// A reply streaming through a plugin when the plugins are loaded again
// (one updated) goes on to its end, while the next request goes to the
// host started anew.
func TestRestartFinishesTheReply(t *testing.T) {
	sandbox(t)
	release := make(chan struct{})
	srv := testenv.FakeVendor(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		if r.URL.Query().Get("slow") != "" {
			<-release
		}
		io.WriteString(w, "data: last\n\n")
	}))
	defer srv.Close()
	// deferred after srv.Close, so it runs first: Close waits for the
	// slow reply's handler, which a failed check would leave held (#1808)
	let := sync.OnceFunc(func() { close(release) })
	defer let()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("testdata/fake/index.js")
	if _, err := Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := APIKey(ctx, "fakeco", 0, nil, "k1", NewAccount); err != nil {
		t.Fatal(err)
	}
	fetch := func(q string) (*http.Response, error) {
		return Fetch(ctx, FetchRequest{Provider: "fakeco", Model: "fake-1", NPM: "@ai-sdk/openai-compatible",
			URL: srv.URL + "/v1/chat/completions" + q, Method: "POST", Body: []byte(`{}`)})
	}
	res, err := fetch("?slow=1")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	before := generation.Load()
	Restart()
	// the host the reply streams through is still answering it
	time.Sleep(3 * time.Second)
	next, err := fetch("")
	if err != nil {
		t.Fatalf("a request after the restart: %v", err)
	}
	b, _ := io.ReadAll(next.Body)
	next.Body.Close()
	if generation.Load() == before || !strings.Contains(string(b), "last") {
		t.Fatalf("after the restart: a new host %v, %q", generation.Load() != before, b)
	}
	let()
	b, err = io.ReadAll(res.Body)
	if err != nil || !strings.Contains(string(b), "data: last") {
		t.Fatalf("the reply streaming through the restart: %q, %v", b, err)
	}
}

// #11336: an unrelated plugin's quota read between two bun adds must
// not start a host for the half-updated set.
func TestCheckUpdatesReloadsOnce(t *testing.T) {
	actionSandbox(t, false)
	ctx := ctxMinute(t)
	const first, second = "@magpie-community/one", "@magpie-community/second"
	l := Load()
	for _, pkg := range []string{first, second} {
		l.Plugins = append(l.Plugins, Entry{Spec: pkg + "@latest"})
		installedAt(t, pkg, "1.0.0")
		if err := os.WriteFile(filepath.Join(Target(pkg), "index.js"), []byte("export const Stub = async () => ({})"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := save(l); err != nil {
		t.Fatal(err)
	}
	Restart()
	quota := func() int64 {
		t.Helper()
		if u, err := AccountUsage(ctx, "fakeco", ""); err != nil || u.Plan != "Fake Pro" {
			t.Fatalf("quota: %q, %v", u.Plan, err)
		}
		return generation.Load()
	}
	start := quota()
	was, wasInstall, fetched := latestOf, installNewest, fetchedAt.Swap(0)
	t.Cleanup(func() {
		latestOf, installNewest = was, wasInstall
		fetchedAt.Store(fetched)
	})
	latestOf = func(context.Context, []string) map[string]NPM {
		return versionsOnly(map[string]string{first: "1.1.0", second: "1.1.0"})
	}
	installNewest = func(_ context.Context, pkg, version string) error {
		installedAt(t, pkg, version)
		if err := os.WriteFile(filepath.Join(Dir(), "bun.lock"), []byte(pkg+"@"+version), 0o644); err != nil {
			return err
		}
		if got := quota(); got != start {
			t.Errorf("host restarted during %s: generation %d, want %d", pkg, got, start)
		}
		return nil
	}
	if u, err := CheckUpdates(ctx); err != nil || len(u.Updated) != 2 {
		t.Fatalf("updates: %+v, %v", u.Updated, err)
	}
	if got := quota(); got != start+1 {
		t.Fatalf("after both updates: generation %d, want %d", got, start+1)
	}
}

// A partial bun write is still a change if the update fails. An edit
// to plugins.json beside it doesn't wait for the batch in either case.
func TestCheckUpdatesKeepsOtherChanges(t *testing.T) {
	_, write := keepSandbox(t)
	const pkg = "@magpie-community/one"
	write(`{"plugins":[{"spec":"@magpie-community/one@latest"}]}`)
	installedAt(t, pkg, "1.0.0")
	seeList(true)
	was, wasInstall := latestOf, installNewest
	t.Cleanup(func() { latestOf, installNewest = was, wasInstall })
	latestOf = func(context.Context, []string) map[string]NPM {
		return versionsOnly(map[string]string{pkg: "1.1.0"})
	}
	installNewest = func(context.Context, string, string) error {
		write(`{"plugins":[{"spec":"@magpie-community/one@latest","options":{"x":1}}]}`)
		if !checkList() || !hostStale.Swap(false) {
			t.Error("plugins.json change not noticed during an install")
		}
		if err := os.WriteFile(filepath.Join(Dir(), "package.json"), []byte("{}"), 0o644); err != nil {
			return err
		}
		if checkList() {
			t.Error("reloading before bun finished")
		}
		return context.Canceled
	}
	if u, err := CheckUpdates(ctxMinute(t)); err != context.Canceled || len(u.Updated) != 0 || len(u.Waiting) != 1 {
		t.Fatalf("cancelled update: %+v, %v", u, err)
	}
	checkList()
	if !hostStale.Load() {
		t.Fatal("bun's change was lost on cancellation")
	}
}
