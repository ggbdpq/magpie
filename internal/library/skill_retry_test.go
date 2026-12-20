package library

import (
	"os"
	"path/filepath"
	"testing"
)

// Both Antigravity targets use the same copy. A read error must neither
// authorize its removal nor lose the record needed to retry (#10294).
func TestSkillRemovalRetriesUnreadableMark(t *testing.T) {
	for _, action := range []string{"untick", "remove", "replaced"} {
		t.Run(action, func(t *testing.T) {
			h, cfg := antigravity(t)
			write(t, filepath.Join(h, ".gemini/antigravity/agyhub_summaries_proto.pb"), "x")
			src := filepath.Join(h, "src")
			skill(t, filepath.Join(src, "pdf"), "pdf", "PDFs")
			ok(t)(InstallSkills(src, []string{"pdf"}, []string{"agy", "antigravity"}))
			p := filepath.Join(cfg, "skills", "pdf")
			m := filepath.Join(p, marker)
			mark := read(t, m)
			if err := os.Remove(m); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(m, 0700); err != nil {
				t.Fatal(err)
			}
			var r *Result
			var err error
			if action == "remove" {
				r, err = RemoveSkill("pdf")
			} else {
				r, err = EverySkillAgents([]string{"agy"}, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Problems) == 0 {
				t.Error("unreadable mark went unreported")
			}
			if err := os.Remove(m); err != nil {
				t.Fatal(err)
			}
			if action == "replaced" {
				write(t, filepath.Join(p, "SKILL.md"), "mine")
			} else {
				write(t, m, mark)
			}
			ok(t)(Sync())
			if action == "replaced" {
				if got := read(t, filepath.Join(p, "SKILL.md")); got != "mine" {
					t.Errorf("user's copy: %q", got)
				}
			} else if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Errorf("copy remains after the mark could be read: %v", err)
			}
		})
	}
}
