package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// Podwarden, #9071: a reply cut at the describer's output limit was used
// as a whole one — askVisionWith never read finish_reason, so the cut
// text was kept and saved for restarts, and went on wrapped in "[End of
// the image's description]", no way for the model reading it to tell. A
// reply whose finish_reason is length says it was cut, and isn't kept or
// saved: the next request asks again.
func TestVisionCutAtTheOutputLimitIsntKept(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var asks int
	bodies := map[string][]string{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		model := modelOf(body)
		mu.Lock()
		bodies[model] = append(bodies[model], string(body))
		if strings.HasSuffix(model, "eye") {
			asks++
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(model, "eye") {
			io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"A red square with the word HEL"},"finish_reason":"length"}]}`)
			return
		}
		io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "probe", Name: "Probe", Chat: up.URL + "/v1", Key: "key", Models: []string{"text", "eye"}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("probe", up.URL+"/v1", []catalog.Model{
		{ID: "text", ImageInput: imageInputBool(false)},
		{ID: "eye", Images: true, ImageInput: imageInputBool(true)},
	}); err != nil {
		t.Fatal(err)
	}
	s := New()
	img := `{"model":"probe/text","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image_url","image_url":{"url":"data:image/png;base64,aGVsbG8="}}]}]}`
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(img)))
		if rec.Code != 200 {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	sent := strings.Join(bodies["text"], "\n")
	if !strings.Contains(sent, "A red square with the word HEL") {
		t.Errorf("the cut text never reached the reader: %s", sent)
	}
	if !strings.Contains(sent, "was cut") {
		t.Errorf("the reader can't tell the description was cut: %s", sent)
	}
	if asks != 2 {
		t.Errorf("the cut description was kept: the describer was asked %d times, want 2 (asked again)", asks)
	}
	saved, err := os.ReadFile(filepath.Join(settings.Dir(), "vision-cache.jsonl"))
	if err == nil && strings.Contains(string(saved), "A red square with the word HEL") {
		t.Errorf("the cut description was saved for restarts: %s", saved)
	}
}
