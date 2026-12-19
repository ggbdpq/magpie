package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// #10559: Cindy's folder is the shared one; while agy reads it, the
// skill there is a copy. Codex resolves both paths, Work only its own.
func TestCodexSharedCopy(t *testing.T) {
	h, _ := antigravity(t)
	agyAt(t, map[string]string{"agy": "1.5.30"})
	cindyHere(t, h)
	src := filepath.Join(h, "src/lint")
	skill(t, src, "lint", "Lint")
	ok(t)(SetSkillRouter(true))
	ok(t)(InstallSkills(src, []string{""}, []string{"codex", "cindy"}))
	own, shared := filepath.Join(h, ".codex/skills/lint"), filepath.Join(sharedSkillsDir(), "lint")
	check := func(want string) {
		t.Helper()
		if linked(shared) || !ours(shared, "lint") || !linked(own) {
			t.Fatalf("want a managed copy for agy and a link for Work: shared=%s own=%s", realDir(shared), realDir(own))
		}
		if realDir(own) != realDir(shared) {
			t.Errorf("Codex finds two folders: %s and %s", realDir(own), realDir(shared))
		}
		for _, dir := range []string{shared, own, src} {
			if got := read(t, filepath.Join(dir, "SKILL.md")); !strings.Contains(got, want) {
				t.Errorf("%s: %s", dir, got)
			}
		}
	}
	check("Lint")
	if v, err := Read(nil); err != nil || len(v.SameNameSkills) != 0 {
		t.Fatalf("the managed link looks like a user's skill or Read failed: %v", err)
	}
	skill(t, src, "lint", "Changed")
	ok(t)(Sync())
	check("Changed")
	skill(t, own, "lint", "Edited in Work")
	ok(t)(Sync())
	check("Edited in Work")

	ok(t)(SetSkillHow("codex", HowCopy))
	if linked(own) || !ours(own, "lint") {
		t.Fatal("Codex lost its explicit copy")
	}
	ok(t)(SetSkillHow("codex", HowLink))
	check("Edited in Work")
	ok(t)(SkillAgents("lint", []string{"codex"}))
	router := filepath.Join(filepath.Dir(own), RouterSkill)
	if !stubOf(own) || !routerOurs(router) || realDir(filepath.Join(router, ".skills", "lint")) != realDir(src) {
		t.Fatal("after unticking Cindy: wanted the router and its stub, not a dangling shared link")
	}
	ok(t)(SkillAgents("lint", []string{"cindy"}))
	check("Edited in Work")
	ok(t)(SetSkillRouter(false))
	ok(t)(SkillAgents("lint", []string{"codex"}))
	if _, err := os.Lstat(shared); !os.IsNotExist(err) || realDir(own) != realDir(src) {
		t.Errorf("after unticking Cindy: shared %v, Codex %s", err, realDir(own))
	}
	ok(t)(SkillAgents("lint", []string{"codex", "cindy"}))
	check("Edited in Work")
	ok(t)(RemoveSkill("lint"))
	for _, p := range []string{own, shared} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s left after removal: %v", p, err)
		}
	}
}

// A user may link Codex to the very same folder by hand. A previous
// assignment gave it a link to the library, not to this folder.
func TestCodexSharedCopyUserLink(t *testing.T) {
	h, _ := antigravity(t)
	agyAt(t, map[string]string{"agy": "1.5.30"})
	cindyHere(t, h)
	src := filepath.Join(h, "src/lint")
	skill(t, src, "lint", "Lint")
	ok(t)(InstallSkills(src, []string{""}, []string{"codex"}))
	own, shared := filepath.Join(h, ".codex/skills/lint"), filepath.Join(sharedSkillsDir(), "lint")
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}
	symlink(t, shared, own)
	ok(t)(SkillAgents("lint", []string{"codex", "cindy"}))
	if a := loaded(t).Applied["codex"]; a != nil && slices.Contains(a.Skills, "lint") {
		t.Fatal("magpie claimed the user's link")
	}
	if realDir(own) != realDir(shared) {
		t.Fatal("the user's link changed")
	}
}

// Sync loads the library afresh between taking edits, syncing the
// holder of the shared folder and giving Codex its link.
func TestCodexSharedCopyUnreadable(t *testing.T) {
	h, _ := antigravity(t)
	agyAt(t, map[string]string{"agy": "1.5.30"})
	cindyHere(t, h)
	src := filepath.Join(h, "src/lint")
	skill(t, src, "lint", "Lint")
	ok(t)(SetSkillRouter(true))
	ok(t)(InstallSkills(src, []string{""}, []string{"codex", "cindy"}))
	own, shared := filepath.Join(h, ".codex/skills/lint"), filepath.Join(sharedSkillsDir(), "lint")
	m := filepath.Join(shared, marker)
	if err := os.Remove(m); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(m, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Sync()
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(m); err != nil || !fi.IsDir() || !linksTo(own, shared) {
		t.Errorf("an unreadable mark let a sync replace the shared copy or its link: %v", err)
	}
	if len(res.Problems) == 0 || !strings.Contains(res.Problems[0].Error, marker) {
		t.Errorf("missing mark read error: %+v", res.Problems)
	}
}

// A failed Readlink must not make a link magpie put there look like a
// user's. Once it's readable again, taking Cindy off must still work.
func TestCodexSharedCopyReadlink(t *testing.T) {
	for _, c := range []struct {
		name         string
		router, late bool
	}{
		{"direct", false, false}, {"router", true, false},
		{"late", false, true}, {"router-late", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _ := antigravity(t)
			agyAt(t, map[string]string{"agy": "1.5.30"})
			cindyHere(t, h)
			src := filepath.Join(h, "src/lint")
			skill(t, src, "lint", "Lint")
			ok(t)(SetSkillRouter(c.router))
			ok(t)(InstallSkills(src, []string{""}, []string{"codex", "cindy"}))
			own, shared := filepath.Join(h, ".codex/skills/lint"), filepath.Join(sharedSkillsDir(), "lint")
			if !c.late {
				skill(t, src, "lint", "Changed")
			}
			alias := filepath.Join(realDir(filepath.Dir(own)), "lint")
			res, err := func() (*Result, error) {
				old := lookAt
				defer func() { lookAt = old }()
				// A link readable during takeEdits can fail by the time
				// syncSkills checks what the agent still has.
				first := c.late
				lookAt = func(p string) (part, bool) {
					if p == own || p == alias {
						if first {
							first = false
							return old(p)
						}
						return part{there: true}, false
					}
					return old(p)
				}
				return Sync()
			}()
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Problems) == 0 || !strings.Contains(res.Problems[0].Error, own) || !linksTo(own, shared) {
				t.Errorf("unreadable link not reported and kept: %v", res.Problems)
			}
			if strings.Contains(read(t, filepath.Join(shared, "SKILL.md")), "Changed") {
				t.Error("sync replaced the shared copy while the link was unreadable")
			}
			ok(t)(Sync())
			if !c.late && !strings.Contains(read(t, filepath.Join(own, "SKILL.md")), "Changed") {
				t.Error("sync failed to refresh the copy once the link was readable")
			}
			ok(t)(SkillAgents("lint", []string{"codex"}))
			if c.router && !stubOf(own) || !c.router && realDir(own) != realDir(src) {
				t.Errorf("after recovery and unticking Cindy: Codex left at %s", realDir(own))
			}
		})
	}
}
