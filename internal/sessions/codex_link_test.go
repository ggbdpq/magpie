package sessions

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// linkFolder makes path a link to the folder target: on Windows a junction,
// which is what the Codex CLI itself makes of ~/.codex/sessions when .codex
// is kept on another drive, and a symlink elsewhere.
func linkFolder(t *testing.T, target, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
			t.Skipf("mklink /J: %v %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlink: %v", err)
	}
}

// A Codex folder whose sessions folder is a link is read all the same, and
// each rollout is still named under the Codex folder itself: the Codex CLI
// makes ~/.codex/sessions a junction to the drive .codex is kept on, and the
// sessions behind it were not listed at all (#2233). The folder is the one
// whose config.toml and state databases are read back out of a rollout's
// path, which the link's own target doesn't hold.
func TestCodexRolloutsBehindALink(t *testing.T) {
	_, codex := setup(t)
	before := codexFiles()
	if len(before) == 0 {
		t.Fatal("the fixture has no rollouts")
	}
	listed := ListAgent("codex")
	if len(listed) == 0 {
		t.Fatal("the fixture has no Codex session")
	}
	if err := os.WriteFile(filepath.Join(codex, "config.toml"), []byte("model_provider = \"magpie\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	live := filepath.Join(codex, "sessions")
	elsewhere := filepath.Join(t.TempDir(), "sessions")
	if err := os.Rename(live, elsewhere); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, elsewhere, live)

	after := codexFiles()
	want := map[string]int64{}
	for _, f := range before {
		want[f.key] = f.size
	}
	got := map[string]int64{}
	for _, f := range after {
		got[f.key] = f.size
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rollouts behind a link: %v, want %v", got, want)
	}
	if got := len(ListAgent("codex")); got != len(listed) {
		t.Fatalf("Codex sessions behind a link: %d, want %d", got, len(listed))
	}
	if home := codexHomeOf(after[0].path); home != codex {
		t.Fatalf("a rollout behind a link reads as %s, want %s", home, codex)
	}
	for _, m := range ListAgent("codex") {
		if m.UsesProvider != "magpie" {
			t.Fatalf("session %s uses %q, want magpie", m.ID, m.UsesProvider)
		}
	}
}

// #11893 (xiaozhu1337): different accounts can share either rollout
// folder, or both. List a shared folder once under the primary home,
// not once per account, and keep independent files even of the same name.
func TestCodexSharedRolloutRoots(t *testing.T) {
	main := setupCalls(t).codex
	other := func(name string) string {
		dir := filepath.Join(filepath.Dir(main), "home", ".codex-"+name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	work, personal, both := other("work"), other("personal"), other("both")
	var want []string
	for i, tc := range []struct{ folder, shared, independent string }{
		{"sessions", work, personal},
		{"archived_sessions", personal, work},
	} {
		root := filepath.Join(main, tc.folder)
		name := testRolloutName(i)
		first := filepath.Join(root, name)
		own := filepath.Join(tc.independent, tc.folder, name)
		writeLines(t, first, "first")
		writeLines(t, own, "different")
		want = append(want, first, own)
		linkFolder(t, root, filepath.Join(tc.shared, tc.folder))
		linkFolder(t, root, filepath.Join(both, tc.folder))
	}
	if homes := CodexDirs(); len(homes) != 4 || homes[0] != main {
		t.Fatalf("homes: %v", homes)
	}
	slices.Sort(want)
	if got := ccFilePaths(listCodexFiles()); !slices.Equal(got, want) {
		t.Errorf("listed %d paths, want four independent rollouts: %v", len(got), got)
	}
	for _, folder := range []string{"sessions", "archived_sessions"} {
		if _, ok := rolloutsListed.Load(filepath.Join(both, folder)); ok {
			t.Errorf("listed the shared %s folder again", folder)
		}
	}
}

// The shared rollout has one call source, also after an append and
// a restart, with the original path for the account and its cache.
func TestCodexSharedRolloutAppend(t *testing.T) {
	main := setupCalls(t).codex
	path := filepath.Join(main, "sessions", "2026", "09", "20", "rollout-2026-09-20T10-00-00-0190aaaa-1111-7222-8333-444455556666.jsonl")
	writeLines(t, path, longRollout(0, 3)...)
	other := filepath.Join(filepath.Dir(main), "home", ".codex-work")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, filepath.Join(main, "sessions"), filepath.Join(other, "sessions"))
	check := func(n int) {
		t.Helper()
		var paths []string
		for _, s := range CallSources() {
			if s.Agent == "codex" {
				paths = append(paths, s.Path)
				if calls := ReadCallSource(s); len(calls) != n {
					t.Fatalf("%d calls, want %d", len(calls), n)
				}
			}
		}
		if !slices.Equal(paths, []string{path}) {
			t.Fatalf("got %d call sources, want the primary path only: %v", len(paths), paths)
		}
	}
	check(3)
	Reset()
	appendText(t, path, strings.Join(longRollout(3, 4), "\n")+"\n")
	check(4)
}

// The same holds for the other agents whose sessions are walked from one
// root: WorkBuddy's (and CodeBuddy Code's) projects folder, each session
// named under the agent's own folder.
func TestBuddyProjectsBehindALink(t *testing.T) {
	setupAgents(t)
	before := workbuddyFiles()
	if len(before) == 0 {
		t.Fatal("the fixture has no WorkBuddy session")
	}
	live := filepath.Join(WorkBuddyDir(), "projects")
	elsewhere := filepath.Join(t.TempDir(), "projects")
	if err := os.Rename(live, elsewhere); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, elsewhere, live)
	after := workbuddyFiles()
	if len(after) != len(before) {
		t.Fatalf("WorkBuddy sessions behind a link: %d, want %d", len(after), len(before))
	}
	for _, f := range after {
		if !strings.HasPrefix(f.path, live+string(filepath.Separator)) {
			t.Fatalf("a WorkBuddy session behind a link is named %s, want it under %s", f.path, live)
		}
	}
}
