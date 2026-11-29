package gateway

import "testing"

// #8148: Claude's fast mode is said in usage's speed ("fast"), not in
// service_tier, which stays "standard" for a fast reply. The tier the
// reply served was read as "standard" (upstreamTier), so the call was
// priced at the standard rate, about half of what the fast tier bills.
func TestFastSpeedIsTheServedTier(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		// the reply #8148 saw: upstream ran fast, service_tier stayed standard
		{`{"id":"m1","type":"message_start","message":{"usage":{"input_tokens":20,"output_tokens":169,"service_tier":"standard","speed":"fast"}}}`, "fast"},
		{`{"type":"message_delta","usage":{"input_tokens":20,"output_tokens":169,"service_tier":"standard","speed":"fast"}}`, "fast"},
		// a fast speed beside a priority tier still serves fast
		{`{"id":"m1","type":"message_start","message":{"usage":{"service_tier":"priority","speed":"fast"}}}`, "fast"},
		// the shapes said before are kept as they were
		{`{"id":"m1","type":"message_start","message":{"usage":{"input_tokens":20,"service_tier":"standard"}}}`, "standard"},
		{`{"id":"m1","type":"message_start","message":{"usage":{"input_tokens":20,"speed":"standard"}}}`, ""},
		{`{"id":"r1","object":"chat.completion.chunk","service_tier":"priority","choices":[]}`, "priority"},
		{`{"type":"response.completed","response":{"id":"r1","service_tier":"priority","usage":{}}}`, "priority"},
	} {
		if got := upstreamTier([]byte(c.body)); got != c.want {
			t.Errorf("%s: served tier %q, want %q (a fast reply was served as the standard tier, the call priced at the standard price)", c.body, got, c.want)
		}
	}

	s := &usageSniffer{}
	s.parse([]byte(`{"type":"message_start","message":{"usage":{"input_tokens":20,"output_tokens":169,"service_tier":"standard","speed":"fast"}}}`))
	if s.u.Tier != "fast" {
		t.Errorf("sniffer: tier %q, want \"fast\" (upstream ran fast, the record kept the standard tier)", s.u.Tier)
	}
}
