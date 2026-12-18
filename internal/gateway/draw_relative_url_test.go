package gateway

// #10613: a vendor answers its images API with a site-relative URL, a path
// without its origin ("/api/v1/gallery/media/example.png"), and the image
// that was drawn, and paid for, can't be had — FetchImage refuses what
// isn't an http(s) URL — while the vendor serves the picture at that very
// path, and drawing again charges again. The answer's URLs are read
// against the endpoint the drawing went to, so a site-relative one names
// the vendor's own host.

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// A site-relative URL in an images answer is read against the endpoint the
// drawing went to; an absolute one comes as it came, and so does one whose
// endpoint reads as nothing (the download then says why it can't).
func TestImagesAnswerSiteRelativeURLIsResolvedToTheVendor(t *testing.T) {
	p := provider.Provider{ID: "art", Name: "Art", Chat: "https://vendor.example/v1", Key: "key"}
	at := "https://vendor.example/v1/images/generations"
	d, _, err := readImagesAnswer(p, at, []byte(`{"created":1,"data":[{"url":"/api/v1/gallery/media/example.png"},{"url":"https://elsewhere.example/pic.png"}]}`), 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Images) != 2 {
		t.Fatalf("images: %+v", d.Images)
	}
	if got, want := d.Images[0].URL, "https://vendor.example/api/v1/gallery/media/example.png"; got != want {
		t.Fatalf("the vendor's site-relative URL stayed %q, want %q", got, want)
	}
	if got, want := d.Images[1].URL, "https://elsewhere.example/pic.png"; got != want {
		t.Fatalf("an absolute URL was changed, to %q", got)
	}
	d, _, err = readImagesAnswer(p, "not a URL", []byte(`{"created":1,"data":[{"url":"/api/v1/gallery/media/example.png"}]}`), 200)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Images[0].URL; got != "/api/v1/gallery/media/example.png" {
		t.Fatalf("an endpoint that isn't one changed the URL, to %q", got)
	}
}

// The image MCP draws, the vendor answers the picture's site-relative URL,
// and the picture comes: read at the vendor's own host, as it serves it
// there (#10613). The test's vendor is on this computer, which nothing but
// the user's own fetchPrivate lets a download reach.
func TestImageMCPResolvesSiteRelativeURLAgainstTheVendor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/images/generations":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"created":1,"data":[{"url":"/api/v1/gallery/media/example.png"}],"usage":{"input_tokens":7,"output_tokens":100}}`)
		case r.URL.Path == "/api/v1/gallery/media/example.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	fresh(t)
	if err := provider.Save(provider.Provider{ID: "art", Name: "Art", Chat: srv.URL + "/v1", Key: "key", Models: []string{"text", "gpt-image-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("art", srv.URL+"/v1", []catalog.Model{{ID: "text"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	t.Cleanup(s.imageStore.running.Wait)
	allowPrivate(t, "127.0.0.1")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	h := lanGuard(s.Handler())
	readMCP(t, imagePost(h, "127.0.0.1:5000", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`))
	m := readImageReply(t, imagePost(h, "127.0.0.1:5000", imageToolCall(GenerateImageTool, map[string]any{"prompt": "a magpie", "size": "1024x1024", "complexity": "low"})))
	if m.Result.IsError {
		t.Fatalf("the drawn image couldn't be had from the vendor's site-relative URL: %s", m.Result.Content[0].Text)
	}
	if len(m.Result.Content) != 2 {
		t.Fatalf("content: %+v", m.Result.Content)
	}
	img := m.Result.Content[1]
	if img.Type != "image" || img.Data != base64.StdEncoding.EncodeToString(pngBytes) {
		t.Fatalf("image: %+v", img)
	}
}
