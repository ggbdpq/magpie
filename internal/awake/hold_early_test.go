//go:build darwin || linux

package awake

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestTakeHoldReportsARefusedHelper: a helper that quits at once, as
// systemd-inhibit does when polkit refuses it (#8482), is not a hold. The
// take reports why it quit, and the helper is reaped rather than left a
// <defunct> child of magpie.
func TestTakeHoldReportsARefusedHelper(t *testing.T) {
	dir := t.TempDir()
	pidf := filepath.Join(dir, "pid")
	script := "#!/bin/sh\necho $$ > '" + pidf + "'\necho 'Failed to inhibit: Access denied' >&2\nexit 1\n"
	// both names takeHold looks up are stood in, so one test serves Linux
	// (systemd-inhibit) and a Mac (caffeinate)
	for _, name := range []string{"systemd-inhibit", "caffeinate"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		// run once before the take: the first run of a new script can be
		// slower than settle
		if err := exec.Command(p).Run(); err == nil {
			t.Fatal("the helper was to quit at once")
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	release, err := takeHold(false)
	if release != nil {
		defer release()
	}
	if err == nil {
		t.Fatal("takeHold took a hold though the helper quit at once")
	}
	if !strings.Contains(err.Error(), "Access denied") {
		t.Fatalf("the error doesn't say why the helper quit: %v", err)
	}
	b, rerr := os.ReadFile(pidf)
	if rerr != nil {
		t.Fatalf("the helper wrote no pid: %v", rerr)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	var ws syscall.WaitStatus
	if got, werr := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil); werr != syscall.ECHILD {
		t.Fatalf("the refused helper was not reaped: Wait4 = %d, %v", got, werr)
	}
}
