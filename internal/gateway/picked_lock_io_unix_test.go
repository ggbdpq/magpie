//go:build !windows

package gateway

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// pipePicked replaces the picked model's file with a pipe: a read of it
// waits until a writer opens it, so the read is known to be under way
// once the writer's open returns.
func pipePicked(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	// lets an open that did wait go, so nothing outlives the test
	t.Cleanup(func() {
		if w, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			w.Close()
		}
	})
}

// pickedIO runs turn and, once its read of the picked model's file is
// under way, says whether mu was held then; it lets the read finish
// before returning, so a failure leaves no goroutine waiting.
func pickedIO(t *testing.T, mu *sync.Mutex, path, written string, turn func() string) (bool, string) {
	t.Helper()
	done := make(chan string, 1)
	go func() { done <- turn() }()
	w, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	held := !mu.TryLock()
	if !held {
		mu.Unlock()
	}
	if _, err := w.WriteString(written); err != nil {
		t.Fatal(err)
	}
	w.Close()
	return held, <-done
}

func pickedHome(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Anthropic: "http://127.0.0.1:1",
		Models: []string{"m1", "claude-opus-4-8"}}); err != nil {
		t.Fatal(err)
	}
}

// TestDesktopPickedLockHeldDuringIO is #5430's pick, counted: the file the
// pick is kept in and the catalog a title's verdict reads were read under
// desktopPicked's lock, so every other Desktop request queued behind a
// slow disk's work. What is counted is reads that found the lock held,
// once the file's and the stand-in's — not a timing.
func TestDesktopPickedLockHeldDuringIO(t *testing.T) {
	pickedHome(t)
	desktopPicked.Lock()
	desktopPicked.model, desktopPicked.from = "", ""
	desktopPicked.Unlock()
	t.Cleanup(func() {
		desktopPicked.Lock()
		desktopPicked.model, desktopPicked.from = "", ""
		desktopPicked.Unlock()
	})
	pipePicked(t, desktopPickedPath())

	// the catalog's verdict, as a stand-in, notes whether it ran under
	// the lock
	var standInHeld atomic.Int32
	StandIn = func(agent, model string) string {
		if agent != "claude-desktop" {
			return ""
		}
		if !desktopPicked.TryLock() {
			standInHeld.Add(1)
		} else {
			desktopPicked.Unlock()
		}
		return "fake/m1"
	}
	t.Cleanup(func() { StandIn = nil })

	title := []byte(`{"max_tokens":200,"messages":[{"role":"user","content":"hi"}]}`)
	fileHeld, got := pickedIO(t, &desktopPicked.Mutex, desktopPickedPath(), "fake/claude-opus-4-8\n",
		func() string { return desktopTurn("claude-haiku-4-5", title, false, false) })
	if fileHeld {
		t.Error("desktopMoveTo's read of the picked model's file holds desktopPicked's lock")
	}
	if got != "fake/claude-opus-4-8" {
		t.Errorf("title = %q, want the picked fake/claude-opus-4-8", got)
	}
	// with the pick read, a title's verdict reads the catalog alone
	if got := desktopTurn("claude-haiku-4-5", title, false, false); got != "fake/claude-opus-4-8" {
		t.Fatalf("title = %q, want the picked fake/claude-opus-4-8", got)
	}
	if n := standInHeld.Load(); n != 0 {
		t.Errorf("the catalog's verdict took desktopPicked's lock %d times, want 0", n)
	}
}

// TestSciencePickedLockHeldDuringIO is scienceTurn's half of the same
// count: its read of the picked model's file ran under sciencePicked's lock.
func TestSciencePickedLockHeldDuringIO(t *testing.T) {
	pickedHome(t)
	sciencePicked.Lock()
	sciencePicked.model, sciencePicked.from = "", ""
	sciencePicked.Unlock()
	t.Cleanup(func() {
		sciencePicked.Lock()
		sciencePicked.model, sciencePicked.from = "", ""
		sciencePicked.Unlock()
	})
	pipePicked(t, sciencePickedPath())

	title := []byte(`{"max_tokens":200,"messages":[{"role":"user","content":"hi"}]}`)
	fileHeld, got := pickedIO(t, &sciencePicked.Mutex, sciencePickedPath(), "fake/m1\n",
		func() string { return scienceTurn("claude-haiku-4-5", title) })
	if fileHeld {
		t.Error("scienceTurn's read of the picked model's file holds sciencePicked's lock")
	}
	if got != "fake/m1" {
		t.Errorf("title = %q, want the picked fake/m1", got)
	}
}
