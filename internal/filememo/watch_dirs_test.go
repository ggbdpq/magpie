package filememo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// FollowDirs tells of another process's changes to the folders watched
// for their own entries: an entry made or removed there is said at once,
// with the folder it was in; a folder watched that went is said and the
// watch ends, for the caller to look again (#6007).
func TestFollowDirsTellsOfEntriesMadeAndRemoved(t *testing.T) {
	repo := t.TempDir()
	worktrees := filepath.Join(repo, "worktrees")
	os.MkdirAll(worktrees, 0o700)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	said := make(chan string, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := FollowDirs(ctx, func(dir string) { said <- dir }, repo, worktrees); err != nil {
			t.Errorf("the watch gave up: %v", err)
		}
	}()
	waitFor := func(what, want string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; {
			select {
			case dir := <-said:
				if dir == want {
					return
				}
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s was never said", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	// the watch begins at its own pace: an entry made again and again
	// until the first is heard — a change made before it watched is said
	// to nobody (#8062)
	heard := false
	for start := time.Now(); !heard && time.Since(start) < 10*time.Second; {
		os.RemoveAll(filepath.Join(worktrees, "probe"))
		os.MkdirAll(filepath.Join(worktrees, "probe"), 0o700)
		select {
		case dir := <-said:
			if dir != worktrees {
				t.Fatalf("an entry made in the worktrees said as %s", dir)
			}
			heard = true
		case <-time.After(200 * time.Millisecond):
		}
	}
	if !heard {
		t.Fatal("the watch never said an entry made in the worktrees")
	}
	os.RemoveAll(filepath.Join(worktrees, "probe"))
	waitFor("the entry removed from the worktrees", worktrees)
	os.MkdirAll(filepath.Join(repo, "staging"), 0o700)
	waitFor("an entry made in the repository", repo)
	// the worktrees folder itself went: said, and the watch ends
	os.RemoveAll(worktrees)
	waitFor("the worktrees folder watched going", worktrees)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the watch went on after the folder it watched went")
	}
}
