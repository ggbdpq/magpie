package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// A ChatGPT turn goes as Codex's client sends it (openai/codex
// codex-rs/http-client/src/request.rs: zstd level 3, Content-Encoding:
// zstd), and only a turn: CodexBase's /responses, POSTed, not already
// encoded. Anything else is left as it was.
func TestCodexCompressed(t *testing.T) {
	t.Cleanup(CodexZstdForTests(true))
	was := CodexBase
	CodexBase = "https://chatgpt.example/backend-api/codex"
	t.Cleanup(func() { CodexBase = was })
	body := bytes.Repeat([]byte(`{"model":"gpt-6-luna","input":"the same words again "}`), 20000)

	req, _ := http.NewRequest("POST", CodexBase+"/responses", bytes.NewReader(body))
	n := CodexCompressed(req, body)
	wire, _ := io.ReadAll(req.Body)
	if req.Header.Get("Content-Encoding") != "zstd" || n != len(wire) || req.ContentLength != int64(n) || n >= len(body)/10 {
		t.Fatalf("sent %d of %d bytes as %q, Content-Length %d", n, len(body), req.Header.Get("Content-Encoding"), req.ContentLength)
	}
	d, _ := zstd.NewReader(nil)
	defer d.Close()
	if out, err := d.DecodeAll(wire, nil); err != nil || !bytes.Equal(out, body) {
		t.Fatalf("decoded %d bytes, err %v", len(out), err)
	}
	again, _ := req.GetBody()
	if b, _ := io.ReadAll(again); !bytes.Equal(b, wire) {
		t.Error("GetBody gives another body")
	}

	for _, u := range []string{CodexBase + "/responses/compact", CodexBase + "/models", "https://api.openai.com/v1/responses", "http://127.0.0.1:1/backend-api/codex/responses"} {
		req, _ := http.NewRequest("POST", u, bytes.NewReader(body))
		if n := CodexCompressed(req, body); n != len(body) || req.Header.Get("Content-Encoding") != "" {
			t.Errorf("%s compressed", u)
		}
	}
	req, _ = http.NewRequest("POST", CodexBase+"/responses", bytes.NewReader(body))
	req.Header.Set("Content-Encoding", "gzip")
	if n := CodexCompressed(req, body); n != len(body) || req.Header.Get("Content-Encoding") != "gzip" {
		t.Error("an encoded body encoded again")
	}
}

func compressedCodexRequest(ctx context.Context, body []byte) *http.Request {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, CodexBase+"/responses", nil)
	CodexCompressed(req, body)
	return req
}

// One inbound request reuses only an exactly unchanged final body. A changed
// body replaces the one entry, another inbound request starts empty, and
// sharing immutable bytes doesn't share the position of either body reader.
func TestCodexCompressedRequestReuse(t *testing.T) {
	t.Cleanup(CodexZstdForTests(true))
	was := CodexBase
	CodexBase = "https://chatgpt.example/backend-api/codex"
	t.Cleanup(func() { CodexBase = was })
	body := bytes.Repeat([]byte(`{"model":"gpt-6-luna","input":"some text "}`), 2000)
	changed := bytes.Clone(body)
	changed[len(changed)/2]++

	run := func() []*http.Request {
		var sent []*http.Request
		h := CodexZstdRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, b := range [][]byte{body, body, changed, body} {
				sent = append(sent, compressedCodexRequest(r.Context(), b))
			}
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/codex/responses", nil))
		return sent
	}
	first := run()
	wire := func(r *http.Request) []byte { return r.Body.(*sentBody).b }
	firstWire := wire(first[0])
	if len(first) != 4 || len(firstWire) == 0 || &firstWire[0] != &wire(first[1])[0] {
		t.Fatal("an unchanged body didn't reuse its encoding within the inbound request")
	}
	if &firstWire[0] == &wire(first[2])[0] || &firstWire[0] == &wire(first[3])[0] {
		t.Error("a changed body, or the original after it, reused a stale encoding")
	}
	for i, want := range [][]byte{body, body, changed, body} {
		got, err := io.ReadAll(first[i].Body)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := zstd.NewReader(nil)
		plain, err := d.DecodeAll(got, nil)
		d.Close()
		if err != nil || !bytes.Equal(plain, want) {
			t.Errorf("request %d decoded to the wrong body: %v", i, err)
		}
	}
	second := run()
	if &firstWire[0] == &wire(second[0])[0] {
		t.Error("two inbound requests shared a compression cache")
	}
}

// The one-entry cache is safe when branches of an inbound request finish
// together. Even when concurrent misses encode, every request gets the bytes
// for its own complete body.
func TestCodexCompressedRequestConcurrent(t *testing.T) {
	t.Cleanup(CodexZstdForTests(true))
	var ctx context.Context
	h := CodexZstdRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ctx = r.Context() }))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/codex/responses", nil))
	bodies := make([][]byte, 8)
	sent := make([]*http.Request, len(bodies))
	var wg sync.WaitGroup
	for i := range bodies {
		bodies[i] = bytes.Repeat([]byte(fmt.Sprintf("turn %d ", i)), 10000)
		wg.Add(1)
		go func() {
			defer wg.Done()
			sent[i] = compressedCodexRequest(ctx, bodies[i])
		}()
	}
	wg.Wait()
	for i, req := range sent {
		wire, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := zstd.NewReader(nil)
		plain, err := d.DecodeAll(wire, nil)
		d.Close()
		if err != nil || !bytes.Equal(plain, bodies[i]) {
			t.Errorf("concurrent request %d got another body's encoding: %v", i, err)
		}
	}
}

// BenchmarkCodexCompressedRetries measures both the avoided work on an
// unchanged retry and the cache-comparison cost when every retry changes.
func BenchmarkCodexCompressedRetries(b *testing.B) {
	b.Cleanup(CodexZstdForTests(true))
	was := CodexBase
	CodexBase = "https://chatgpt.example/backend-api/codex"
	b.Cleanup(func() { CodexBase = was })
	for _, size := range []int{64 << 10, 1 << 20, 8 << 20} {
		body := make([]byte, size)
		copy(body, `{"model":"gpt-6-luna","input":"`)
		for i := len(`{"model":"gpt-6-luna","input":"`); i < size-2; i++ {
			body[i] = "the quick brown fox jumps over the lazy dog "[i%44]
		}
		copy(body[size-2:], `"}`)
		for _, changed := range []bool{false, true} {
			mode := "unchanged"
			if changed {
				mode = "changed"
			}
			for _, reuse := range []bool{false, true} {
				b.Run(fmt.Sprintf("%dKiB/%s/reuse=%v", size>>10, mode, reuse), func(b *testing.B) {
					ctx := context.Background()
					if reuse {
						h := CodexZstdRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ctx = r.Context() }))
						h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/codex/responses", nil))
					}
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						turn := body
						if changed {
							turn = bytes.Clone(body)
							turn[len(turn)/2] = byte(i)
						}
						compressedCodexRequest(ctx, turn)
					}
				})
			}
		}
	}
}

// Large turns stay within Codex's client's 2 MiB window. The repeated
// image is farther back than 4 MiB, as inline screenshots in a history
// can be, so the encoder's default 8 MiB window would reach it.
func TestCodexCompressedLargeImageTurn(t *testing.T) {
	t.Cleanup(CodexZstdForTests(true))
	img := image.NewGray(image.Rect(0, 0, 2048, 2048))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Uint64())
	}
	var encoded bytes.Buffer
	pngEncoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := pngEncoder.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	imageURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
	body, err := json.Marshal(map[string]any{
		"model": "gpt-6.1-sol", "stream": true, "store": false,
		"input": []any{
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "input_text", "text": "Inspect this screenshot."},
				map[string]any{"type": "input_image", "image_url": imageURL},
			}},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "output_text", "text": strings.Repeat("The screenshot shows a test pattern. ", 4000)},
			}},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "input_text", "text": "Compare it with this screenshot."},
				map[string]any{"type": "input_image", "image_url": imageURL},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= 8<<20 || !json.Valid(body) {
		t.Fatalf("fixture must be valid JSON larger than 8 MiB, got %d bytes", len(body))
	}
	req, err := http.NewRequest("POST", CodexBase+"/responses", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	CodexCompressed(req, body)
	wire, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer req.Body.Close()
	var header zstd.Header
	if err := header.Decode(wire); err != nil {
		t.Fatal(err)
	}
	window := header.WindowSize
	if header.SingleSegment {
		window = header.FrameContentSize
	}
	if window > 2<<20 {
		t.Errorf("zstd frame window = %d bytes, want at most 2 MiB", window)
	}
	d, err := zstd.NewReader(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if out, err := d.DecodeAll(wire, nil); err != nil || !bytes.Equal(out, body) {
		t.Fatalf("decoded %d bytes, want original %d bytes, err %v", len(out), len(body), err)
	}
}

// The warm-up "hi" is a turn as Codex's are, and goes compressed too.
func TestCodexWarmGoesZstd(t *testing.T) {
	t.Cleanup(CodexZstdForTests(true))
	var enc string
	var got map[string]any
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc = r.Header.Get("Content-Encoding")
		d, _ := zstd.NewReader(r.Body)
		defer d.Close()
		json.NewDecoder(d).Decode(&got)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n")
	}))
	defer fake.Close()
	was := CodexBase
	CodexBase = fake.URL + "/backend-api/codex"
	t.Cleanup(func() { CodexBase = was })

	if err := warmCodex(context.Background(), func(context.Context, *http.Request, []byte) error { return nil }, "gpt-6-luna", ""); err != nil {
		t.Fatal(err)
	}
	if enc != "zstd" || got["model"] != "gpt-6-luna" || got["input"] == nil {
		t.Fatalf("warmed %q: %v", enc, got)
	}
}

// The encoder's coders and their histories live as long as the process, so
// how many it keeps is set by magpie, not by the machine's cores: 28 turns
// of 1 MiB at once on 16 cores held ~96 MB with the library's default of a
// coder per core.
func TestCodexZstdHoldsLittle(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(16))
	var b bytes.Buffer
	for i := 0; b.Len() < 1<<20; i++ {
		b.WriteString(`{"role":"user","content":"line `)
		b.WriteString(strings.Repeat("x", i*7919%61))
		b.WriteString(`"},`)
	}
	src := b.Bytes()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	z := newCodexZstd()
	var wg sync.WaitGroup
	for range 28 {
		wg.Add(1)
		go func() { defer wg.Done(); z.EncodeAll(src, nil) }()
	}
	wg.Wait()
	runtime.GC()
	runtime.ReadMemStats(&after)
	if held := int64(after.HeapInuse) - int64(before.HeapInuse); held > 24<<20 {
		t.Fatalf("the encoder holds %d MB after 28 turns at once", held>>20)
	}
	runtime.KeepAlive(z)
}
