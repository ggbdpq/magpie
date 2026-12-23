package lastgood

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file edited by hand that doesn't parse is left as it is; one a crash
// left empty or zeroed is kept aside and written over, as Keep does.
func TestKeepEditedLeavesAnEdit(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.json")
	os.WriteFile(Bak(p), []byte(`{"a":1}`), 0o600)
	for name, b := range map[string][]byte{"slip": []byte(`{"a":1,}`), "cut": []byte(`{"a":`), "zeros-and-text": append(make([]byte, 4), 'x')} {
		os.WriteFile(p, b, 0o600)
		oldEnough(t, p)
		err := KeepEdited(p, JSON, 0o600)
		if !errors.Is(err, ErrEdited) {
			t.Errorf("%s: %v", name, err)
		}
		if got, _ := os.ReadFile(p); !bytes.Equal(got, b) {
			t.Errorf("%s: changed", name)
		}
		if kept, _ := filepath.Glob(p + ".bad-*"); len(kept) != 0 {
			t.Errorf("%s: kept aside as for a write: %v", name, kept)
		}
	}
	for name, b := range map[string][]byte{"zeroed": make([]byte, 64), "blank": []byte(" \n"), "bom": []byte("\xef\xbb\xbf \n"), "good": []byte(`{"a":2}`)} {
		os.WriteFile(p, b, 0o600)
		oldEnough(t, p)
		if err := KeepEdited(p, JSON, 0o600); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	os.Remove(p)
	if err := KeepEdited(p, JSON, 0o600); err != nil {
		t.Errorf("not there: %v", err)
	}
}

// A file being rewritten in place by another tool — truncate, then a
// write, as Python's open(p, "w") and a shell's > do — reads mid-write as
// an edit would: not empty, not zeroed, its first bytes already there. It
// is waited out, not taken for someone's edit: the save goes on and the
// rewrite's own bytes become the backup (#5762).
func TestKeepEditedWaitsOutARewrite(t *testing.T) {
	p := setup(t)
	good := []byte(`{"providers":true}` + "\n")
	if err := os.WriteFile(p, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Bak(p), []byte(`{"stale":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_TRUNC, 0o600) // the truncate of a rewrite in place
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte(`{"prov`)) // the rewrite's first bytes: an "edit" so far
	f.Close()
	go func() { // the rewrite finishes, a few milliseconds behind the truncate
		time.Sleep(30 * time.Millisecond)
		w, err := os.OpenFile(p, os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		w.Write(good)
		w.Close()
	}()
	if err := KeepEdited(p, JSON, 0o600); err != nil {
		t.Fatalf("a file being rewritten taken for an edit: %v", err)
	}
	if b, _ := os.ReadFile(Bak(p)); !bytes.Equal(b, good) {
		t.Fatalf("the backup is %q, not the rewrite's own %q", b, good)
	}
	if kept, _ := filepath.Glob(p + ".bad-*"); len(kept) != 0 {
		t.Fatalf("the gap file kept aside: %v", kept)
	}
}
