package sessions

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/dirent"
)

// #11852: each poll asked after every database and WAL separately,
// including the WALs that didn't exist. Count those requests with Go's
// own file log, not a timer or a hook in the reader.
func TestAgyCompanionStats(t *testing.T) {
	if os.Getenv("MAGPIE_TEST_AGY_STATS") != "" {
		setup(t)
		for j, root := range []string{AgyDir(), agyAcpDir()} {
			for i := range 8 {
				id := fmt.Sprintf("session-%d", i)
				writeFile(t, filepath.Join(root, "brain", id, ".system_generated", "logs", "transcript_full.jsonl"), "line")
				writeFile(t, filepath.Join(root, "conversations", id+".db"), strings.Repeat("db", j+1))
			}
		}
		for range 2 {
			calls, files := agyCallFiles(), agyFiles()
			if len(calls) != 16 || len(files) != 16 {
				t.Fatalf("calls %d, sessions %d, want 16 of each", len(calls), len(files))
			}
			for _, f := range calls {
				want := int64(6)
				if strings.HasPrefix(f.path, agyAcpDir()) {
					want = 8
				}
				if f.size != want {
					t.Fatalf("%s size %d, want %d with database", f.path, f.size, want)
				}
			}
			for _, f := range files {
				want := ":2"
				if strings.HasPrefix(f.path, agyAcpDir()) {
					want = ":4"
				}
				if f.size != 4 || !strings.HasSuffix(f.m().rev, want) {
					t.Fatalf("%s size %d rev %q, want transcript and database revision", f.path, f.size, f.m().rev)
				}
			}
		}
		return
	}
	dir := t.TempDir()
	if entries, ok := dirent.Stats(dir); ok {
		entries.Done(dir)
	} else {
		t.Skip("no bulk listing on this filesystem")
	}
	log := filepath.Join(dir, "files")
	cmd := exec.Command(os.Args[0], "-test.run=^TestAgyCompanionStats$", "-test.testlogfile="+log)
	cmd.Env = append(os.Environ(), "MAGPIE_TEST_AGY_STATS=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var transcripts, companions int
	for line := range strings.SplitSeq(string(b), "\n") {
		if !strings.HasPrefix(line, "stat ") {
			continue
		}
		if strings.HasSuffix(line, "transcript_full.jsonl") {
			transcripts++
		}
		if strings.Contains(filepath.ToSlash(line), "/conversations/session-") {
			companions++
		}
	}
	t.Logf("individual stats: %d transcripts, %d databases/WALs", transcripts, companions)
	if transcripts == 0 || companions != 0 {
		t.Fatalf("stat calls: %d transcripts, %d databases/WALs; want no individual database or WAL stats", transcripts, companions)
	}
}

func TestAgyCompanionChanges(t *testing.T) {
	setup(t)
	at := time.Unix(1720000000, 0)
	db := filepath.Join(AgyDir(), "conversations", "a.db")
	wal := db + "-wal"
	for _, id := range []string{"a", "b"} {
		path := filepath.Join(AgyDir(), "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
		writeFile(t, path, "line")
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	check := func(size int64, when time.Time, rev string) {
		t.Helper()
		calls, files := agyCallFiles(), agyFiles()
		if len(calls) != 2 || len(files) != 2 {
			t.Fatalf("calls %d, sessions %d, want two of each", len(calls), len(files))
		}
		f := calls[0]
		if f.size != size || !f.mod.Time().Equal(when) || files[0].m().rev != rev {
			t.Fatalf("size %d at %v rev %q, want %d at %v rev %q", f.size, f.mod.Time(), files[0].m().rev, size, when, rev)
		}
	}
	check(4, at, "")
	writeFile(t, db, "db")
	writeFile(t, wal, "wal")
	later := at.Add(time.Minute)
	for path, stamp := range map[string]time.Time{db: at, wal: later} {
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	check(9, later, fmt.Sprintf("\x00%d:2\x00%d:3", at.UnixNano(), later.UnixNano()))
	if err := os.Remove(wal); err != nil {
		t.Fatal(err)
	}
	dbRev := fmt.Sprintf("\x00%d:2", at.UnixNano())
	check(6, at, dbRev)
	target := filepath.Join(t.TempDir(), "other.db")
	if err := os.Rename(db, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, db); err != nil {
		t.Logf("not checking links: %v", err)
		return
	}
	check(6, at, dbRev)
}

// A successful listing has names as stored, not necessarily as the
// transcript spells them. An unsuccessful one says nothing at all.
func TestAgyCompanionFallback(t *testing.T) {
	setup(t)
	dir := filepath.Join(AgyDir(), "conversations")
	for _, id := range []string{"a", "B"} {
		writeFile(t, filepath.Join(AgyDir(), "brain", id, ".system_generated", "logs", "transcript_full.jsonl"), "x")
	}
	writeFile(t, filepath.Join(dir, "A.DB"), "first")
	writeFile(t, filepath.Join(dir, "b.db"), "second")
	check := func() {
		t.Helper()
		fs := agyCallFiles()
		if len(fs) != 2 {
			t.Fatalf("got %d transcripts, want two", len(fs))
		}
		for _, f := range fs {
			want := int64(1)
			if fi, err := os.Stat(agyConversationDB(f.path)); err == nil {
				want += fi.Size()
			}
			if f.size != want {
				t.Errorf("%s size %d, want %d as Stat sees it", f.path, f.size, want)
			}
		}
	}
	check()
	if err := os.Chmod(dir, 0111); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0755)
	check()
}
