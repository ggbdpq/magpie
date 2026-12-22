package library

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// mkWorktree makes a worktree the way git worktree add does — the top
// folder, its .git naming its own folder under the repository's
// worktrees, and that folder's gitdir and commondir — with nothing of
// magpie's: no session and no call of magpie's makes it.
func mkWorktree(t *testing.T, proj, name string) string {
	t.Helper()
	wt := filepath.Join(filepath.Dir(proj), name)
	own := filepath.Join(proj, ".git", "worktrees", name)
	write(t, filepath.Join(wt, ".git"), "gitdir: "+own+"\n")
	write(t, filepath.Join(own, "gitdir"), filepath.Join(wt, ".git")+"\n")
	write(t, filepath.Join(own, "commondir"), "../..\n")
	return wt
}

// overrides reads the skillOverrides of a project's settings.local.json,
// none when there is no file yet.
func overrides(t *testing.T, f string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	o, _ := m["skillOverrides"].(map[string]any)
	return o
}

// A worktree made beside a project while magpie runs (git worktree add,
// claude --worktree) follows it at once — its skills and offs in place
// before a session reads them — however soon the session starts, not at
// KeepLinked's next tick. The watch hears the repository itself: the
// worktrees folder's entries, and the folder's arrival in a repository
// that had none (WhyULose, #6007).
func TestWorktreeMadeIsFollowedAtOnce(t *testing.T) {
	_, proj := projectLib(t)
	ok(t)(SkillAgents("docx", []string{"claude"}))
	ok(t)(ProjectSkill(proj, "pdf", []string{"claude"}))
	ok(t)(ProjectSkillsOff(proj, []string{"docx"}, []string{"claude"}))
	// a second project, in a repository with no worktrees yet
	proj2 := filepath.Join(t.TempDir(), "other")
	write(t, filepath.Join(proj2, ".gitignore"), "node_modules/\n")
	gitInit(t, proj2)
	ok(t)(AddProject(proj2))
	ok(t)(ProjectSkill(proj2, "pdf", []string{"claude"}))

	// a worktree made before magpie watches: KeepLinked's first look
	// follows it, and its being there is what says the look is past
	// keepProjectTrees — the worktrees made next have only the watch
	wt1 := mkWorktree(t, proj, "shop-wt")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		KeepLinked(ctx, time.Hour)
	}()
	for deadline := time.Now().Add(30 * time.Second); !isLink(t, filepath.Join(wt1, ".claude", "skills", "pdf")); {
		if time.Now().After(deadline) {
			t.Fatal("the worktree made before magpie ran wasn't followed")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// a worktree made while magpie runs, into a repository that has
	// worktrees already, and a first one of a repository that has none:
	// both followed at once, ahead of the hour's tick
	wt2 := mkWorktree(t, proj, "shop-wt2")
	wt3 := mkWorktree(t, proj2, "other-wt")
	deadline := time.Now().Add(10 * time.Second)
	for {
		followed := isLink(t, filepath.Join(wt2, ".claude", "skills", "pdf")) &&
			isLink(t, filepath.Join(wt3, ".claude", "skills", "pdf")) &&
			overrides(t, filepath.Join(wt2, ".claude", "settings.local.json"))["docx"] == "off"
		if followed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the worktree made while magpie ran wasn't followed: its skills and offs were still missing 10s in")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("KeepLinked went on after its context ended")
	}
}
