package cli

import (
	"flag"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Termux can put the executable's path between argv[0] and the command
// (#11637). Main exits, so run it in a child of the sandboxed test.
func TestTermuxCommand(t *testing.T) {
	const self = "/data/data/com.termux/files/usr/bin/magpie"
	if path, ok := os.LookupEnv("MAGPIE_TEST_TERMUX"); ok {
		t.Setenv("TERMUX_EXEC__PROC_SELF_EXE", path)
		os.Args = flag.Args()
		Main("v0.1.4242")
		return
	}
	for _, tc := range []struct {
		path string
		args []string
		want string
	}{
		{self, []string{self, "version"}, "magpie v0.1.4242"},
		{self, []string{self, "web", "--help"}, usageLines("web")},
		{self, []string{"web", "--help"}, usageLines("web")},
		{self, []string{"/other/magpie", "web", "--help"}, usage},
		{self, []string{self, self, "web", "--help"}, usage},
		{"", []string{self, "web", "--help"}, usage},
		{"magpie", []string{"magpie", "web", "--help"}, usage},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestTermuxCommand$", "magpie")
		cmd.Args = append(cmd.Args, tc.args...)
		cmd.Env = append(os.Environ(), "MAGPIE_TEST_TERMUX="+tc.path)
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != strings.TrimSpace(tc.want) {
			line, _, _ := strings.Cut(string(out), "\n")
			t.Errorf("Termux %q with self %q: %v, printed %q", tc.args, tc.path, err, line)
		}
	}
}
