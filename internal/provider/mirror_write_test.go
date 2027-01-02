package provider

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMirrorChoicesWriteFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires unprivileged POSIX permissions")
	}
	providerFileHome(t)
	dir := t.TempDir()
	origin := filepath.Join(dir, "providers.json")
	first := []byte("{}")
	if err := os.WriteFile(origin, first, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(Path()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(origin, Path()); err != nil {
		t.Skip(err)
	}
	if err := MirrorAutoGroupChoices(AutoGroupChoices{Off: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(Path()); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(origin)
	if err != nil || bytes.Equal(before, first) {
		t.Fatal("target not updated", err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if err := MirrorAutoGroupChoices(AutoGroupChoices{OfOne: true}); err == nil {
		t.Fatal("accepted write to read-only directory")
	}
	if got, err := os.ReadFile(origin); err != nil || !bytes.Equal(before, got) {
		t.Fatalf("file changed after refused write: %v", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := MirrorAutoGroupChoices(AutoGroupChoices{OfOne: true}); err != nil {
		t.Fatal(err)
	}
}
