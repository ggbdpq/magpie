package plugin

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/appdir"
)

// On an installed Linux, Bun and its state move out of the cache into
// magpie's config folder and stay found after a cleaner empties the cache
// (#8376). Linux is taken on every system, so the move is checked here
// whichever one runs the test.
func TestBunPersistentStorage(t *testing.T) {
	t.Cleanup(appdir.UseRuntimesOS("linux"))
	for _, tc := range []struct {
		name string
		musl bool
	}{{"glibc", false}, {"musl", true}} {
		t.Run(tc.name, func(t *testing.T) { checkBunPersistentStorage(t, tc.musl) })
	}
}

func savedX64Bun(t *testing.T) []byte {
	t.Helper()
	// Old downloads have no architecture in the path. A header alone
	// identifies this one as an x86-64 build; it is never executed.
	h := elf.Header64{Version: 1, Machine: uint16(elf.EM_X86_64)}
	copy(h.Ident[:], "\x7fELF\x02\x01\x01")
	saved, err := binary.Append(nil, binary.LittleEndian, h)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func checkBunPersistentStorage(t *testing.T, musl bool) {
	t.Helper()
	bunHome(t, "", time.Time{})
	stubPlatform(t, "linux", "amd64", musl)
	old := filepath.Join(appdir.Cache(), "bun")
	if musl {
		old = filepath.Join(old, "musl")
	}
	const version = "1.4.5"
	exe := filepath.Join(old, version, magpieBun())
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	saved := savedX64Bun(t)
	if err := os.WriteFile(exe, saved, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "state.json"), []byte(`{"current":"1.4.5","bad":["9.9.9"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(appdir.Config(), "runtimes", "bun", version, magpieBun())
	if musl {
		want = filepath.Join(appdir.Config(), "runtimes", "bun", "musl", version, magpieBun())
	}
	offline := heldBunReleases(t, nil, nil, true)
	if !HasBun() || BunInUse() != version {
		t.Fatal("native legacy Bun unavailable offline")
	}
	got, err := Bun(context.Background())
	if err != nil || got != want || offline.Load() != 0 {
		t.Fatalf("Bun = %q, %v, want %q without a download", got, err, want)
	}
	if b, err := os.ReadFile(got); err != nil || !bytes.Equal(b, saved) {
		t.Fatalf("runtime = %q, %v", b, err)
	}
	if s := readBunState(); s.Current != version || len(s.Bad) != 1 || s.Bad[0] != "9.9.9" {
		t.Fatalf("state lost: %+v", s)
	}
	if err := os.RemoveAll(appdir.Cache()); err != nil {
		t.Fatal(err)
	}
	if !HasBun() {
		t.Fatal("clearing the cache lost the runtime")
	}
	if got, err := Bun(context.Background()); err != nil || got != want {
		t.Fatalf("Bun after cache clear = %q, %v, want %q", got, err, want)
	}

	stubPlatform(t, "linux", "arm64", musl)
	if HasBun() || BunInUse() != BunVersion || len(readBunState().Bad) != 0 {
		t.Errorf("arm64 inherited a legacy x86 Bun: %+v", readBunState())
	}
	failed := heldBunReleases(t, nil, nil, true)
	if got, err := Bun(context.Background()); err == nil || got != "" || failed.Load() != 1 {
		t.Errorf("offline on arm64: %q, %v, want a download failure", got, err)
	}
	asked := bunReleases(t, []byte("arm64"))
	got, err = Bun(context.Background())
	t.Logf("arm64 with legacy amd64: %q, downloads: %d", got, asked.Load())
	if err != nil || got == want || asked.Load() != 1 {
		t.Fatalf("arm64 Bun = %q, %v, want its own build", got, err)
	}
	stubPlatform(t, "linux", "amd64", musl)
	if got, err := Bun(context.Background()); err != nil || got != want || asked.Load() != 1 {
		t.Fatalf("legacy Bun lost: %q, %v", got, err)
	}
}

// #9635: two containers on different CPUs share /config. The second
// must fetch its own build, not start the first one's or use its Bad list.
func TestBunSharedConfig(t *testing.T) {
	t.Cleanup(appdir.UseRuntimesOS("linux"))
	for _, tc := range []struct {
		arch, other string
		musl        bool
	}{
		{"amd64", "arm64", false},
		{"arm64", "amd64", true},
	} {
		t.Run(tc.arch+" to "+tc.other, func(t *testing.T) {
			bunHome(t, "1.4.5", time.Now().Add(-72*time.Hour))
			ctx := context.Background()
			stubPlatform(t, "linux", tc.arch, tc.musl)
			one := bunReleases(t, []byte(tc.arch))
			first, err := Bun(ctx)
			if err != nil || one.Load() != 1 {
				t.Fatalf("first Bun: %q, %v, %d downloads", first, err, one.Load())
			}
			if err := writeBunState(bunState{Current: BunVersion, Bad: []string{"1.4.5"}}); err != nil {
				t.Fatal(err)
			}

			stubPlatform(t, "linux", tc.other, tc.musl)
			two := bunReleases(t, []byte(tc.other))
			if HasBun() || len(readBunState().Bad) != 0 {
				t.Errorf("%s inherited %s's runtime or state: %+v", tc.other, tc.arch, readBunState())
			}
			got, err := hostBun(ctx)
			b, readErr := os.ReadFile(got)
			t.Logf("host %s after %s: %q, downloads: %d", tc.other, tc.arch, b, two.Load())
			if err != nil || readErr != nil || string(b) != tc.other || got == first || two.Load() != 1 {
				t.Fatalf("host: %s, %v, %v, want one %s download", got, err, readErr, tc.other)
			}
			stubTry(t, func(string, string) error { return nil })
			if v, err := CheckBun(ctx); err != nil || v != "1.4.5" || two.Load() != 2 {
				t.Fatalf("update: %q, %v, %d downloads", v, err, two.Load())
			}
			if prev, ok := fallBack(); !ok || prev != got {
				t.Fatalf("fallback: %q, %v, want %q", prev, ok, got)
			}
			stubPlatform(t, "linux", tc.arch, tc.musl)
			if again, err := Bun(ctx); err != nil || again != first || len(readBunState().Bad) != 1 || two.Load() != 2 {
				t.Fatalf("back on %s: %q, %v, %+v", tc.arch, again, err, readBunState())
			}
		})
	}
}

// Before #1048 the file was called bun, in a directory that also had
// no CPU in its name. An offline upgrade still takes it, as magpie-bun,
// but only on its own CPU. Do not hide a damaged or unreadable download
// behind an older name.
func TestBunBeforePlatformAndRename(t *testing.T) {
	t.Cleanup(appdir.UseRuntimesOS("linux"))
	for _, tc := range []string{"bare", "damaged", "unreadable"} {
		t.Run(tc, func(t *testing.T) {
			bunHome(t, "", time.Time{})
			stubPlatform(t, "linux", "amd64", false)
			dir := filepath.Join(appdir.Cache(), "bun", BunVersion)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			saved := savedX64Bun(t)
			if err := os.WriteFile(filepath.Join(dir, bunExe()), saved, 0o755); err != nil {
				t.Fatal(err)
			}
			named := filepath.Join(dir, magpieBun())
			switch tc {
			case "damaged":
				if err := os.WriteFile(named, []byte("not an ELF"), 0o755); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if err := os.Mkdir(named, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			offline := heldBunReleases(t, nil, nil, true)
			stubPlatform(t, "linux", "arm64", false)
			if HasBun() {
				t.Fatal("arm64 took an x86-64 download")
			}
			moved := filepath.Join(appdir.Runtime("bun"), BunVersion)
			bare := filepath.Join(moved, bunExe())
			if b, err := os.ReadFile(bare); err != nil || !bytes.Equal(b, saved) {
				t.Fatalf("arm64 changed the old download: %v", err)
			}
			stubPlatform(t, "linux", "amd64", false)
			if tc != "bare" {
				if HasBun() {
					t.Fatal("replaced or accepted an unreadable magpie-bun")
				}
				if _, err := os.Stat(bare); err != nil {
					t.Fatal(err)
				}
				return
			}
			got, err := Bun(context.Background())
			if err != nil || got != filepath.Join(moved, magpieBun()) || offline.Load() != 0 {
				t.Fatalf("offline Bun = %q, %v, downloads=%d", got, err, offline.Load())
			}
			if b, err := os.ReadFile(got); err != nil || !bytes.Equal(b, saved) {
				t.Fatalf("renamed download: %v", err)
			}
			if _, err := os.Stat(bare); !os.IsNotExist(err) {
				t.Fatalf("kept the old name: %v", err)
			}
		})
	}
}
