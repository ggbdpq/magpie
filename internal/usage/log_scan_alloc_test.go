package usage

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

// Most lines need no copy, even on the first scan for reported calls.
// The last complete line must survive the next read filling the buffer.
func TestLogScansReuseLines(t *testing.T) {
	reportedHome(t)
	const n = 4096
	last := []byte("{\"source\":\"reported\",\"rid\":\"last\"}\r\n")
	data := bytes.Repeat([]byte("{\"agent\":\"codex\"}\n"), n)
	data = append(data, last...)
	data = append(data, bytes.Repeat([]byte("x"), 70<<10)...)
	if err := os.MkdirAll(filepath.Dir(Path()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), data, 0600); err != nil {
		t.Fatal(err)
	}
	check := func(name string, scan func()) {
		t.Helper()
		if got := testing.AllocsPerRun(3, scan); got >= n {
			t.Errorf("%s: %.0f allocations for %d ordinary lines", name, got, n)
		}
	}
	var gz []byte
	check("backup", func() {
		var count int
		var err error
		gz, count, err = LogBackup()
		if err != nil || count != n+1 {
			t.Fatalf("backup: %d lines, %v", count, err)
		}
	})
	check("restore", func() {
		if added, err := MergeLog(gz); err != nil || added != 0 {
			t.Fatalf("restore: added %d, %v", added, err)
		}
	})
	reported.ingest.Lock()
	defer reported.ingest.Unlock()
	check("reported", func() {
		reported.path = ""
		if err := catchUpReported(Path()); err != nil {
			t.Fatal(err)
		}
		if !reported.rids["last"] || reported.mark.last != sha256.Sum256(last) {
			t.Fatal("lost the last complete reported line before a partial one")
		}
	})
}
