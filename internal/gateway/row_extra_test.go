package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
	"github.com/yetone/magpie/internal/usageapi"
)

// A request's row tells, beside its record (#6060, LoneFireBlossom's
// dashboard): that the vendor's 200 counted nothing (usage_unknown, where
// the row's 0 in and 0 out were read as a free call before), the effort
// the agent asked, the vendor's own status and whether a stream was
// asked. The Usage API's rows carry them; a row that counted, or a line
// written before, says none of it.
func TestLedgerTellsWhatTheRequestAsked(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case bytes.Contains(b, []byte(`"stream":true`)):
			// a stream cut before its usage event
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"id\":\"s\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\ndata: {\"id\":\"s\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		case bytes.Contains(b, []byte("counted")):
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":5}}`)
		default:
			// a vendor that sends no usage
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, chatOK)
		}
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	routes := map[string]int64{}
	for name, body := range map[string]string{
		"sync":    `{"model":"a/m","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`,
		"stream":  `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		"counted": `{"model":"a/m","messages":[{"role":"user","content":"counted"}]}`,
	} {
		if code, b := postAs(t, s, "", body); code != 200 {
			t.Fatalf("%s: %d %s", name, code, b)
		}
		routes[name] = lastRoute(s).ID
	}
	lines := map[int64]map[string]any{}
	deadline := time.Now().Add(10 * time.Second)
	for len(lines) < 3 && time.Now().Before(deadline) {
		b, _ := os.ReadFile(usage.Path())
		for l := range bytes.SplitSeq(bytes.TrimSpace(b), []byte("\n")) {
			var m map[string]any
			if json.Unmarshal(l, &m) == nil {
				if id, ok := m["route_id"].(float64); ok {
					lines[int64(id)] = m
				}
			}
		}
		if len(lines) < 3 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	tells := func(name string) map[string]any {
		m := lines[routes[name]]
		if m == nil {
			t.Fatalf("no row for %s: %v", name, lines)
		}
		out := map[string]any{}
		for _, k := range []string{"usage_unknown", "asked_effort", "upstream_status", "request_type"} {
			if v, ok := m[k]; ok {
				out[k] = v
			}
		}
		return out
	}
	want := map[string]map[string]any{
		"sync":    {"usage_unknown": true, "asked_effort": "high", "upstream_status": float64(200), "request_type": "sync"},
		"stream":  {"usage_unknown": true, "upstream_status": float64(200), "request_type": "stream"},
		"counted": {"upstream_status": float64(200), "request_type": "sync"},
	}
	for name, w := range want {
		got := tells(name)
		if len(got) != len(w) {
			t.Errorf("%s's row tells %v, want %v", name, got, w)
			continue
		}
		for k, v := range w {
			if got[k] != v {
				t.Errorf("%s's row tells %v, want %v", name, got, w)
			}
		}
	}

	// the Usage API's rows carry them
	r := httptest.NewRequest("GET", "/v1/magpie/usage/requests?period=all", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	lanGuard(s.Handler()).ServeHTTP(rec, r)
	var page usageapi.Ledger
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.Total != 3 {
		t.Fatalf("requests: %d %s", rec.Code, rec.Body.String())
	}
	for _, row := range page.Rows {
		var name string
		for n, id := range routes {
			if id == row.RouteID {
				name = n
			}
		}
		w := want[name]
		if row.UsageUnknown != (w["usage_unknown"] == true) || row.RequestType != w["request_type"] || row.UpstreamStatus != 200 || (row.AskedEffort != "") != (w["asked_effort"] != nil) {
			t.Errorf("the API's %s row: %+v", name, row.Extra)
		}
	}
	if !strings.Contains(rec.Body.String(), `"usage_unknown":true`) {
		t.Fatalf("no usage_unknown in the API's JSON: %s", rec.Body.String())
	}
}

// The vendor's own status is its last try's: a request whose first member
// answered 500 and whose second answered 200 went out as a 200.
func TestLedgerTellsTheLastTrysStatus(t *testing.T) {
	fresh(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":{"message":"overloaded"}}`)
	}))
	t.Cleanup(bad.Close)
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated) // a vendor's 2xx of its own
		io.WriteString(w, `{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	t.Cleanup(ok.Close)
	for id, u := range map[string]string{"a": bad.URL, "b": ok.URL} {
		if err := provider.Save(provider.Provider{ID: id, Name: id, Key: "k", Models: []string{"m"}, Chat: u + "/v1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"a/m", "b/m"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	s := New()
	if code, b := postAs(t, s, "", `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`); code >= 300 {
		t.Fatalf("%d %s", code, b)
	}
	route := lastRoute(s).ID
	var line map[string]any
	for deadline := time.Now().Add(10 * time.Second); line == nil && time.Now().Before(deadline); {
		b, _ := os.ReadFile(usage.Path())
		for l := range bytes.SplitSeq(bytes.TrimSpace(b), []byte("\n")) {
			var m map[string]any
			if json.Unmarshal(l, &m) == nil && m["route_id"] == float64(route) && m["handed_on"] == nil {
				line = m
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if line == nil || line["upstream_status"] != float64(201) || line["usage_unknown"] != nil {
		t.Fatalf("the request's row: %v", line)
	}
}

// A Messages relay that says 0 at the start and only counts output at
// the end (#10248). The request log can tell a missing count from zero
// even after a trip through the Usage API's index. Neither is estimated.
func TestMessagesInputUnreported(t *testing.T) {
	for _, c := range []struct {
		name, start, delta string
		missing            bool
		in, read, write    int
	}{
		{"start placeholder", `"input_tokens":0,"output_tokens":0`, "", true, 0, 0, 0},
		{"absent", `"output_tokens":0`, "", true, 0, 0, 0},
		{"null", `"input_tokens":0`, `,"input_tokens":null,"cache_read_input_tokens":null`, true, 0, 0, 0},
		{"final cache zero", `"input_tokens":0`, `,"cache_read_input_tokens":0`, false, 0, 0, 0},
		{"final zero", `"input_tokens":0`, `,"input_tokens":0`, false, 0, 0, 0},
		{"count at start", `"input_tokens":31`, "", false, 31, 0, 0},
		{"count at end", `"input_tokens":0`, `,"input_tokens":31`, false, 31, 0, 0},
		{"read", `"cache_read_input_tokens":31`, "", false, 0, 31, 0},
		{"write", `"input_tokens":0`, `,"cache_creation_input_tokens":31`, false, 0, 0, 31},
	} {
		t.Run(c.name, func(t *testing.T) {
			reply := strings.Replace(anthropicSSE("ok"), `"input_tokens":9,"output_tokens":1`, c.start, 1)
			reply = strings.Replace(reply, `"output_tokens":40`, `"output_tokens":32`+c.delta, 1)
			setup(t, provider.Anthropic, &fake{reply: reply})
			code, body := post(t, "/v1/messages", `{"model":"m1","messages":[{"role":"user","content":"hi"}],"max_tokens":64,"stream":true}`)
			if code != 200 || !strings.Contains(body, `"output_tokens":32`) || strings.Contains(body, "input_unreported") {
				t.Fatalf("reply: %d %s", code, body)
			}
			wantBooked(t, c.in, c.read, c.write, 32)
			line, err := os.ReadFile(usage.Path())
			if err != nil {
				t.Fatal(err)
			}
			var logged map[string]any
			if err := json.Unmarshal(line, &logged); err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("GET", "/v1/magpie/usage/requests?period=all", nil)
			r.RemoteAddr = "127.0.0.1:5000"
			rec := httptest.NewRecorder()
			lanGuard(New().Handler()).ServeHTTP(rec, r)
			var page struct{ Rows []map[string]any }
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || len(page.Rows) != 1 {
				t.Fatalf("requests: %d %s", rec.Code, rec.Body.String())
			}
			for where, row := range map[string]map[string]any{"log": logged, "requests": page.Rows[0]} {
				up, _ := row["up_bytes"].(float64)
				if up <= 0 || row["in"] != float64(c.in) || row["out"] != float64(32) || row["request_type"] != "stream" || row["usage_unknown"] != nil {
					t.Fatalf("%s: %v", where, row)
				}
				if got, present := row["input_unreported"]; present != c.missing || present && got != true {
					t.Errorf("%s: input_unreported = %v, want present = %t", where, got, c.missing)
				}
			}
		})
	}
}
