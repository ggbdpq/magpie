package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A chained magpie — a remote one fronting a plugin's provider — fills the
// message_start it tells its client with its own prompt estimate
// (start_usage.go), for the client's meter alone. Relayed on, the fill is
// not a count of the reply: the reply's message_delta carries
// magpie_estimated over a zero input, and the start's number booked
// beside it billed a prompt that never was (#10445): the caller recorded
// in 97163, cache read 0, out 0, for a reply whose vendor counted none of
// it. Every face that books such a reply — the streamed translate, the
// whole translate, the relayed reply's sniff — drops the stand-in. An
// upstream that marks nothing is booked as it is told.
const agyStartFillUsage = `{"input_tokens":97163,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}`

// agyFilledStream is a chained magpie's reply: its message_start filled
// with the prompt estimate, its delta telling the usage string given.
func agyFilledStream(usage string) string {
	return "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","model":"m1","content":[],"stop_reason":null,"stop_sequence":null,"usage":` + agyStartFillUsage + `}}` + "\n\n" +
		"event: content_block_start\n" +
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}` + "\n\n" +
		"event: content_block_stop\n" +
		`data: {"type":"content_block_stop","index":0}` + "\n\n" +
		"event: message_delta\n" +
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":` + usage + `}` + "\n\n" +
		"event: message_stop\n" +
		`data: {"type":"message_stop"}` + "\n\n"
}

// The faces a chained magpie's reply takes on the caller: relayed as it
// came to an Anthropic client, translated streamed, and translated whole
// for a Chat client.
var agyChainedFaces = []struct{ name, path, request string }{
	{"relayed, streamed", "/v1/messages", `{"model":"m1","max_tokens":20,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	{"translated, streamed", "/v1/chat/completions", `{"model":"m1","max_tokens":20,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	{"translated, whole", "/v1/chat/completions", `{"model":"m1","max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`},
}

func TestChainedStartFillBooksNothing(t *testing.T) {
	type counts struct{ in, read, write, out int }
	for _, c := range agyChainedFaces {
		t.Run(c.name, func(t *testing.T) {
			f := &fake{reply: agyFilledStream(agySameGenUsage)}
			setup(t, provider.Anthropic, f)
			if code, body := post(t, c.path, c.request); code != 200 {
				t.Fatalf("%d %s", code, body)
			}
			if r := lastUsage(t); (counts{r.Input, r.CacheRead, r.CacheWrite, r.Output}) != (counts{}) {
				t.Errorf("the start's fill was booked as the reply's: in %d, cache read %d, cache write %d, out %d; want all zero — the fill is the chained magpie's meter, not a count", r.Input, r.CacheRead, r.CacheWrite, r.Output)
			}
		})
	}
}

// An upstream that marks nothing is booked as it is told: a native one
// repeats its counts on the delta, and a plugin's delta that counts its
// own input books it over the start's.
func TestChainedStartFillKeepsUnmarkedCounts(t *testing.T) {
	type counts struct{ in, read, write, out int }
	for _, c := range agyChainedFaces {
		t.Run(c.name, func(t *testing.T) {
			for _, g := range []struct {
				name  string
				usage string
				want  counts
			}{
				{"a native delta repeats its counts", `{"input_tokens":97163,"cache_read_input_tokens":153330,"cache_creation_input_tokens":0,"output_tokens":7}`, counts{97163, 153330, 0, 7}},
				{"a marked delta that counts its own input", agyTwoCallsUsage, counts{2582 + 2355, 83270 + 83803, 0, 553}},
			} {
				f := &fake{reply: agyFilledStream(g.usage)}
				setup(t, provider.Anthropic, f)
				if code, body := post(t, c.path, c.request); code != 200 {
					t.Fatalf("%s: %d %s", g.name, code, body)
				}
				if r := lastUsage(t); (counts{r.Input, r.CacheRead, r.CacheWrite, r.Output}) != g.want {
					t.Errorf("%s: booked in %d, cache read %d, cache write %d, out %d; want %d, %d, %d, %d", g.name, r.Input, r.CacheRead, r.CacheWrite, r.Output, g.want.in, g.want.read, g.want.write, g.want.out)
				}
			}
		})
	}
}
