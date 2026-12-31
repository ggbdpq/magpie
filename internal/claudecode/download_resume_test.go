package claudecode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/netproxy"
)

func resumeBody() []byte {
	body := make([]byte, 256<<10)
	for i := range body {
		body[i] = byte(i * 13)
	}
	return body
}

func resumeRelease(body []byte, url string) Release {
	sum := sha256.Sum256(body)
	return Release{Version: "2.1.287", URL: url, Size: int64(len(body)), Checksum: hex.EncodeToString(sum[:])}
}

func cutHTTP1(w http.ResponseWriter) {
	w.(http.Flusher).Flush()
	conn, _, _ := w.(http.Hijacker).Hijack()
	conn.Close()
}

func rangeFrom(r *http.Request) int {
	from, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Range"), "bytes="), "-"))
	return from
}

// Only bytes written by this download are gone on with. The build is renamed
// into place after the resumed bytes, the prefix included, pass the manifest's
// size and SHA-256.
func TestInstallResumesSameDownload(t *testing.T) {
	body := resumeBody()
	const cut = 100 << 10
	var ranges []string
	tries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries++
		ranges = append(ranges, r.Header.Get("Range"))
		if tries == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:cut])
			cutHTTP1(w)
			return
		}
		from := rangeFrom(r)
		if from == 0 {
			from = cut // the old retry didn't ask, but still gets a 206
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(body[from:])
	}))
	defer srv.Close()

	root := t.TempDir()
	var told int64
	exe, err := installIn(context.Background(), root, resumeRelease(body, srv.URL), func(n int64) { told = n })
	if err != nil {
		t.Fatalf("installIn: %v (ranges %q)", err, ranges)
	}
	if want := []string{"", "bytes=102400-"}; !slices.Equal(ranges, want) {
		t.Fatalf("ranges = %q, want %q", ranges, want)
	}
	if got, err := os.ReadFile(exe); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("kept %d bytes (%v), want the release's %d", len(got), err, len(body))
	}
	if told != int64(len(body)) {
		t.Errorf("last progress = %d, want %d", told, len(body))
	}
	if _, err := os.Stat(exe + partSuffix + strconv.Itoa(os.Getpid())); !os.IsNotExist(err) {
		t.Errorf("temporary download remains after rename: %v", err)
	}
}

// A host that ignores Range sends the whole build. The prefix is written over,
// not left in front of it.
func TestDownloadRangeIgnoredStartsWhole(t *testing.T) {
	body := resumeBody()
	const cut = 100 << 10
	var ranges []string
	tries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries++
		ranges = append(ranges, r.Header.Get("Range"))
		if tries == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:cut])
			cutHTTP1(w)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Write(body)
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "claude")
	if err := download(context.Background(), resumeRelease(body, srv.URL), path, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"", "bytes=102400-"}; !slices.Equal(ranges, want) {
		t.Fatalf("ranges = %q, want %q", ranges, want)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, body) {
		t.Fatalf("file has %d bytes, want %d", len(got), len(body))
	}
}

// A 206 is appended only when all of Content-Range agrees with the open-ended
// Range asked for. An incompatible answer is closed and the build asked for
// whole, never laid after the prefix.
func TestDownloadBadContentRangeStartsWhole(t *testing.T) {
	body := resumeBody()
	const cut = 100 << 10
	for _, tc := range []struct {
		name  string
		value string
	}{
		{"wrong start", fmt.Sprintf("bytes %d-%d/%d", cut+1, len(body)-1, len(body))},
		{"wrong end", fmt.Sprintf("bytes %d-%d/%d", cut, len(body)-2, len(body))},
		{"wrong total", fmt.Sprintf("bytes %d-%d/%d", cut, len(body)-1, len(body)+1)},
		{"malformed", fmt.Sprintf("bytes NaN-NaN/%d", len(body))},
		{"missing", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ranges []string
			tries := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				tries++
				ranges = append(ranges, r.Header.Get("Range"))
				switch tries {
				case 1:
					w.Header().Set("Content-Length", strconv.Itoa(len(body)))
					w.Write(body[:cut])
					cutHTTP1(w)
				case 2:
					if tc.value != "" {
						w.Header().Set("Content-Range", tc.value)
					}
					w.WriteHeader(http.StatusPartialContent)
					w.Write(body[cut:])
				default:
					w.Write(body)
				}
			}))
			defer srv.Close()

			path := filepath.Join(t.TempDir(), "claude")
			if err := download(context.Background(), resumeRelease(body, srv.URL), path, nil); err != nil {
				t.Fatalf("download: %v (ranges %q)", err, ranges)
			}
			if want := []string{"", "bytes=102400-", ""}; !slices.Equal(ranges, want) {
				t.Fatalf("ranges = %q, want %q", ranges, want)
			}
			if got, _ := os.ReadFile(path); !bytes.Equal(got, body) {
				t.Fatalf("file has %d bytes, want the whole build", len(got))
			}
		})
	}
}

// A file already at the temporary name isn't a prefix this download received,
// even when its first connection fails before any response. Neither try may
// resume from it.
func TestDownloadDoesNotResumeAnOldPart(t *testing.T) {
	body := resumeBody()
	var ranges []string
	tries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries++
		ranges = append(ranges, r.Header.Get("Range"))
		if tries == 1 {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		w.Write(body)
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(path, bytes.Repeat([]byte("stale"), 100), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := download(context.Background(), resumeRelease(body, srv.URL), path, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"", ""}; !slices.Equal(ranges, want) {
		t.Fatalf("ranges = %q, want no resume of an old file", ranges)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, body) {
		t.Fatalf("file has %d bytes, want %d", len(got), len(body))
	}
}

// Resuming doesn't turn a bad remainder into an installed build. installIn
// removes the temporary file and never renames it over the final name.
func TestInstallResumedBytesAreStillChecked(t *testing.T) {
	body := resumeBody()
	const cut = 100 << 10
	tries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries++
		if tries == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:cut])
			cutHTTP1(w)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", cut, len(body)-1, len(body)))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(bytes.Repeat([]byte("x"), len(body)-cut))
	}))
	defer srv.Close()

	root := t.TempDir()
	_, err := installIn(context.Background(), root, resumeRelease(body, srv.URL), nil)
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("err = %v, want the manifest checksum failure", err)
	}
	exe := filepath.Join(root, "2.1.287", exeName(runtime.GOOS))
	if _, err := os.Stat(exe); !os.IsNotExist(err) {
		t.Errorf("bad build was installed: %v", err)
	}
	left, _ := filepath.Glob(filepath.Join(root, "2.1.287", "*"+partSuffix+"*"))
	if len(left) != 0 {
		t.Errorf("temporary files remain: %v", left)
	}
}

// Cancellation while the resumed response is pending stays cancellation; no
// partial response is installed or left under the temporary name.
func TestInstallCancelWhileResuming(t *testing.T) {
	body := resumeBody()
	const cut = 100 << 10
	tries := 0
	resuming := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries++
		if tries == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:cut])
			cutHTTP1(w)
			return
		}
		close(resuming)
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-resuming
		cancel()
	}()
	root := t.TempDir()
	_, err := installIn(ctx, root, resumeRelease(body, srv.URL), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context cancellation", err)
	}
	exe := filepath.Join(root, "2.1.287", exeName(runtime.GOOS))
	if _, err := os.Stat(exe); !os.IsNotExist(err) {
		t.Errorf("cancelled build was installed: %v", err)
	}
	left, _ := filepath.Glob(filepath.Join(root, "2.1.287", "*"+partSuffix+"*"))
	if len(left) != 0 {
		t.Errorf("temporary files remain: %v", left)
	}
}

// The real HTTP/2-to-HTTP/1 retry carries Range too: the HTTP/2 stream resets
// after 100KB, and the HTTP/1.1 answer supplies exactly the rest.
func TestDownloadBrokenOverHTTP2ResumesOverHTTP1(t *testing.T) {
	body := resumeBody()
	var asked []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Proto+" "+r.Header.Get("Range"))
		from := rangeFrom(r)
		if r.ProtoMajor == 2 {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:100<<10])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(body[from:])
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ForceAttemptHTTP2 = true
	tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	old := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: netproxy.Dispatch(tr)}
	t.Cleanup(func() { http.DefaultClient = old; tr.CloseIdleConnections() })

	path := filepath.Join(t.TempDir(), "claude")
	if err := download(context.Background(), resumeRelease(body, srv.URL), path, nil); err != nil {
		t.Fatalf("download: %v (asked %q)", err, asked)
	}
	want := []string{"HTTP/2.0 ", "HTTP/1.1 bytes=102400-"}
	if !slices.Equal(asked, want) {
		t.Fatalf("asked %q, want %q", asked, want)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, body) {
		t.Fatalf("file has %d bytes, want %d", len(got), len(body))
	}
}
