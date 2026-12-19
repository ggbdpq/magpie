package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// The image is the answer, not the empty message after it (#9793).
// web_search puts this Responses turn through translation; apply_patch
// reaching the relay as a function tells it apart from passthrough.
func TestResponsesImageReply(t *testing.T) {
	const search = `,{"type":"web_search","external_web_access":false}`
	const counted = `{"input_tokens":2404,"output_tokens":64,"total_tokens":2468}`
	const zero = `{"input_tokens":0,"output_tokens":0,"total_tokens":0}`
	for _, tc := range []struct {
		name, extra, usage string
		whole, onlyFinal   bool
	}{
		{"relayed", "", counted, false, false},
		{"translated", search, counted, false, false},
		{"uncounted", search, zero, false, false},
		{"completion only", search, counted, false, true},
		{"whole", search, counted, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			result := "AAAA"
			if tc.name == "relayed" || tc.name == "translated" {
				result = strings.Repeat("A", 2<<20)
			}
			image := `{"id":"ig_1","type":"image_generation_call","status":"completed","output_format":"png","result":"` + result + `"}`
			msg := `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"","annotations":[]}]}`
			final := `{"id":"resp_1","object":"response","status":"completed","output":[` + image + `,` + msg + `],"usage":` + tc.usage + `}`
			var calls atomic.Int32
			vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/responses" {
					http.NotFound(w, r)
					return
				}
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				if calls.Add(1) > 1 {
					http.Error(w, "unexpected retry", 400)
					return
				}
				want := "custom"
				if tc.extra != "" {
					want = "function"
				}
				if got := gjson.GetBytes(b, `tools.#(name=="apply_patch").type`).String(); got != want {
					t.Errorf("apply_patch sent as %q, want %q", got, want)
				}
				if !gjson.GetBytes(b, "stream").Bool() {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, final)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, sse("event: response.created\ndata: "+`{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`))
				if !tc.onlyFinal {
					io.WriteString(w, sse(
						"event: response.output_item.done\ndata: "+`{"type":"response.output_item.done","output_index":0,"item":`+image+`}`,
						"event: response.output_item.done\ndata: "+`{"type":"response.output_item.done","output_index":1,"item":`+msg+`}`))
				}
				io.WriteString(w, sse("event: response.completed\ndata: "+`{"type":"response.completed","response":`+final+`}`))
			}))
			t.Cleanup(vendor.Close)
			if err := provider.Save(provider.Provider{ID: "ven", Name: "Ven", Key: "k", Responses: vendor.URL + "/v1", Models: []string{"vendor-coder"}}); err != nil {
				t.Fatal(err)
			}
			s := New()
			srv := httptest.NewServer(s.Handler())
			t.Cleanup(srv.Close)
			req := `{"model":"ven/vendor-coder","stream":` + strconv.FormatBool(!tc.whole) + `,"input":"draw a cat","tools":[{"type":"image_generation"},{"type":"custom","name":"apply_patch","description":"Edits files."}` + tc.extra + `]}`
			res, err := http.Post(srv.URL+"/v1/responses", "application/json", strings.NewReader(req))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			b, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			srv.Close()
			n := 0
			var end gjson.Result
			if tc.whole {
				end = gjson.ParseBytes(b)
			} else {
				for line := range strings.SplitSeq(string(b), "\n") {
					data, ok := strings.CutPrefix(line, "data: ")
					if !ok {
						continue
					}
					ev := gjson.Parse(data)
					switch ev.Get("type").String() {
					case "response.output_item.done":
						if ev.Get("item.type").String() == "image_generation_call" && ev.Get("item.result").String() == result {
							n++
						}
					case "response.completed":
						end = ev.Get("response")
					}
				}
				if n != 1 {
					t.Errorf("got %d image results in output_item.done, want one", n)
				}
			}
			rec := lastUsage(t)
			tries := len(lastRoute(s).Tries)
			images := end.Get(`output.#(type=="image_generation_call")#`).Array()
			t.Logf("HTTP %d, %d bytes, %d image(s), usage sent=%s recorded=%d/%d, calls=%d tries=%d", res.StatusCode, len(b), len(images), end.Get("usage"), rec.Input, rec.Output, calls.Load(), tries)
			if res.StatusCode != 200 || end.Get("status").String() != "completed" || calls.Load() != 1 || tries != 1 {
				t.Errorf("HTTP %d, %d upstream calls, %d tries; want a completed reply on one try", res.StatusCode, calls.Load(), tries)
			}
			if len(images) != 1 || images[0].Get("id").String() != "ig_1" || images[0].Get("result").String() != result || images[0].Get("output_format").String() != "png" {
				t.Errorf("got %d images in output, want one complete ig_1", len(images))
			}
			in, out := gjson.Get(tc.usage, "input_tokens").Int(), gjson.Get(tc.usage, "output_tokens").Int()
			if rec.Input != int(in) || rec.Output != int(out) || end.Get("usage.input_tokens").Int() != in || end.Get("usage.output_tokens").Int() != out {
				t.Errorf("usage sent=%s recorded=%d/%d, want %d/%d", end.Get("usage"), rec.Input, rec.Output, in, out)
			}
		})
	}
}
