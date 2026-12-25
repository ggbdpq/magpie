package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/davsync"
)

// The Settings page re-reads the WebDAV view when it is redrawn (the CLI
// can have changed the setup behind the window), so the endpoint must
// answer from the setup as it is on disk, never from a copy made when the
// page was first drawn. The view's keys/agents/library are what the page's
// description and the form's ticks are built from.
func TestDavsyncViewFollowsTheSetup(t *testing.T) {
	sandboxHome(t)
	mux := http.NewServeMux()
	backupRoutes(mux, folderOnly{})
	view := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/davsync", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var v map[string]any
		json.Unmarshal(w.Body.Bytes(), &v)
		return v
	}

	// off: the defaults the form's ticks would show
	if v := view(); v["on"] != false || v["keys"] != true || v["agents"] != true || v["library"] != true {
		t.Fatalf("off: %v", v)
	}

	// what `magpie webdav on … agents=no library=no` leaves (the CLI's own
	// defaults for what it isn't told: keys yes), behind the window's back
	no := false
	if err := davsync.Configure(davsync.Config{URL: "https://dav.jianguoyun.com/dav/", Passphrase: "correct horse", Keys: true, Agents: false, Library: &no}); err != nil {
		t.Fatal(err)
	}
	if v := view(); v["on"] != true || v["keys"] != true || v["agents"] != false || v["library"] != false || v["kind"] != "webdav" {
		t.Fatalf("after the CLI change: %v", v)
	}

	// what `magpie s3 on …` leaves: the same re-read, a bucket's view
	if err := davsync.Off(); err != nil {
		t.Fatal(err)
	}
	if err := davsync.Configure(davsync.Config{URL: "s3://bucket/prefix", User: "key-id", Password: "secret", Passphrase: "correct horse",
		Endpoint: "https://example.com", Region: "auto", PathStyle: true, Keys: false, Agents: true}); err != nil {
		t.Fatal(err)
	}
	if v := view(); v["on"] != true || v["kind"] != "s3" || v["endpoint"] != "https://example.com" || v["keys"] != false || v["agents"] != true {
		t.Fatalf("after an S3 change: %v", v)
	}

	// and what `magpie webdav off` leaves: off, the defaults back
	if err := davsync.Off(); err != nil {
		t.Fatal(err)
	}
	if v := view(); v["on"] != false || v["keys"] != true || v["agents"] != true || v["library"] != true {
		t.Fatalf("off again: %v", v)
	}
}

// The page goes away when the server has taken the backup but hasn't
// answered yet. The sync must still check the write and record success,
// not leave "context canceled" in the next page's status (#2680).
func TestDavsyncOutlivesPage(t *testing.T) {
	for _, action := range []string{"now", "save", "sync-previewed"} {
		t.Run(action, func(t *testing.T) {
			sandboxHome(t)
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			var size atomic.Int64
			var checked atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPut:
					n, err := io.Copy(io.Discard, r.Body)
					if err != nil || n == 0 {
						t.Errorf("reading the backup: %d bytes, %v", n, err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					size.Store(n)
					leave()
					w.WriteHeader(http.StatusCreated)
				case http.MethodHead:
					checked.Store(size.Load() > 0)
					w.Header().Set("Content-Length", strconv.FormatInt(size.Load(), 10))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			no := false
			cfg := davsync.Config{URL: server.URL + "/dav/", Passphrase: "correct horse", Library: &no, Memory: &no}
			if action != "save" {
				if err := davsync.Configure(cfg); err != nil {
					t.Fatal(err)
				}
			}
			var in any = struct{}{}
			switch action {
			case "save":
				in = cfg
			case "sync-previewed":
				p, err := davsync.Preview(ctx)
				if err != nil {
					t.Fatal(err)
				}
				in = map[string]string{"token": p.Token}
			}
			body, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			backupRoutes(mux, folderOnly{})
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/api/davsync/"+action, bytes.NewReader(body))
			mux.ServeHTTP(w, r.WithContext(ctx))
			v := davsync.Status()
			if w.Code != http.StatusOK || ctx.Err() == nil || !checked.Load() || v.Error != "" || v.Last.IsZero() {
				t.Fatalf("after the page left during PUT: HTTP %d, sent %d, checked %v, last %v, error %q", w.Code, size.Load(), checked.Load(), v.Last, v.Error)
			}
		})
	}
}
