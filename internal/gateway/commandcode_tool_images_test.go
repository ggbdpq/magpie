package gateway

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// commandCodeBareRefusal is the 400 Command Code's Anthropic endpoint
// answers a request whose tool_result carries an image with (#10323,
// ati121): no param, no shape in its words — magpie shows the turn as
// "Command Code: The provider rejected this request (type:
// invalid_request_error). (HTTP 400)".
const commandCodeBareRefusal = `{"type":"error","error":{"type":"invalid_request_error","message":"The provider rejected this request"}}`

// commandCodeReadBody is the reporter's minimal repro: a Read of a 1x1 PNG
// whose tool_result carries it as an image block, in the client's own
// Anthropic shape, native end to end. The endpoint takes the same picture
// in a user turn's own content and another provider takes the same body
// (#10323's matrix), so the place, not the picture, is what it turns away.
const commandCodeReadBody = `{"model":"commandcode/deepseek/deepseek-v4.1-flash","max_tokens":16,"stream":false,"messages":[` +
	`{"role":"user","content":[{"type":"text","text":"look"}]},` +
	`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_read_1","name":"Read","input":{"file_path":"x.png"}}]},` +
	`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_read_1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="}}]}]}]}`

// cmdCodeUp stands for Command Code's Anthropic endpoint: a request whose
// tool_result carries an image is turned away with its bare 400; anything
// else is answered. What it is sent is kept.
type cmdCodeUp struct {
	mu     sync.Mutex
	bodies []string
}

func (u *cmdCodeUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	body := string(b)
	u.mu.Lock()
	u.bodies = append(u.bodies, body)
	u.mu.Unlock()
	if toolOutputImage(body) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, commandCodeBareRefusal)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"dm","content":[{"type":"text","text":"seen"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
}

func (u *cmdCodeUp) sent() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.bodies...)
}

// topLevelImage is whether the reporter's 1x1 PNG stands in a user turn's
// own content, where #10323's matrix has the endpoint take it.
func topLevelImage(body string) bool {
	found := false
	gjson.Get(body, "messages").ForEach(func(_, m gjson.Result) bool {
		if m.Get("role").Str != "user" {
			return true
		}
		m.Get("content").ForEach(func(_, b gjson.Result) bool {
			found = b.Get("type").Str == "image" && strings.Contains(b.Raw, "iVBORw0KGgo")
			return !found
		})
		return !found
	})
	return found
}

// bareDial sends every connection to up, whatever host the provider names
// (deepseek_files_test.go does the same for api.deepseek.com).
func bareDial(s *Server, up *httptest.Server) {
	addr := strings.TrimPrefix(up.URL, "http://")
	s.client = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}}
}

// Command Code's Anthropic endpoint turns a tool_result that carries an
// image away with a bare 400 that names nothing (#10323, ati121). The
// picture stays in the conversation's history, so every later turn failed
// the same way and the session was dead. Its words can't be learned from
// as a vendor's own can (toolImageRefusedWords); its bare 400 is read only
// on a try to Command Code's Anthropic endpoint whose body held a tool's
// image, and the same try is asked again with the picture moved out of the
// tool_result into the user turn's own content after it
// (toolImagesAsUserTurn), where the endpoint takes the same picture. Every
// later request to that model goes that way from the start.
func TestCommandCodeBareRefusalMovesAToolResultImage(t *testing.T) {
	fresh(t)
	noVision(t)
	u := &cmdCodeUp{}
	up := httptest.NewServer(u)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "commandcode", Name: "Command Code", Preset: "commandcode", Key: "k", Models: []string{"deepseek/deepseek-v4.1-flash"}, Anthropic: "http://api.commandcode.ai/provider"}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("commandcode", "http://api.commandcode.ai/provider", []catalog.Model{{ID: "deepseek/deepseek-v4.1-flash", Images: true, ImageInput: imageInputBool(true)}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	bareDial(s, up)
	rec := blindAsk(s, "/v1/messages", commandCodeReadBody)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "seen") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if !s.toolImagesRefused("commandcode", "deepseek/deepseek-v4.1-flash") {
		t.Fatal("the bare refusal wasn't read as a tool image refused")
	}
	got := u.sent()
	last := got[len(got)-1]
	if toolOutputImage(last) || !topLevelImage(last) {
		t.Fatalf("not sent the picture in the user turn: %s", last)
	}
	if len(got) != 2 {
		t.Fatalf("asked %d times, want the try as sent and the one that moved the picture", len(got))
	}
	if !toolOutputImage(got[0]) {
		t.Fatalf("the first ask was sent changed, though nothing had been refused yet: %s", got[0])
	}
	if !strings.Contains(last, "From the result of Read") {
		t.Fatalf("the moved picture doesn't say which tool gave it: %s", last)
	}
	// a later turn goes that way from the start
	rec = blindAsk(s, "/v1/messages", commandCodeReadBody)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "seen") {
		t.Fatalf("the next turn: %d %s", rec.Code, rec.Body.String())
	}
	got = u.sent()
	if last = got[len(got)-1]; toolOutputImage(last) || !topLevelImage(last) {
		t.Fatalf("the next turn wasn't sent the picture in the user turn: %s", last)
	}
	if len(got) != 3 {
		t.Fatalf("the next turn was refused again: %d asks", len(got))
	}
}

// The bare 400 is read only over a try to Command Code whose body held a
// tool's image: another provider's bare 400 says nothing of the shape, and
// #10323's matrix has another provider take the same body, so nothing
// marks it and the turn fails as it did.
func TestAnotherProviderBareRefusalReadsAsItWas(t *testing.T) {
	fresh(t)
	noVision(t)
	u := &cmdCodeUp{}
	up := httptest.NewServer(u)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "xinghuo", Name: "Xinghuo", Key: "k", Models: []string{"gpt-6.3-astra"}, Anthropic: "http://xinghuo.example.com/anthropic"}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("xinghuo", "http://xinghuo.example.com/anthropic", []catalog.Model{{ID: "gpt-6.3-astra", Images: true, ImageInput: imageInputBool(true)}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	bareDial(s, up)
	rec := blindAsk(s, "/v1/messages", strings.Replace(commandCodeReadBody, "commandcode/deepseek/deepseek-v4.1-flash", "xinghuo/gpt-6.3-astra", 1))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "The provider rejected this request") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if s.toolImagesRefused("xinghuo", "gpt-6.3-astra") {
		t.Fatal("another provider's bare refusal was read as a tool image refused")
	}
	if got := u.sent(); len(got) != 1 || !toolOutputImage(got[0]) {
		t.Fatalf("the request was asked again or changed: %d asks", len(got))
	}
}

// A bare 400 over a request with no tool image in it marks nothing either:
// the words are read only where the body carried one, whatever the
// endpoint. The words themselves are read on a 400 alone.
func TestCommandCodeBareRefusalNeedsAToolImage(t *testing.T) {
	if !bareCommandCodeRefused(400, []byte(commandCodeBareRefusal)) {
		t.Fatal("the bare 400 isn't read as Command Code's bare refusal")
	}
	if bareCommandCodeRefused(500, []byte(commandCodeBareRefusal)) {
		t.Fatal("a 500 is read as Command Code's bare refusal")
	}
	if bareCommandCodeRefused(400, []byte(`{"error":{"message":"Invalid request: messages too long"}}`)) {
		t.Fatal("another 400 is read as Command Code's bare refusal")
	}
	fresh(t)
	noVision(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, commandCodeBareRefusal)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "commandcode", Name: "Command Code", Preset: "commandcode", Key: "k", Models: []string{"deepseek/deepseek-v4.1-flash"}, Anthropic: "http://api.commandcode.ai/provider"}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("commandcode", "http://api.commandcode.ai/provider", []catalog.Model{{ID: "deepseek/deepseek-v4.1-flash", Images: true, ImageInput: imageInputBool(true)}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	bareDial(s, up)
	said := `"content":[{"type":"text","text":"done"}]`
	body := strings.Replace(commandCodeReadBody,
		`"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="}}]`,
		said, 1)
	rec := blindAsk(s, "/v1/messages", body)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "The provider rejected this request") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if s.toolImagesRefused("commandcode", "deepseek/deepseek-v4.1-flash") {
		t.Fatal("remembered as refusing tool images with none sent")
	}
}
