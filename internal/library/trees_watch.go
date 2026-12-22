package library

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/yetone/magpie/internal/filememo"
)

// treeWatchAgain is how long the worktrees watch looks again for the
// folders to watch: a project added since, whose repository wasn't
// watched yet, is watched then, and a look the watch lost is begun again
// — a change in between is found by keepProjectTrees's own tick either
// way.
const treeWatchAgain = 30 * time.Second

// watchProjectTrees is KeepLinked's watch of the projects' repositories:
// a worktree made or removed beside a project — git worktree add, remove
// or prune, claude --worktree — is heard at once and synced
// (keepProjectTrees), not at the next tick, however soon a session starts
// in the worktree (#6007). A look the watch can't keep (a folder moved or
// replaced) ends it, and a project's repository added since isn't watched
// yet: the watch looks again (treeWatchAgain), and keepProjectTrees's own
// tick looks meanwhile.
func watchProjectTrees(ctx context.Context) {
	for ctx.Err() == nil {
		dirs, wtDirs := treeWatchDirs()
		again := make(chan struct{}, 1)
		changed := func(dir string) {
			if treeSynced(dir, wtDirs, dirs) {
				// the folders to watch may have changed with it: a
				// repository's first worktrees folder arrived, or its
				// last went
				select {
				case again <- struct{}{}:
				default:
				}
			}
		}
		err := filememo.FollowDirs(ctx, changed, dirs...)
		if ctx.Err() != nil {
			return
		}
		if err != nil && len(dirs) > 0 {
			log.Printf("library: watching for a project's worktrees: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-again:
		case <-time.After(treeWatchAgain):
		}
	}
}

// treeSynced has one look of the watch (changed) sync the library the way
// the folder that changed means: an entry made or removed in a
// repository's worktrees folder is a worktree made or removed; a
// repository's .git says a worktree made only when its worktrees folder
// arrived (git makes worktrees/<name> there, and its other entries —
// index, refs — are git's own, none of the library's); a look the watch
// lost is looked for by a sync all the same. Whether it synced is whether
// the folders to watch may have changed with it.
func treeSynced(dir string, wtDirs, dirs []string) bool {
	if dir == "" || slices.Contains(wtDirs, dir) {
		keepProjectTrees()
		return true
	}
	wt := filepath.Join(dir, "worktrees")
	if !slices.Contains(dirs, wt) {
		if _, err := os.Stat(wt); err == nil {
			keepProjectTrees()
			return true
		}
	}
	return false
}

// treeWatchDirs are the folders to watch for a worktree made or removed
// beside the projects: each repository's .git — a first git worktree add
// makes its worktrees folder there — and its worktrees folder when there
// is one. Several projects of one repository watch it once. wtDirs are
// the worktrees folders among them.
func treeWatchDirs() (dirs, wtDirs []string) {
	mu.Lock()
	l, err := load()
	mu.Unlock()
	if err != nil {
		return nil, nil
	}
	seen := map[string]bool{}
	for _, p := range l.Projects {
		g, ok := gitOf(p.Dir)
		if !ok {
			continue
		}
		if !seen[g.Common] {
			seen[g.Common] = true
			dirs = append(dirs, g.Common)
		}
		wt := filepath.Join(g.Common, "worktrees")
		if seen[wt] {
			continue
		}
		if _, err := os.Stat(wt); err == nil {
			seen[wt] = true
			dirs = append(dirs, wt)
			wtDirs = append(wtDirs, wt)
		}
	}
	return dirs, wtDirs
}
