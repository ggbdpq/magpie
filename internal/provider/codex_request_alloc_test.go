package provider

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

// DeclareSearch decides over a request's bytes without decoding the
// conversation: a replayed search it declares costs about a copy of the
// body, and one whose tool is already declared costs none of it (#9992).
// A large multimodal body decoded whole to be inspected was the memory
// rise the reporter saw.

func declareSearchBigBody(withTool bool) []byte {
	img := base64.StdEncoding.EncodeToString(make([]byte, 16<<20))
	para := strings.Repeat("The function reads the file, splits it on newlines and returns the lines that match. ", 32)
	var b strings.Builder
	b.WriteString(`{"model":"gpt-5.5","instructions":"` + para + `","stream":true,`)
	if withTool {
		b.WriteString(`"tools":[{"type":"web_search"}],`)
	} else {
		b.WriteString(`"tools":[{"type":"function","name":"shell","parameters":{"type":"object"}}],`)
	}
	b.WriteString(`"input":[`)
	b.WriteString(`{"type":"message","role":"user","content":[{"type":"input_text","text":"look"},{"type":"input_image","image_url":"data:image/png;base64,` + img + `"}]},`)
	b.WriteString(`{"type":"web_search_call","status":"completed"},`)
	b.WriteString(`{"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}]}`)
	return []byte(b.String())
}

func declareSearchAlloc(t *testing.T, body []byte, lite bool) (uint64, []byte) {
	t.Helper()
	runtime.GC()
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	out := DeclareSearch(body, lite)
	runtime.ReadMemStats(&m1)
	return m1.TotalAlloc - m0.TotalAlloc, out
}

func TestDeclareSearchAllocationBound(t *testing.T) {
	// a request whose tools already declare the web search goes as it came
	body := declareSearchBigBody(true)
	alloc, out := declareSearchAlloc(t, body, false)
	if !bytes.Equal(out, body) {
		var m map[string]any
		if json.Unmarshal(out, &m) != nil {
			t.Fatalf("output is not the request: %d bytes", len(out))
		}
	}
	if alloc > 1<<20 {
		t.Fatalf("a declared request cost %d bytes to leave alone; the conversation was not decoded for the decision", alloc)
	}

	// a replayed search gets the tool declared, at about a copy of the body
	body = declareSearchBigBody(false)
	alloc, out = declareSearchAlloc(t, body, false)
	var m struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("output is not a request: %v", err)
	}
	searched := false
	for _, tool := range m.Tools {
		if tool["type"] == "web_search" {
			searched = true
		}
	}
	if !searched {
		t.Fatalf("the web_search tool was not declared: tools %v", m.Tools)
	}
	if alloc > uint64(len(body))*3/2 {
		t.Fatalf("declaring the search cost %d bytes for a %d-byte body; the conversation was decoded whole and marshalled back", alloc, len(body))
	}
}
