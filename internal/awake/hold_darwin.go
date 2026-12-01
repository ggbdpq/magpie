package awake

import (
	"os"
	"os/exec"
	"strconv"

	"github.com/yetone/magpie/internal/proc"
)

// takeHold runs caffeinate -i, which keeps the Mac from idle sleep while it
// runs, with -d its display from sleeping too; -w ends it with magpie should
// magpie end without letting go. It is looked up on PATH, as systemd-inhibit
// is on Linux, so that a test can stand a helper that quits at once in its
// place (#8482).
func takeHold(display bool) (func(), error) {
	path, err := exec.LookPath("caffeinate")
	if err != nil {
		return nil, err
	}
	cmd := proc.Command(path, caffeinateArgs(display, os.Getpid())...)
	return holdHelper(cmd, func() error { return cmd.Process.Kill() })
}

// caffeinateArgs is what takeHold runs caffeinate with.
func caffeinateArgs(display bool, pid int) []string {
	args := []string{"-i"}
	if display {
		args = append(args, "-d")
	}
	return append(args, "-w", strconv.Itoa(pid))
}
