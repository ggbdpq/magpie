package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/testenv"
)

// #9559: magpie library skill agents reassigning a skill said "written
// into" naming the agents it took the skill out of: the sync's Changed
// held every agent whose files moved, a removal included, and the CLI
// reported them all as writes. codex here is the agent unticked, gemini
// a newly ticked one, and cc-haha shares Claude Code's skills folder
// (twins.go): the folder is written once, and the twin whose pass finds
// the entry there already sets nothing.
func TestSkillAgentsReassignReportsTakenOutAndWrittenInto(t *testing.T) {
	h := t.TempDir()
	for k, v := range map[string]string{"HOME": h, "USERPROFILE": h, "XDG_CONFIG_HOME": filepath.Join(h, ".config"), "CLAUDE_CONFIG_DIR": "", "CODEX_HOME": "", "APPDATA": "", "LOCALAPPDATA": "", "PATH": filepath.Join(h, "bin")} {
		t.Setenv(k, v)
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range []string{"claude", "codex", "gemini"} {
		testenv.Program(t, filepath.Join(h, "bin", b), "#!/bin/sh\n")
		write(filepath.Join(h, "bin", b+".exe"), "")
	}
	write(filepath.Join(h, ".claude/settings.json"), "{}")
	write(filepath.Join(h, ".codex/config.toml"), "")
	write(filepath.Join(h, ".gemini/settings.json"), "{}")
	// cc-haha, Claude Code's twin, is found by its providers.json alone
	write(filepath.Join(h, ".claude/cc-haha/providers.json"), `{"schemaVersion": 11, "activeId": null, "providers": []}`)
	write(filepath.Join(h, "src/skills/reframe/SKILL.md"), "---\nname: reframe\ndescription: Reframe\n---\n")
	if _, err := library.ProbeSkills(filepath.Join(h, "src/skills")); err != nil {
		t.Fatal(err)
	}
	// installed from a folder of its own, not from ~/.agents/skills: one
	// kept there reaches every reader of the folder unticked too (#595)
	if _, err := library.InstallSkills(filepath.Join(h, "src/skills"), []string{"reframe"}, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	if _, err := library.SkillAgents("reframe", []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h, ".codex/skills/reframe/SKILL.md")); err != nil {
		t.Fatalf("codex has no reframe to be taken out of: %v", err)
	}
	out, err := captureStdout(t, func() error {
		return libraryCmd([]string{"library", "skill", "agents", "reframe", "claude,gemini"})
	})
	if err != nil {
		t.Fatal(err)
	}
	// codex was taken the skill out of, and that is what is said of it
	if !strings.Contains(out, "removed from codex") {
		t.Errorf("codex's removal should be said: %q", out)
	}
	// what was written into is the agents newly ticked: gemini, and the
	// twin whose pass wrote the one folder they share
	var wrote string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "written into") {
			wrote = l
		}
	}
	if wrote == "" {
		t.Fatalf("no written-into line: %q", out)
	}
	if strings.Contains(wrote, "codex") {
		t.Errorf("codex was not written into, it was taken reframe out of: %q\n%s", wrote, out)
	}
	if !strings.Contains(wrote, "gemini") {
		t.Errorf("gemini was written into: %q\n%s", wrote, out)
	}
	if !strings.Contains(wrote, "claude") && !strings.Contains(wrote, "cc-haha") {
		t.Errorf("the shared folder's twin written into should be named: %q\n%s", wrote, out)
	}
	// the folders say the same: codex without, the ticked ones with
	if _, err := os.Stat(filepath.Join(h, ".codex/skills/reframe")); !os.IsNotExist(err) {
		t.Errorf("codex kept reframe: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h, ".gemini/skills/reframe/SKILL.md")); err != nil {
		t.Errorf("gemini has no reframe: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h, ".claude/skills/reframe/SKILL.md")); err != nil {
		t.Errorf("the shared folder has no reframe: %v", err)
	}
	// the same selection again: the twin's pass and codex's record hold
	// what they had, and nothing is set again, written or taken out
	out, err = captureStdout(t, func() error {
		return libraryCmd([]string{"library", "skill", "agents", "reframe", "claude,gemini"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "agent selection saved in the library") || strings.Contains(out, "written into") || strings.Contains(out, "removed from") {
		t.Errorf("setting the same again should set nothing: %q", out)
	}
}
