package library

import (
	"os"
	"path/filepath"
	"testing"
)

// An extra of the agent being set that can't be read is unknown, not
// empty: the change is refused, and a twin's own different text is never
// taken out for it (the rule syncInstructions already writes by, #5709).
func TestTwinExtraUnreadableRefused(t *testing.T) {
	h := sandbox(t)
	agyHere(t, h)
	write(t, filepath.Join(h, ".gemini/antigravity/agyhub_summaries_proto.pb"), "x")
	write(t, extraPath("agy"), "Use tabs.\n")
	write(t, extraPath("antigravity"), "Use spaces.\n")
	// only agy's own extra can't be read; its twin's is readable
	if err := os.Chmod(extraPath("agy"), 0o000); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(extraPath("agy")); err == nil {
		t.Skipf("reads of a 0-mode file still succeed here: %q", b)
	}
	none := ""
	_, err := SaveInstructions(InstructionsChange{Extra: map[string]*string{"agy": &none}})
	if err == nil {
		t.Fatal("clearing agy with its own extra unreadable went through: antigravity's own text was taken out for an unknown one")
	}
	if x := ExtraText("antigravity"); x != "Use spaces." {
		t.Errorf("antigravity's own text taken out: %q", x)
	}
	if b, err := os.ReadFile(extraPath("antigravity")); err != nil || string(b) != "Use spaces.\n" {
		t.Errorf("antigravity's extra file: %q (%v)", b, err)
	}
	if _, err := os.Lstat(extraPath("agy")); err != nil {
		t.Errorf("agy's unreadable extra file was removed: %v", err)
	}
}
