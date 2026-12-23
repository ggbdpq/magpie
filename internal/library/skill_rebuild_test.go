package library

import (
	"os"
	"path/filepath"
	"testing"
)

// WardLu (#6697): a folder skill's entry in the library's own folder is
// gone — library.json still lists the skill, the folder it came from is
// there, and every link the sync wrote to it dangles while sync says ✓.
// Sync rebuilds the entry from the skill's source folder, the way install
// made it, and the links written after lead to it again.
func TestSyncRebuildsAMissingFolderEntry(t *testing.T) {
	h := sandbox(t)
	noGoose(t, h)
	src := filepath.Join(h, "my-skills")
	skill(t, filepath.Join(src, "grilling"), "grilling", "Grill things")
	ok(t)(InstallSkills(src, []string{"grilling"}, []string{"claude", "codex"}))
	want := realDir(skillDir("grilling"))
	// the entry goes, as hand-over with ~/.agents/skills an alias of the
	// library's own folder took entries away (#6697): the source folder
	// and the agents' links to the entry stay, the links dangling
	if err := os.Remove(skillDir("grilling")); err != nil {
		t.Fatal(err)
	}
	ok(t)(Sync())
	// the entry is the link to the source folder install made
	if !linked(skillDir("grilling")) || realDir(skillDir("grilling")) != want {
		t.Errorf("sync didn't rebuild grilling's entry in the library's folder as the link to %s it was", want)
	}
	// and the links written lead to the entry and its files again
	if _, err := os.Stat(filepath.Join(h, ".claude/skills/grilling/SKILL.md")); err != nil {
		t.Errorf("claude's link to grilling dangles: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h, ".codex/skills/grilling/SKILL.md")); err != nil {
		t.Errorf("codex's link to grilling dangles: %v", err)
	}
}

// The router's links under .skills lead to the library's entries too
// (skill_router.go): one for a skill whose entry went missing dangles the
// same way, and leads to the skill again once the sync has rebuilt it.
func TestSyncRebuildsAMissingFolderEntryForTheRouter(t *testing.T) {
	h := sandbox(t)
	noGoose(t, h)
	src := filepath.Join(h, "my-skills")
	skill(t, filepath.Join(src, "grilling"), "grilling", "Grill things")
	ok(t)(InstallSkills(src, []string{"grilling"}, []string{"claude"}))
	ok(t)(SetSkillRouter(true))
	q := filepath.Join(routerDir(filepath.Join(h, ".claude/skills")), ".skills", "grilling")
	if _, err := os.Stat(filepath.Join(q, "SKILL.md")); err != nil {
		t.Fatal("the router's link to grilling dangles before the entry is gone")
	}
	if err := os.Remove(skillDir("grilling")); err != nil {
		t.Fatal(err)
	}
	ok(t)(Sync())
	if !linked(skillDir("grilling")) {
		t.Error("sync didn't rebuild grilling's entry in the library's folder")
	}
	if _, err := os.Stat(filepath.Join(q, "SKILL.md")); err != nil {
		t.Errorf("the router's link to grilling dangles after the sync: %v", err)
	}
}
