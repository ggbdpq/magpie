package library

import (
	"os"
	"path/filepath"
	"testing"
)

// #9558: what dirLink just made must read through to its target before it
// counts as made. A link that reads as nothing — on Windows an untrusted
// junction, here a target that isn't there — is taken away and said, never
// a success for the agents to read a skill that isn't there.
func TestLinkToNothingIsNoSuccess(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pdf")
	if err := dirLink(filepath.Join(t.TempDir(), "gone"), p); err == nil {
		t.Fatal("a link that reads as nothing was reported made")
	}
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Errorf("the link that reads as nothing was left: %v", err)
	}
}

// a link that does read through is made, and read past
func TestLinkMadeIsReadThrough(t *testing.T) {
	target := t.TempDir()
	write(t, filepath.Join(target, "SKILL.md"), "---\nname: pdf\n---\nRead PDFs\n")
	p := filepath.Join(t.TempDir(), "pdf")
	if err := dirLink(target, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p, "SKILL.md")); err != nil {
		t.Errorf("the skill isn't read through the link: %v", err)
	}
}
