package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const commandCodeBareImageRefusal = `{"type":"error","error":{"type":"invalid_request_error","message":"The provider rejected this request (type: invalid_request_error)."}}`

// Command Code's non-Claude models can serve the same image conversation on
// chat completions but turn it away with an unexplained 400 on Messages. The
// moved subscription is a plugin now; the gateway still owns protocol choice.
// Ask the same candidate again on Chat, and go there directly on later image
// turns, without changing text-only Messages traffic.
func TestCommandCodeMovedPluginImageFallsBackToChat(t *testing.T) {
	t.Setenv("FAKE_ALSO", "1")
	var mu sync.Mutex
	var paths []string
	var chatBody []byte
	up := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			chatBody = body
		}
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/messages") {
			if strings.Contains(string(body), `"type":"image"`) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, commandCodeBareImageRefusal)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, pluginMessagesReply)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, chatStreamOK)
	})
	movedFake(t, provider.CommandCodePlanID, up)
	p, err := provider.Find(provider.CommandCodePlanID)
	if err != nil {
		t.Fatal(err)
	}
	if !p.IsPlugin() || p.VendorHost() != commandCodeHost {
		t.Fatalf("moved Command Code identity: plugin=%v vendor host=%q", p.IsPlugin(), p.VendorHost())
	}

	s := New()
	request := func(body string) (int, string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
		req.Header.Set("anthropic-version", "2023-06-01")
		s.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	image := `{"model":"commandcode-plan/fake-also","max_tokens":64,"stream":true,"messages":[{"role":"user","content":[{"type":"text","text":"What is in this image?"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngA + `"}}]}]}`
	for turn := 1; turn <= 2; turn++ {
		code, body := request(image)
		if code != http.StatusOK || !strings.Contains(body, `"type":"message_stop"`) {
			t.Errorf("image turn %d: status %d, body %s", turn, code, body)
		}
	}
	text := `{"model":"commandcode-plan/fake-also","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"text only"}]}`
	if code, body := request(text); code != http.StatusOK || !strings.Contains(body, `"type":"message_stop"`) {
		t.Errorf("text after image: status %d, body %s", code, body)
	}

	mu.Lock()
	gotPaths := append([]string(nil), paths...)
	gotChat := append([]byte(nil), chatBody...)
	mu.Unlock()
	if len(gotPaths) != 4 ||
		!strings.HasSuffix(gotPaths[0], "/messages") ||
		!strings.HasSuffix(gotPaths[1], "/chat/completions") ||
		!strings.HasSuffix(gotPaths[2], "/chat/completions") ||
		!strings.HasSuffix(gotPaths[3], "/messages") {
		t.Errorf("upstream paths %v, want Messages then Chat, Chat directly on the next image turn, and Messages for text", gotPaths)
	}
	if !strings.Contains(string(gotChat), `"image_url"`) || !strings.Contains(string(gotChat), pngA) {
		t.Errorf("the image did not survive translation to Chat: %s", gotChat)
	}
}

func commandCodeImageMessagesBody(model string, image bool) string {
	content := `"text only"`
	if image {
		content = `[{"type":"text","text":"What is in this image?"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngA + `"}}]`
	}
	return `{"model":"` + model + `","max_tokens":64,"stream":true,"messages":[{"role":"user","content":` + content + `}]}`
}

// A keyed Command Code preset reaches the same gateway protocol choice with
// the report's undecorated upstream body (without the moved plugin's prefix).
func TestCommandCodeDirectImageFallsBackToChat(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var paths []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/messages") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, commandCodeBareImageRefusal)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, chatStreamOK)
	}))
	defer up.Close()
	if err := provider.Save(provider.Provider{
		ID: "cc", Name: "Command Code", Preset: "commandcode", Key: "k", Models: []string{"m"},
		Anthropic: up.URL, Chat: up.URL + "/v1",
	}); err != nil {
		t.Fatal(err)
	}

	s := New()
	for turn := 1; turn <= 2; turn++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(commandCodeImageMessagesBody("cc/m", true)))
		req.Header.Set("anthropic-version", "2023-06-01")
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("image turn %d: %d %s", turn, rec.Code, rec.Body)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 3 || !strings.HasSuffix(paths[0], "/messages") ||
		!strings.HasSuffix(paths[1], "/chat/completions") || !strings.HasSuffix(paths[2], "/chat/completions") {
		t.Fatalf("upstream paths %v, want Messages, Chat, Chat", paths)
	}
}

func TestCommandCodeImageFallbackBoundaries(t *testing.T) {
	const sessionRequired = `{"type":"error","error":{"type":"invalid_request_error","code":"session_id_required","message":"The provider rejected this request (type: invalid_request_error)."}}`
	const contextLength = `{"type":"error","error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"The provider rejected this request (type: invalid_request_error)."}}`
	for _, tc := range []struct {
		name         string
		path         string
		body         string
		model        string
		preset       string
		refusal      string
		status       int
		messagesOK   bool
		chatRefused  bool
		withoutChat  bool
		want         int
		wantPath     string
		wantRequests int
	}{
		{
			name: "text only keeps Messages", path: "/v1/messages", model: "m", preset: "commandcode",
			messagesOK: true, want: http.StatusOK, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "Claude keeps Messages", path: "/v1/messages", model: "claude-sonnet-4-5", preset: "commandcode",
			refusal: commandCodeBareImageRefusal, want: http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "another vendor keeps its failure", path: "/v1/messages", model: "m",
			refusal: commandCodeBareImageRefusal, want: http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "Chat unavailable keeps failure", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: commandCodeBareImageRefusal, withoutChat: true, want: http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "session required is specific", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: sessionRequired, want: http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "context length is specific", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: contextLength, want: http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "param is specific", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: `{"type":"error","error":{"type":"invalid_request_error","param":"messages","message":"The provider rejected this request (type: invalid_request_error)."}}`,
			want:    http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "outer code is specific", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: `{"type":"error","code":"bad_request","error":{"type":"invalid_request_error","message":"The provider rejected this request (type: invalid_request_error)."}}`,
			want:    http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "another message is not this refusal", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: `{"type":"error","error":{"type":"invalid_request_error","message":"images are not supported"}}`,
			want:    http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "another status is not this refusal", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: commandCodeBareImageRefusal, status: http.StatusForbidden, want: http.StatusForbidden, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "malformed error is unknown", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: `{"type":"error"`, want: http.StatusBadRequest, wantPath: "/messages", wantRequests: 1,
		},
		{
			name: "Chat refusal is not retried forever", path: "/v1/messages", model: "m", preset: "commandcode",
			refusal: commandCodeBareImageRefusal, chatRefused: true, want: http.StatusBadRequest, wantPath: "/chat/completions", wantRequests: 2,
		},
		{
			name: "Chat client stays on Chat", path: "/v1/chat/completions", model: "m", preset: "commandcode",
			body: `{"model":"cc/m","stream":true,"messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + pngA + `"}}]}]}`,
			want: http.StatusOK, wantPath: "/chat/completions", wantRequests: 1,
		},
		{
			name: "Responses client stays on Responses", path: "/v1/responses", model: "m", preset: "commandcode",
			body: `{"model":"cc/m","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"look"},{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"}]}]}`,
			want: http.StatusOK, wantPath: "/responses", wantRequests: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			var mu sync.Mutex
			var paths []string
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				switch {
				case strings.HasSuffix(r.URL.Path, "/messages") && tc.messagesOK:
					io.WriteString(w, pluginMessagesReply)
				case strings.HasSuffix(r.URL.Path, "/messages"):
					status := tc.status
					if status == 0 {
						status = http.StatusBadRequest
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					io.WriteString(w, tc.refusal)
				case strings.HasSuffix(r.URL.Path, "/chat/completions") && tc.chatRefused:
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					io.WriteString(w, commandCodeBareImageRefusal)
				case strings.HasSuffix(r.URL.Path, "/responses"):
					io.WriteString(w, responsesSSE("ok"))
				default:
					io.WriteString(w, chatStreamOK)
				}
			}))
			defer up.Close()
			model := tc.model
			p := provider.Provider{ID: "cc", Name: "Command Code", Preset: tc.preset, Key: "k", Models: []string{model}, Anthropic: up.URL}
			if !tc.withoutChat {
				p.Chat = up.URL + "/v1"
				p.Responses = up.URL + "/v1"
			}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			body := tc.body
			if body == "" {
				body = commandCodeImageMessagesBody("cc/"+model, tc.name != "text only keeps Messages")
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", tc.path, strings.NewReader(body))
			if tc.path == "/v1/messages" {
				req.Header.Set("anthropic-version", "2023-06-01")
			}
			New().Handler().ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(paths) != tc.wantRequests || !strings.HasSuffix(paths[len(paths)-1], tc.wantPath) {
				t.Fatalf("upstream paths %v, want %d requests ending %s", paths, tc.wantRequests, tc.wantPath)
			}
		})
	}
}
