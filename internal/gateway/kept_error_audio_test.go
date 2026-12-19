package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// #10076 (EveningStudy): Codex distinguishes one large recording from a
// full history by the exact message, under the very same code and param.
func TestResponsesAudioLimit(t *testing.T) {
	const combined = "The combined audio input is too large."
	const single = "The audio input is too large."
	for _, tc := range []struct {
		name, message, backend      string
		held, socket, whole, sparse bool
	}{
		{name: "immediate", message: combined},
		{name: "held", message: combined, held: true},
		{name: "socket", message: combined, socket: true},
		{name: "clip", message: single, held: true},
		{name: "codex error", message: combined, backend: "error"},
		{name: "codex held error", message: single, backend: "error", held: true},
		{name: "codex failed", message: single, backend: "response.failed"},
		{name: "codex held failed", message: combined, backend: "response.failed", held: true},
		{name: "codex code only", message: combined, backend: "response.failed", sparse: true},
		{name: "codex whole", message: combined, backend: "response.failed", whole: true},
		{name: "codex whole code only", message: single, backend: "response.failed", whole: true, sparse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var heard chan struct{}
			if tc.held {
				quietFast(t)
				heard = make(chan struct{})
			}
			wait := func() {
				if heard != nil {
					select {
					case <-heard:
					case <-time.After(5 * time.Second):
						t.Error("no keepalive before the error")
					}
				}
			}
			rejection := `{"type":"invalid_request_error","code":"audio_too_large","param":"input","message":"` + tc.message + `"}`
			if tc.sparse {
				rejection = `{"code":"audio_too_large","message":"` + tc.message + `"}`
			}
			model := "fake/m1"

			if tc.backend == "" {
				fresh(t)
				u := &respUp{reply: func(w http.ResponseWriter, r *http.Request, n int) {
					wait()
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("X-Request-ID", "req-audio")
					w.WriteHeader(400)
					io.WriteString(w, `{"error":`+rejection+`}`)
				}}
				sockUp(t, u)
				t.Cleanup(func() {
					if n := u.calls(); n != 1 {
						t.Errorf("%d calls, want one", n)
					}
				})
			} else {
				codexSignedIn(t, "spare@example.com")
				socketOn(t)
				f := &fakeSocketBackend{frames: func(socketTurn) []string {
					wait()
					if tc.backend == "error" {
						return []string{`{"type":"error","status":400,"error":` + rejection + `}`}
					}
					return []string{`{"type":"response.failed","response":{"id":"r1","status":"failed","error":` + rejection + `}}`}
				}}
				up := httptest.NewServer(f)
				t.Cleanup(up.Close)
				was := provider.CodexBase
				provider.CodexBase = up.URL + "/backend-api/codex"
				t.Cleanup(func() { provider.CodexBase = was })
				model = "codex/gpt-6.3-astra"
				t.Cleanup(func() {
					posts, sockets := f.counts()
					if posts != 0 || sockets != 1 {
						t.Errorf("sent %d POSTs and %d socket turns, want one socket turn", posts, sockets)
					}
				})
			}
			var got gjson.Result
			switch {
			case tc.whole:
				status, body := post(t, "/v1/responses", `{"model":"`+model+`","input":"hi"}`)
				if status != 400 {
					t.Errorf("got %d: %s", status, body)
				}
				got = gjson.Get(body, "error")
			case tc.socket:
				_, ts := sockServer(t)
				c, _, err := dialSock(t, ts, "/v1/responses", nil)
				if err != nil {
					t.Fatal(err)
				}
				e := last(c.turn(create("", userHi)))
				if e.Get("type").String() != "error" || e.Get("status").Int() != 400 {
					t.Fatalf("%s", e.Raw)
				}
				got = e.Get("error")
			default:
				s := New()
				status, _, body := askCodexStream(t, s, model, codexUA, heard)
				if tc.backend == "" {
					if r := lastRoute(s); r.Status != 400 || !strings.Contains(r.Error, "Fake: "+tc.message) {
						t.Errorf("route lost provider or rejection: %d %q", r.Status, r.Error)
					}
				}
				if tc.held || tc.backend == "response.failed" {
					var terminal []gjson.Result
					err := readSSE(strings.NewReader(body), func(_, data string) error {
						switch gjson.Get(data, "type").String() {
						case "response.failed", "response.completed", "response.incomplete", "error":
							terminal = append(terminal, gjson.Parse(data))
						}
						return nil
					})
					if err != nil || status != 200 || len(terminal) != 1 || terminal[0].Get("type").String() != "response.failed" {
						t.Fatalf("%v: %d %s", err, status, body)
					}
					got = terminal[0].Get("response.error")
				} else {
					if status != 400 {
						t.Fatalf("%d %s", status, body)
					}
					got = gjson.Get(body, "error")
				}
			}
			if r := restingNow(t); len(r) > 0 {
				t.Errorf("resting: %v", r)
			}

			if got.Get("message").String() != tc.message || got.Get("code").String() != "audio_too_large" ||
				!tc.sparse && (got.Get("param").String() != "input" || got.Get("type").String() != "invalid_request_error") {
				t.Errorf("got %s, want %s", got.Raw, rejection)
			}
		})
	}
}

// The very same words without the code still get the provider's diagnostics.
func TestResponsesAudioWordsAlone(t *testing.T) {
	fresh(t)
	const msg = "The combined audio input is too large."
	u := &respUp{reply: func(w http.ResponseWriter, r *http.Request, n int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"invalid_value","message":"`+msg+`"}}`)
	}}
	sockUp(t, u)
	code, out := post(t, "/v1/responses", `{"model":"fake/m1","stream":true,"input":"hi"}`)
	if code != 400 || gjson.Get(out, "error.message").String() != "Fake: "+msg+" (HTTP 400, invalid_value)" {
		t.Fatalf("got %d %s", code, out)
	}
}
