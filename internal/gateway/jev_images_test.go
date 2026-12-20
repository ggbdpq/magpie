package gateway

// Jev (a TypeSafe System One decision model named jev-…) takes an image
// only in its assets form: a top-level `images` list — what magpie's own
// /v1/systemone passes through, and what a classifier's thumbnail would
// have to ride as — is turned away (#10469). These two hold the wire
// shape: a client's images list translated for a Jev-named decision model
// only (another dialect keeps its `images`), and a group's classifier that
// sees shown the image as an asset with the state naming it.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// jevCap is a System One API like jevUp, which also keeps every request's
// headers, so a test may hold the wire to what was sent with the body.
type jevCap struct {
	mu     sync.Mutex
	choice string
	asked  []map[string]any
	heads  []http.Header
	paths  []string
}

func (u *jevCap) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var q map[string]any
	json.Unmarshal(b, &q)
	u.mu.Lock()
	u.asked, u.heads, u.paths = append(u.asked, q), append(u.heads, r.Header.Clone()), append(u.paths, r.URL.Path)
	choice := u.choice
	u.mu.Unlock()
	if r.URL.Path != "/v1/systemone" {
		http.NotFound(w, r)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{
		"model":   "jev-1.14",
		"answers": map[string]any{"intent": map[string]any{"type": "choice", "choice": choice, "confidence": 0.9}},
		"usage":   map[string]int{"input_tokens": 10, "output_tokens": 0},
	})
}

// last is the latest request's body and headers.
func (u *jevCap) last() (map[string]any, http.Header) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.asked[len(u.asked)-1], u.heads[len(u.heads)-1]
}

// n is how many requests it was sent.
func (u *jevCap) n() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.asked)
}

func TestSystemOneJevAssetsWire(t *testing.T) {
	setHome(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	up := &jevCap{choice: noIntent}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "oc", Name: "OC", Key: "ko", Decide: srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("oc", srv.URL+"/v1", []catalog.Model{
		{ID: "jev-1.14", Context: 32000},
		{ID: "sing-vl-s1", Context: 32000},
	}); err != nil {
		t.Fatal(err)
	}
	s := New()
	call := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/systemone", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer magpie")
		req.Header.Set(SessionHeader, "decision-session")
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	png := halfClear(t, 400, 200)
	url := "data:image/png;base64," + png

	// a Jev-named model: the image goes as an asset, the state names it,
	// and the flag says the request carries one
	rec := call(`{"model":"oc/jev-1.14","state":{"message":"hi"},"images":["` + url + `"],"questions":{"intent":{"type":"choice"}}}`)
	if rec.Code != 200 {
		t.Fatalf("jev %d %s", rec.Code, rec.Body)
	}
	asked, head := up.last()
	assets, ok := asked["assets"].(map[string]any)
	if !ok {
		t.Fatalf("no assets: %v", asked)
	}
	a, ok := assets["image"].(map[string]any)
	if !ok || a["type"] != "image" || a["format"] != "png" || a["data_base64"] != png {
		t.Fatalf("asset %v", a)
	}
	st, ok := asked["state"].(map[string]any)
	if !ok || st["message"] != "hi" || st["image"] != "image" {
		t.Fatalf("state %v", st)
	}
	if _, ok := asked["images"]; ok {
		t.Fatalf("images left: %v", asked["images"])
	}
	if got := head.Get("TypeSafe-Danger-Zone-Images"); got != "true" {
		t.Fatalf("flag %q", got)
	}

	// another dialect's model keeps its images as they came, unflagged
	rec = call(`{"model":"oc/sing-vl-s1","state":{"message":"hi"},"images":["` + url + `"],"questions":{}}`)
	if rec.Code != 200 {
		t.Fatalf("sing-vl %d %s", rec.Code, rec.Body)
	}
	asked, head = up.last()
	if got := head.Get("TypeSafe-Danger-Zone-Images"); got != "" {
		t.Fatalf("another dialect flagged: %q", got)
	}
	imgs, ok := asked["images"].([]any)
	if !ok || len(imgs) != 1 || imgs[0] != url {
		t.Fatalf("images not kept: %v", asked["images"])
	}
	if _, ok := asked["assets"]; ok {
		t.Fatalf("assets beside images: %v", asked["assets"])
	}

	// an image by link can't go as an asset: the whole request passes
	// through as it came, unflagged, as before
	rec = call(`{"model":"oc/jev-1.14","state":{"message":"hi"},"images":["https://example.com/a.png"],"questions":{}}`)
	if rec.Code != 200 {
		t.Fatalf("link %d %s", rec.Code, rec.Body)
	}
	asked, head = up.last()
	if got := head.Get("TypeSafe-Danger-Zone-Images"); got != "" {
		t.Fatalf("a link flagged: %q", got)
	}
	if imgs, ok := asked["images"].([]any); !ok || len(imgs) != 1 || imgs[0] != "https://example.com/a.png" {
		t.Fatalf("a link not kept: %v", asked["images"])
	}
	if _, ok := asked["assets"]; ok {
		t.Fatalf("assets beside a link: %v", asked["assets"])
	}

	// an empty list is nothing to send: it goes no further, unflagged
	rec = call(`{"model":"oc/jev-1.14","state":{"message":"hi"},"images":[],"questions":{}}`)
	if rec.Code != 200 {
		t.Fatalf("empty %d %s", rec.Code, rec.Body)
	}
	asked, head = up.last()
	if _, ok := asked["images"]; ok {
		t.Fatalf("an empty list kept: %v", asked["images"])
	}
	if _, ok := asked["assets"]; ok {
		t.Fatalf("assets of none: %v", asked["assets"])
	}
	if got := head.Get("TypeSafe-Danger-Zone-Images"); got != "" {
		t.Fatalf("nothing flagged: %q", got)
	}

	// a state of words alone is wrapped, so the image is named in it
	rec = call(`{"model":"oc/jev-1.14","state":"just words","images":["` + url + `"],"questions":{}}`)
	if rec.Code != 200 {
		t.Fatalf("words %d %s", rec.Code, rec.Body)
	}
	asked, head = up.last()
	if got := head.Get("TypeSafe-Danger-Zone-Images"); got != "true" {
		t.Fatalf("a wrapped state unflagged: %q", got)
	}
	st, ok = asked["state"].(map[string]any)
	if !ok || st["message"] != "just words" || st["image"] != "image" {
		t.Fatalf("a wrapped state: %v", asked["state"])
	}
}

// A group that shows its classifier the image sends it to a Jev classifier
// that sees: as an asset in the window Jev takes (280 to 1568 a side, a
// JPEG), with the state naming it and the count still said. One nothing
// says sees is told the count alone, as before.
func TestJevClassifierSeesTheImage(t *testing.T) {
	s, _, _ := ruled(t)
	up := &jevCap{choice: noIntent}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "jv", Name: "Jev", Key: "kj", Decide: srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	yes := true
	if err := catalog.SaveLive("jv", srv.URL+"/v1", []catalog.Model{
		{ID: "jev-1.14", Context: 32000, ImageInput: &yes},
		{ID: "jev-blank", Context: 32000},
	}); err != nil {
		t.Fatal(err)
	}
	group := func(classifier string) {
		t.Helper()
		g, _, _ := provider.FindGroup("group/r")
		g.Rules = []provider.Rule{{Use: "b/big", Intent: "a screenshot to read"}}
		g.Classifier, g.ClassifyImage = classifier, true
		if err := provider.SaveGroup(g); err != nil {
			t.Fatal(err)
		}
	}
	shot := func(c string) string {
		return `{"type":"image_url","image_url":{"url":"data:image/png;base64,` + c + `"}}`
	}
	body := func(words, first, second string) string {
		return `{"model":"group/r","messages":[{"role":"user","content":[{"type":"text","text":"` + words + `"},` +
			shot(first) + `,` + shot(second) + `]}]}`
	}

	// shown, to a Jev that sees
	group("jv/jev-1.14")
	first, second := halfClear(t, 1200, 600), halfClear(t, 300, 900)
	postOK(t, s, "s1", body("what's wrong in this screenshot", first, second))
	if up.n() == 0 {
		t.Fatal("the classifier was not asked")
	}
	asked, head := up.last()
	assets, ok := asked["assets"].(map[string]any)
	if !ok {
		t.Fatalf("no assets: %v", asked)
	}
	a, ok := assets["message_image"].(map[string]any)
	if !ok || a["type"] != "image" || a["format"] != "jpeg" {
		t.Fatalf("asset %v", a)
	}
	b64, _ := a["data_base64"].(string)
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	// 1200 by 600 made small is 384 by 192, under Jev's 280 floor: raised
	// to 560 by 280, both sides inside the window
	if b := img.Bounds(); b.Dx() != 560 || b.Dy() != 280 {
		t.Fatalf("size %v", b)
	}
	st, ok := asked["state"].(map[string]any)
	if !ok || st["message_image"] != "message_image" || st["message_images"] != "2" {
		t.Fatalf("state %v", st)
	}
	if _, ok := asked["images"]; ok {
		t.Fatalf("top-level images: %v", asked["images"])
	}
	if got := head.Get("TypeSafe-Danger-Zone-Images"); got != "true" {
		t.Fatalf("flag %q", got)
	}
	qs, _ := asked["questions"].(map[string]any)
	in, _ := qs["intent"].(map[string]any)
	if !strings.Contains(in["instructions"].(string), "`message_image` is the first image") {
		t.Fatalf("not told of the image: %v", in["instructions"])
	}

	// a Jev nothing says sees: the count alone, as before
	resetClassified(t)
	group("jv/jev-blank")
	n := up.n()
	postOK(t, s, "s2", body("is this layout broken", first, second))
	if up.n() <= n {
		t.Fatal("the blind classifier was not asked")
	}
	asked, head = up.last()
	if got := head.Get("TypeSafe-Danger-Zone-Images"); got != "" {
		t.Fatalf("a blind Jev flagged: %q", got)
	}
	if _, ok := asked["assets"]; ok {
		t.Fatalf("assets to a blind Jev: %v", asked["assets"])
	}
	st, ok = asked["state"].(map[string]any)
	if !ok || st["message_images"] != "2" || st["message_image"] != nil {
		t.Fatalf("a blind Jev's state %v", st)
	}
}
