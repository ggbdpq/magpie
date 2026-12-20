package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// sky121666 on #9560: a Google provider (AI Studio key) set to Select none
// (Usage only) serves no chat model, yet its image model is listed by
// GET /v1/models?kind=image as google/models/gemini-nano-banana-3. Asked
// on the Gemini API's own route (/v1beta/models/{model}:generateContent)
// it was 404 "magpie knows no model" — Resolve refuses a provider/model of
// a Select none provider (#1818) — and on the native route 403 "serves no
// chat model through the native route", though the model is a drawer, not
// a chat model. The images route already draws with an image model of a
// key kept for images (resolveDrawing, netube99 on X), and the retrieval
// routes serve a listed embedding or rerank one (#8301); the Gemini route
// serves its drawers the same way, and native passes their
// generateContent on. Select none still serves no chat model, on /v1beta
// or native.
func TestSelectNoneGeminiImageModelServedOnV1Beta(t *testing.T) {
	fresh(t)
	var mu syncedPaths
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.add(r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery, string(body))
		// magpie asks every Gemini turn as a stream, and reads one; a
		// Gemini-route ask of a provider with a chat base is translated
		// onto that chat base (usable puts it first), which answers in
		// chat completions' own stream shape
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			io.WriteString(w, sse(
				`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"drawn"}}]}`,
				`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1}}`,
				`data: [DONE]`))
			return
		}
		io.WriteString(w, geminiSSE("drawn"))
	}))
	defer up.Close()
	// the reporter's: Google kept for its image models alone (Select none);
	// its fetched list names the image model as AI Studio's does, with
	// models/, beside a chat model that stays out of the drawers
	if err := provider.Save(provider.Provider{ID: "google", Name: "Google", Chat: up.URL + "/v1beta/openai", Gemini: up.URL + "/v1beta", Key: "AIza-key", NoModels: true}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("google", up.URL+"/v1beta/openai", []catalog.Model{
		{ID: "models/gemini-nano-banana-3", Draws: true},
		{ID: "gemini-3.1-pro"},
	}); err != nil {
		t.Fatal(err)
	}
	s := New()

	// the premise: the id /v1/models?kind=image lists it by
	listed := drawerObjects(httptest.NewRequest("GET", "/v1/models?kind=image", nil))
	var ids []string
	for _, o := range listed {
		ids = append(ids, o["id"].(string))
	}
	if !strings.Contains(strings.Join(ids, " "), "google/models/gemini-nano-banana-3") {
		t.Fatalf("?kind=image lists %v", ids)
	}

	for _, c := range []struct{ name, path string }{
		{"generateContent", "/v1beta/models/google/models/gemini-nano-banana-3:generateContent"},
		{"streamGenerateContent", "/v1beta/models/google/models/gemini-nano-banana-3:streamGenerateContent?alt=sse"},
	} {
		mu.reset()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", c.path, strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"a magpie"}]}]}`))
		req.Header.Set("Content-Type", "application/json")
		s.Handler().ServeHTTP(rec, req)
		asked, bodies := mu.paths(), mu.bodies()
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s (upstream asked %v)", c.name, rec.Code, rec.Body.String(), asked)
		}
		// the provider was asked for this model once, with no models/
		// doubled (GeminiModelPath), on whichever of its own endpoints
		// routing puts first
		if len(asked) != 1 || strings.Contains(asked[0], "/models/models/") ||
			!strings.Contains(asked[0], "/v1beta/") && !strings.Contains(asked[0], "/chat/completions") ||
			!strings.Contains(asked[0], "gemini-nano-banana-3") && !strings.Contains(bodies[0], "gemini-nano-banana-3") {
			t.Fatalf("%s: upstream was asked %v %q", c.name, asked, bodies)
		}
	}

	// Select none still serves no chat model on /v1beta
	mu.reset()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1beta/models/google/models/gemini-3.1-pro:generateContent", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	req.Header.Set("Content-Type", "application/json")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "magpie knows no model") || len(mu.paths()) != 0 {
		t.Fatalf("Select none served a chat model on /v1beta: %d %s (upstream asked %v)", rec.Code, rec.Body.String(), mu.paths())
	}
}

func TestSelectNoneGeminiImageModelServedOnNative(t *testing.T) {
	fresh(t)
	up := newVendorAPI(t)
	// Google kept for its image models alone (Select none): the native
	// route passes its image model's generateContent on, as it does Ark's
	// media paths for a key kept for them (#8323)
	if err := provider.Save(provider.Provider{ID: "google", Name: "Google", Chat: up.URL + "/v1beta/openai", Gemini: up.URL + "/v1beta", Key: "AIza-key", NoModels: true}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("google", up.URL+"/v1beta/openai", []catalog.Model{
		{ID: "models/gemini-nano-banana-3", Draws: true},
		{ID: "gemini-3.1-pro"},
	}); err != nil {
		t.Fatal(err)
	}
	h := nativeServe(t)
	body := `{"contents":[{"role":"user","parts":[{"text":"a magpie"}]}]}`
	for _, c := range []struct{ name, path string }{
		{"generateContent", NativePath + "google/v1beta/models/models/gemini-nano-banana-3:generateContent"},
		{"streamGenerateContent", NativePath + "google/v1beta/models/models/gemini-nano-banana-3:streamGenerateContent?alt=sse"},
	} {
		before := len(up.asked())
		rec := nativeDo(h, "POST", "http://127.0.0.1:3425"+c.path, "127.0.0.1:50000", body, "Content-Type", "application/json")
		seen := up.asked()
		if rec.Code != 201 || len(seen) <= before {
			t.Fatalf("%s: %d (asked: %v) %s", c.name, rec.Code, seen[before:], rec.Body.String())
		}
		last := seen[len(seen)-1]
		if !strings.HasPrefix(last.uri, "/v1beta/models/models/gemini-nano-banana-3:") || last.body != body {
			t.Fatalf("%s: vendor got %s %q", c.name, last.uri, last.body)
		}
	}

	// Select none still serves no chat model and no list through the
	// native route
	for _, c := range []struct{ name, method, path string }{
		{"a chat model", "POST", NativePath + "google/v1beta/models/gemini-3.1-pro:generateContent"},
		{"the model list", "GET", NativePath + "google/v1beta/models"},
	} {
		before := len(up.asked())
		rec := nativeDo(h, c.method, "http://127.0.0.1:3425"+c.path, "127.0.0.1:50000", body)
		if rec.Code != 403 || len(up.asked()) > before {
			t.Fatalf("%s through the native route: %d (asked: %v) %s", c.name, rec.Code, up.asked()[before:], rec.Body.String())
		}
	}
}

// syncedPaths is what a fake upstream was asked, for one test to read.
type syncedPaths struct {
	mu sync.Mutex
	ps []string
	bs []string
}

func (s *syncedPaths) add(p, body string) {
	s.mu.Lock()
	s.ps = append(s.ps, p)
	s.bs = append(s.bs, body)
	s.mu.Unlock()
}

func (s *syncedPaths) reset() {
	s.mu.Lock()
	s.ps, s.bs = nil, nil
	s.mu.Unlock()
}

func (s *syncedPaths) paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ps...)
}

func (s *syncedPaths) bodies() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bs...)
}
