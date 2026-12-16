package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// loomy400 is the 400 #10360's reporter's loomy (iFlytek Spark) member
// answers a group's request with, as the vendor sends it: a structured
// invalid_request_error that says "please retry", and names nothing of
// the request. The same member answered the same conversation fine
// before and after it.
const loomy400 = `{"error":{"message":"请求有误，请重试；若多次出现请更新应用版本","type":"invalid_request_error","code":400,"metadata":{"provider_name":"iflytek-spark-loomy-2"}}}`

// The catch-all is read from the error object alone: no param, its code
// the status's own 400 (or none), retry words said and no word of shape,
// quota, credit, service, region or pace. A 400 that names anything of
// the request, or speaks of pace, quota or the conversation's length, is
// the request's fault or another family's reading, and goes on as it
// came.
func TestBareRetryRefusalReadsTheCatchAll(t *testing.T) {
	for _, c := range []struct {
		name, body string
		status     int
		refused    bool
	}{
		{"as the vendor sends it", loomy400, http.StatusBadRequest, true},
		{"code as a string", `{"error":{"message":"请求有误，请重试","type":"invalid_request_error","code":"400"}}`, http.StatusBadRequest, true},
		{"no code", `{"error":{"message":"Bad request, please retry","type":"invalid_request_error"}}`, http.StatusBadRequest, true},
		{"code null", `{"error":{"message":"请求有误，请重试","code":null}}`, http.StatusBadRequest, true},
		{"in English", `{"error":{"message":"Bad request, please retry","code":400}}`, http.StatusBadRequest, true},
		{"a 502 is no 400", loomy400, http.StatusBadGateway, false},
		{"a 422 is no 400", loomy400, http.StatusUnprocessableEntity, false},
		{"the request's field named", `{"error":{"param":"temperature","message":"请求有误，请重试","type":"invalid_request_error","code":400}}`, http.StatusBadRequest, false},
		{"a vendor's code of its own", `{"error":{"code":100041,"message":"请求有误，请重试","type":"invalid_request_error"}}`, http.StatusBadRequest, false},
		{"a code word of its own", `{"error":{"code":"invalid_binding","message":"请求有误，请重试","type":"invalid_request_error"}}`, http.StatusBadRequest, false},
		{"a fraction", `{"error":{"code":400.5,"message":"Bad request, please retry"}}`, http.StatusBadRequest, false},
		{"speaking of pace", `{"error":{"message":"请求有误，请稍后再试","code":400}}`, http.StatusBadRequest, false},
		{"pace in English", `{"error":{"message":"Too many requests, please try again later","code":400}}`, http.StatusBadRequest, false},
		{"speaking of money", `{"error":{"message":"请求有误，请重试。余额不足","code":400}}`, http.StatusBadRequest, false},
		{"money in English", `{"error":{"message":"Insufficient balance, please retry","code":400}}`, http.StatusBadRequest, false},
		{"the conversation too long", `{"error":{"message":"This model's maximum context length is 1048576 tokens. Please retry","code":400}}`, http.StatusBadRequest, false},
		{"a shape named", `{"error":{"message":"Unknown parameter: temperature, please retry","code":400}}`, http.StatusBadRequest, false},
		{"no retry words", `{"error":{"message":"请求有误","code":400,"type":"invalid_request_error"}}`, http.StatusBadRequest, false},
		{"the words outside the error", `{"error":{"message":"请求有误","code":400},"hint":"please retry"}`, http.StatusBadRequest, false},
		{"no error object", `{"model":"glm-5-3","please":"retry"}`, http.StatusBadRequest, false},
		{"an error that is no object", `{"error":"an error occurred, please retry"}`, http.StatusBadRequest, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if ok := bareRetryRefusal(c.status, []byte(c.body)); ok != c.refused {
				t.Fatalf("bareRetryRefusal(%d, …) = %v, want %v", c.status, ok, c.refused)
			}
		})
	}
}

// In a stream's error frame the catch-all fails as the 502 such a fault
// is (openCodeBareRefusal's, #3740), its note saying why, where the
// frame's own 400 ended the turn with the group's next unasked. A
// lookalike frame (the request's param named) keeps its 400.
func TestBareRetry400InAStreamFrame(t *testing.T) {
	kind, status, msg := streamEvent([]byte("data: " + loomy400))
	if kind != eventError || status != http.StatusBadGateway || !strings.Contains(msg, bareRetrySaid) {
		t.Fatalf("streamEvent = %d, %d, %q; want %d, %d with %q", kind, status, msg, eventError, http.StatusBadGateway, bareRetrySaid)
	}
	lookalike := `{"error":{"param":"temperature","message":"请求有误，请重试","type":"invalid_request_error","code":400}}`
	if kind, status, msg := streamEvent([]byte("data: " + lookalike)); kind != eventError || status != http.StatusBadRequest {
		t.Fatalf("streamEvent(lookalike) = %d, %d, %q; want the frame's own 400", kind, status, msg)
	}
	// the Responses frame magpie writes of it says responsesCodeFor's own
	// server_error, the upstream having named no code of its own (#9421):
	// read as the catch-all still
	responses := "event: response.failed\ndata: " +
		`{"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"请求有误，请重试；若多次出现请更新应用版本"}}}`
	if kind, status, msg := streamEvent([]byte(responses)); kind != eventError || status != http.StatusBadGateway || !strings.Contains(msg, bareRetrySaid) {
		t.Fatalf("streamEvent(responses frame) = %d, %d, %q; want %d, %d with %q", kind, status, msg, eventError, http.StatusBadGateway, bareRetrySaid)
	}
}

// loomyGroup is a group whose first member is Spark Loomy (named as the
// plugin names it), answering every request with status, content type
// and body, and whose second is another provider, which answers.
func loomyGroup(t *testing.T, status int, ctype, body string) (*Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	fresh(t)
	var loomy, other atomic.Int32
	r := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		loomy.Add(1)
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(r.Close)
	o := httptest.NewServer(chatAnswer(&other))
	t.Cleanup(o.Close)
	if err := provider.Save(provider.Provider{ID: "loomy", Name: "Spark Loomy", Models: []string{"glm-5-3"}, Chat: r.URL + "/v1", Key: "k1"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Models: []string{"glm-5-3"}, Chat: o.URL + "/v1", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{Name: "Loomy", Members: []string{"loomy/glm-5-3", "other/glm-5-3"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	return New(), &loomy, &other
}

// loomyAsks are the same turn asked of the group by each client
// protocol, whole and streamed: Chat relayed as it is, Anthropic's
// messages (the reporter's DeepSeek Harness) and Responses translated to
// Chat.
var loomyAsks = []struct{ name, path, body string }{
	{"chat", "/v1/chat/completions", `{"model":"group/loomy","messages":[{"role":"user","content":"hi"}]}`},
	{"chat stream", "/v1/chat/completions", `{"model":"group/loomy","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	{"messages", "/v1/messages", `{"model":"group/loomy","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`},
	{"messages stream", "/v1/messages", `{"model":"group/loomy","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	{"responses", "/v1/responses", `{"model":"group/loomy","input":"hi"}`},
	{"responses stream", "/v1/responses", `{"model":"group/loomy","stream":true,"input":"hi"}`},
}

// The vendor's catch-all 400 goes to the group's next member, on every
// client protocol, whole and streamed, and from an HTTP 400 or a
// stream's error frame; nobody rests for it, and the failure counts
// nowhere (#10360). Before, the 400 went to the agent and the next
// member was never asked.
func TestBareRetry400FailsOverEveryRoute(t *testing.T) {
	for _, from := range []struct {
		name        string
		status      int
		ctype, body string
		streamOnly  bool
	}{
		{"400", http.StatusBadRequest, "application/json", loomy400, false},
		{"error frame", http.StatusOK, "text/event-stream", "data: " + loomy400 + "\n\n", true},
	} {
		for _, ask := range loomyAsks {
			if from.streamOnly && !strings.Contains(ask.body, `"stream":true`) && ask.path == "/v1/chat/completions" {
				// a Chat request asked whole is asked whole of the
				// upstream, which then doesn't answer in a stream
				continue
			}
			t.Run(from.name+"/"+ask.name, func(t *testing.T) {
				s, loomy, other := loomyGroup(t, from.status, from.ctype, from.body)
				code, got := sendTo(s, ask.path, ask.body)
				if code != http.StatusOK || !strings.Contains(got, "hello") || loomy.Load() != 1 || other.Load() != 1 {
					t.Fatalf("status %d (loomy %d, other %d): %s\ntries: %+v", code, loomy.Load(), other.Load(), got, lastRoute(s).Tries)
				}
				route := lastRoute(s)
				if len(route.Tries) != 2 || route.Tries[0].Fail != failOther || route.Tries[0].Rest == nil || route.Tries[0].Rest.By != "off" || route.Status != http.StatusOK {
					t.Fatalf("tries: %+v", route.Tries)
				}
				if s.resting("loomy") {
					t.Fatal("the catch-all 400 set Loomy aside")
				}
			})
		}
	}
}

// A 400 that names anything of the request, or whose reading is another
// family's, stays the request's fault, as before: the group ends at it
// and the next member isn't asked.
func TestBareRetryLookalike400sAreUnchanged(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"the request's field named", `{"error":{"param":"temperature","message":"Invalid parameter: temperature must be between 0 and 2","type":"invalid_request_error"}}`},
		{"a vendor's code of its own", `{"error":{"code":100041,"message":"请求有误，请重试","type":"invalid_request_error"}}`},
		{"speaking of pace", `{"error":{"message":"请求有误，请稍后再试","code":400}}`},
		{"no retry words", `{"error":{"message":"请求有误","code":400,"type":"invalid_request_error"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, loomy, other := loomyGroup(t, http.StatusBadRequest, "application/json", c.body)
			code, got := sendTo(s, "/v1/chat/completions", loomyAsks[0].body)
			if code != http.StatusBadRequest || loomy.Load() != 1 || other.Load() != 0 {
				t.Fatalf("status %d (loomy %d, other %d): %s", code, loomy.Load(), other.Load(), got)
			}
			if route := lastRoute(s); len(route.Tries) != 1 || route.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", route.Tries)
			}
		})
	}
}
