package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

// OpenAI bills a Responses cache write by its TTL: 1.25× the input price for
// one kept 30 minutes, 2.5× for one kept 12 hours, and a usage's
// input_tokens_details.cache_write_tokens_details says which were which
// (ttl_30m_tokens, ttl_12h_tokens; #9784). The cache_write_tokens beside it
// is the aggregate, which magpie kept while dropping the split, so every
// write was billed at the 30-minute price. The split is kept in the usage as
// cache_write_12h; a usage without the details reads as before, all its
// writes at the 30-minute price.
func TestResponsesCacheWriteTTLSplit(t *testing.T) {
	var a rUsage
	if err := json.Unmarshal([]byte(`{"input_tokens":4329,"output_tokens":1239,
		"input_tokens_details":{"cached_tokens":100,"cache_write_tokens":3000,
		"cache_write_tokens_details":{"ttl_30m_tokens":1000,"ttl_12h_tokens":2000}}}`), &a); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(a.usage())
	if !strings.Contains(string(b), `"cache_write_12h":2000`) {
		t.Fatalf("usage back out as %s, want the 12-hour writes kept", b)
	}

	// a stream's usage comes out the same: a completed reply whose split
	// says all 30 minutes keeps none for 12 hours — the same aggregate as
	// the JSON one, another TTL, and a usage record that must read apart
	var d responsesDecoder
	var got string
	d.decode(`{"type":"response.completed","response":{"id":"r1","object":"response","status":"completed","model":"gpt-6.2-sol",
		"usage":{"input_tokens":4329,"output_tokens":1239,"total_tokens":5568,
		"input_tokens_details":{"cached_tokens":100,"cache_write_tokens":3000,
		"cache_write_tokens_details":{"ttl_30m_tokens":3000,"ttl_12h_tokens":0}}}}}`, func(e Event) {
		if e.Kind == KUsage {
			b, _ := json.Marshal(e.Usage)
			got = string(b)
		}
	})
	if got == "" {
		t.Fatal("the stream's usage never came")
	}
	if !strings.Contains(got, `"cache_write":3000`) || strings.Contains(got, `"cache_write_12h"`) {
		t.Fatalf("stream usage back out as %s, want 3000 written and no 12-hour one", got)
	}
	if got == string(b) {
		t.Fatal("two replies of the same aggregate write but another TTL read the same")
	}

	// a usage with no TTL details reads as before, all its writes at the
	// default (30-minute) price
	var old rUsage
	if err := json.Unmarshal([]byte(`{"input_tokens":10,"output_tokens":5,
		"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":300}}`), &old); err != nil {
		t.Fatal(err)
	}
	ob, _ := json.Marshal(old.usage())
	if strings.Contains(string(ob), "cache_write_12h") || !strings.Contains(string(ob), `"cache_write":300`) {
		t.Fatalf("no details back out as %s, want the aggregate alone", ob)
	}
}
