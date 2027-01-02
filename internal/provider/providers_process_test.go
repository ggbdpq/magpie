package provider

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/filelock"
)

// A sync and a cap edit from separate magpies. One waits just before
// writing. The other must refuse its change, and a retry after the write
// must keep both. Neither the startup nor a sleep decides who writes first.
func TestProvidersMirrorAndCapAcrossProcesses(t *testing.T) {
	mirror := func() error { return MirrorAutoGroupChoices(AutoGroupChoices{Off: true}) }
	capEdit := func() error { return SetAccountCap("codex", "me@example.com", 70) }
	if first := os.Getenv("MAGPIE_TEST_PROVIDERS_FIRST"); first != "" {
		isolate(t)
		setWriteHook(func() {
			beforeProvidersWrite = func() {}
			if _, err := os.Stdout.WriteString("writing\n"); err != nil {
				t.Error(err)
				return
			}
			if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
				t.Error(err)
			}
		})
		write := mirror
		if first == "cap" {
			write = capEdit
		}
		if err := write(); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, first := range []string{"cap", "mirror"} {
		t.Run(first+" first", func(t *testing.T) {
			providersLockHome(t)
			if err := MirrorAutoGroupChoices(AutoGroupChoices{OfOne: true}); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(Path())
			if err != nil {
				t.Fatal(err)
			}
			shortWait(t, 30*time.Millisecond)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProvidersMirrorAndCapAcrossProcesses$", "-test.count=1")
			cmd.Env = append(os.Environ(), "MAGPIE_TEST_PROVIDERS_FIRST="+first)
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					cmd.Wait()
				}
			}()
			reader := bufio.NewReader(out)
			line, err := reader.ReadString('\n')
			if line != "writing\n" || err != nil {
				cancel()
				cmd.Wait()
				t.Fatalf("first writer: %q %v %s", line, err, stderr.String())
			}
			second := capEdit
			if first == "cap" {
				second = mirror
			}
			var busy *filelock.BusyError
			if err := second(); !errors.As(err, &busy) {
				t.Errorf("second writer did not report providers.json busy: %v", err)
			}
			if b, err := os.ReadFile(Path()); err != nil || !bytes.Equal(b, before) {
				t.Errorf("file changed before first writer released: %v", err)
			}
			if err := in.Close(); err != nil {
				t.Fatal(err)
			}
			remaining, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("first writer: %v\n%s%s", err, remaining, stderr.String())
			}
			if err := second(); err != nil {
				t.Fatal(err)
			}
			choices, err := StoredAutoGroupChoices()
			got, _ := AccountCapsOf("codex", "me@example.com").Of("5 hours")
			if err != nil || !choices.Off || choices.OfOne || got != 70 {
				t.Fatalf("after retry: choices=%+v cap=%v err=%v", choices, got, err)
			}
		})
	}
}
