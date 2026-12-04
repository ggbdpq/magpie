package update

import (
	"os"
	"path/filepath"
	"testing"
)

// resetStarted forgets the path startedExecutable kept, so a test can take
// a process's place: the next Executable asks osExecutable as a process
// coming up would.
func resetStarted() {
	startedMu.Lock()
	defer startedMu.Unlock()
	startedExe, startedErr = "", nil
}

// TestExecutableKeepsThePathTheProcessCameUpBy is the fix for #8946: on
// NFS an update replaces the binary where it is installed and the file the
// running process holds is renamed .nfsXXXX, and os.Executable then names
// that file. Executable must go on naming the path the process came up by
// — the install location — for the restart to run the new version, for
// agents' configs to be written that path, and for the next update to
// replace the installed file and not the renamed one.
func TestExecutableKeepsThePathTheProcessCameUpBy(t *testing.T) {
	installed := filepath.Join(t.TempDir(), "magpie")
	renamed := filepath.Join(t.TempDir(), ".nfs000000003fd0818d0000ec5d")
	said := 0
	osExecutable = func() (string, error) {
		said++
		if said == 1 {
			return installed, nil // what the process came up by
		}
		return renamed, nil // the running file, renamed by the update
	}
	t.Cleanup(func() { osExecutable = os.Executable })
	resetStarted()
	t.Cleanup(resetStarted)

	if exe, err := Executable(); err != nil || exe != installed {
		t.Fatalf("Executable() = %q, %v; want %q, the path the process came up by", exe, err, installed)
	}
	// the update has replaced the binary: the file this process runs was
	// renamed, and os.Executable names it now
	if exe, err := Executable(); err != nil || exe != installed {
		t.Fatalf("Executable() after the running file was renamed = %q, %v; want %q, the installed path", exe, err, installed)
	}
	if said != 1 {
		t.Fatalf("os.Executable was asked %d times, want 1: the path the process came up by is kept", said)
	}
}
