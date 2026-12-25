package library

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

// bili can write several storage lines while shutting down after listen
// failed. Run a child that exits that way, with no listener needed (#11099).
func TestBiliStartListenError(t *testing.T) {
	h := sandbox(t)
	serving := biliServing
	t.Cleanup(func() {
		biliServing = serving
		biliStop()
	})
	biliServing = func() bool { return false }
	bin := filepath.Join(h, "bin", "bili")
	output := filepath.Join(h, "output")
	t.Setenv("BILI_TEST_OUTPUT", output)
	if runtime.GOOS == "windows" {
		bin += ".cmd"
		write(t, bin, "@echo off\r\nif not \"%~1 %~2 %~3\"==\"start --port 8787\" exit /b 2\r\ntype \"%BILI_TEST_OUTPUT%\" 1>&2\r\nexit /b 1\r\n")
	} else {
		testenv.Program(t, bin, "#!/bin/sh\n[ \"$*\" = 'start --port 8787' ] || exit 2\n/bin/cat \"$BILI_TEST_OUTPUT\" >&2\nexit 1\n")
	}
	const stamp = "2026-10-24T19:19:02.681 "
	const prefix = stamp + "[error] [v=0.1.219] "
	const tail = "\n[storage] one\n[storage] two\n[storage] three\n"
	const fallback = "[storage] one [storage] two [storage] three"
	const start = "bili start didn't answer at " + biliOrigin + ": "
	for _, tc := range []struct{ name, log, want string }{
		{"denied", prefix + "listen failed: EACCES listen EACCES: permission denied 127.0.0.1:8787 /private/data" + tail, "listen failed: EACCES"},
		{"busy", stamp + "[error] [sess=local] [v=0.1.219] listen failed: EADDRINUSE\r\n", "listen failed: EADDRINUSE"},
		{"storage", prefix + "open EACCES" + tail, fallback},
		{"quoted", stamp + "[info] [v=0.1.219] listen failed: EACCES" + tail, fallback},
		{"different", prefix + "listen failed: EACCES_SUFFIX" + tail, fallback},
		{"other", "configuration error", "configuration error"},
		{"empty", "", "nothing answered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, output, tc.log)
			if err := biliServe(bin); err == nil || err.Error() != start+tc.want {
				t.Fatalf("biliServe: %v, want %q", err, start+tc.want)
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		// Move the closed log away at the last health check.
		moved := false
		biliServing = func() bool {
			if !moved && exited(biliServer.done) {
				if err := os.Rename(biliServeLog(), biliServeLog()+".gone"); err != nil {
					t.Fatal(err)
				}
				moved = true
			}
			return false
		}
		if err := biliServe(bin); err == nil || err.Error() != start+"couldn't read bili-start.log" {
			t.Fatalf("lost log reported as %v", err)
		}
	})
}
