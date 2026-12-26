package gateway

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// #10257: native Gemini clients (such as Antigravity Desktop IDE) omit id on
// historical functionCall/functionResponse parts. decodeGemini must synthesize
// deterministic ordinal IDs (call_g_1, call_g_2, ...) so consecutive turns
// produce byte-identical translated prefixes across Chat (including synthetic
// tool-image follow-up messages for agy-tui), Anthropic and Responses, and
// skip any explicit IDs already present in g.Contents.
func TestGeminiIdlessCallIDsDeterministicPrefix(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	prefixContents := `{"role":"user","parts":[{"text":"inspect shot.png"}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"read_file","args":{"path":"shot.png"}}}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"read_file","response":{"output":"ok"},"parts":[{"inlineData":{"mimeType":"image/png","data":"` + tinyPNG + `"}}]}}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"read_file","args":{"path":"a.go"}}},{"functionCall":{"name":"read_file","args":{"path":"b.go"}}}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"read_file","response":{"output":"pkg a"}}},{"functionResponse":{"name":"read_file","response":{"output":"pkg b"}}}]}`

	turn1Body := []byte(`{"contents":[` + prefixContents + `]}`)
	turn2Body := []byte(`{"contents":[` + prefixContents + `,` +
		`{"role":"model","parts":[{"text":"looks good"}]},` +
		`{"role":"user","parts":[{"text":"now check c.go"}]}]}`)

	r1, err := parseGemini(turn1Body)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := parseGemini(turn2Body)
	if err != nil {
		t.Fatal(err)
	}

	// Deterministic IDs across separate parseGemini calls
	var ids1, ids2 []string
	for _, m := range r1.Messages {
		for _, p := range m.Parts {
			if p.Kind == ToolCall {
				ids1 = append(ids1, p.ID)
			}
			if p.Kind == ToolResult {
				ids1 = append(ids1, "res:"+p.CallID)
			}
		}
	}
	for _, m := range r2.Messages[:len(r1.Messages)] {
		for _, p := range m.Parts {
			if p.Kind == ToolCall {
				ids2 = append(ids2, p.ID)
			}
			if p.Kind == ToolResult {
				ids2 = append(ids2, "res:"+p.CallID)
			}
		}
	}
	wantIDs := []string{"call_g_1", "res:call_g_1", "call_g_2", "call_g_3", "res:call_g_2", "res:call_g_3"}
	if strings.Join(ids1, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("turn1 ids = %v, want %v", ids1, wantIDs)
	}
	if strings.Join(ids2, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("turn2 prefix ids = %v, want %v", ids2, wantIDs)
	}

	// Byte-identical translated prefixes across Chat (including synthetic image user message), Anthropic and Responses
	for _, tc := range []struct {
		name  string
		proto provider.Protocol
		field string
	}{
		{"chat", provider.Chat, "messages"},
		{"anthropic", provider.Anthropic, "messages"},
		{"responses", provider.Responses, "input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b1, err := build(tc.proto, r1, "gpt-5.5", "", false)
			if err != nil {
				t.Fatalf("turn1 build: %v", err)
			}
			b2, err := build(tc.proto, r2, "gpt-5.5", "", false)
			if err != nil {
				t.Fatalf("turn2 build: %v", err)
			}
			a1 := gjson.GetBytes(b1, tc.field).Array()
			a2 := gjson.GetBytes(b2, tc.field).Array()
			if len(a1) == 0 || len(a2) <= len(a1) {
				t.Fatalf("%s lengths: turn1=%d turn2=%d", tc.name, len(a1), len(a2))
			}
			for i := range a1 {
				got1, got2 := a1[i].Raw, a2[i].Raw
				// Anthropic places a moving ephemeral cache_control breakpoint on
				// the final user message of each request, so only that trailing
				// message differs in cache_control once another turn is appended.
				if tc.proto == provider.Anthropic && i == len(a1)-1 {
					got1 = strings.ReplaceAll(got1, `,"cache_control":{"type":"ephemeral"}`, "")
					got2 = strings.ReplaceAll(got2, `,"cache_control":{"type":"ephemeral"}`, "")
				}
				if !bytes.Equal([]byte(got1), []byte(got2)) {
					t.Fatalf("%s prefix[%d] drifted across turns:\nturn1: %s\nturn2: %s", tc.name, i, a1[i].Raw, a2[i].Raw)
				}
			}
			if tc.proto == provider.Chat && !strings.Contains(string(b1), "[From the result of read_file (tool call call_g_1):]") {
				t.Errorf("chat synthetic image follow-up missing deterministic call_g_1: %s", b1)
			}
		})
	}
}

func TestGeminiIdlessCallIDsSkipExplicitCollisions(t *testing.T) {
	body := []byte(`{"contents":[
		{"role":"user","parts":[{"text":"go"}]},
		{"role":"model","parts":[
			{"functionCall":{"name":"a","args":{}}},
			{"functionCall":{"id":"call_g_1","name":"b","args":{}}},
			{"functionCall":{"name":"c","args":{}}}
		]},
		{"role":"user","parts":[
			{"functionResponse":{"name":"a","response":{"ok":true}}},
			{"functionResponse":{"id":"call_g_1","name":"b","response":{"ok":true}}},
			{"functionResponse":{"name":"c","response":{"ok":true}}},
			{"functionResponse":{"id":"call_g_3","name":"d","response":{"ok":true}}}
		]}
	]}`)
	r, err := parseGemini(body)
	if err != nil {
		t.Fatal(err)
	}
	var calls, results []string
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			switch p.Kind {
			case ToolCall:
				calls = append(calls, p.Name+"="+p.ID)
			case ToolResult:
				results = append(results, p.Name+"="+p.CallID)
			}
		}
	}
	// call_g_1 and call_g_3 are explicitly present in g.Contents, so the two
	// id-less calls must get call_g_2 and call_g_4 without colliding.
	if got, want := strings.Join(calls, ","), "a=call_g_2,b=call_g_1,c=call_g_4"; got != want {
		b, _ := json.Marshal(r.Messages)
		t.Fatalf("calls = %q, want %q (messages=%s)", got, want, b)
	}
	if got, want := strings.Join(results, ","), "a=call_g_2,b=call_g_1,c=call_g_4,d=call_g_3"; got != want {
		t.Fatalf("results = %q, want %q", got, want)
	}
}

// #11576: an id on just the result is enough for a single adjacent pair.
// The output belongs in one tool result, not in the user's words beside
// an invented interruption.
func TestGeminiCallAndResultIDs(t *testing.T) {
	const id = `"id":"lookup_42",`
	for _, tc := range []struct{ call, result, want string }{
		{id, id, "lookup_42"}, {"", "", "call_g_1"}, {id, "", "lookup_42"}, {"", id, "lookup_42"},
	} {
		r, err := parseGemini([]byte(`{"contents":[
			{"role":"user","parts":[{"text":"Look up item 7"}]},
			{"role":"model","parts":[{"thoughtSignature":"c2ln","functionCall":{` + tc.call + `"name":"lookup","args":{"item":7}}}]},
			{"role":"user","parts":[{"functionResponse":{` + tc.result + `"name":"lookup","response":{"output":"green"}}}]}],
			"tools":[{"functionDeclarations":[{"name":"lookup"}]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		call, result := r.Messages[1].Parts[0], r.Messages[2].Parts[0]
		if call.ID != tc.want || result.CallID != tc.want || call.Signature != "c2ln" || string(call.Args) != `{"item":7}` {
			t.Errorf("call %q, result %q, want %q; signature %q args %s", call.ID, result.CallID, tc.want, call.Signature, call.Args)
		}
		for _, p := range []provider.Protocol{provider.Chat, provider.Anthropic, provider.Responses} {
			b, err := build(p, r, "example-model", "", false)
			if err != nil {
				t.Fatal(err)
			}
			get := func(path string) string { return gjson.GetBytes(b, path).String() }
			ok := false
			switch p {
			case provider.Chat:
				ok = get("messages.#") == "3" && get("messages.1.tool_calls.0.id") == tc.want && get("messages.2.role") == "tool" &&
					get("messages.2.tool_call_id") == tc.want && get("messages.2.content") == "green"
			case provider.Anthropic:
				ok = get("messages.#") == "3" && get("messages.1.content.0.id") == tc.want && get("messages.2.content.0.type") == "tool_result" &&
					get("messages.2.content.0.tool_use_id") == tc.want && get("messages.2.content.0.content") == "green" &&
					get("messages.2.content.#") == "1" && get("messages.2.content.0.is_error") != "true"
			case provider.Responses:
				ok = get("input.#") == "3" && get("input.1.call_id") == tc.want && get("input.2.type") == "function_call_output" &&
					get("input.2.call_id") == tc.want && get("input.2.output") == "green"
			}
			if !ok || bytes.Count(b, []byte("green")) != 1 {
				t.Errorf("%s: want one answer to %q, got %s", p, tc.want, b)
			}
		}
	}
}

func TestGeminiResultIDNeedsOnePair(t *testing.T) {
	const call = `{"functionCall":{"name":"lookup","args":{}}}`
	const result = `{"functionResponse":{"name":"lookup","id":"r","response":{"output":"ok"}}}`
	turn := func(parts string) string { return `{"role":"model","parts":[` + parts + `]}` }
	pair := turn(call) + "," + turn(result)
	for name, contents := range map[string]string{
		"parallel calls":   turn(call+","+call) + "," + turn(result),
		"several results":  turn(call) + "," + turn(result+`,{"functionResponse":{"name":"other","id":"s"}}`),
		"mixed":            turn(call) + "," + turn(result+","+call),
		"other name":       turn(call) + "," + turn(strings.Replace(result, "lookup", "other", 1)),
		"unnamed":          strings.ReplaceAll(pair, "lookup", ""),
		"later turn":       turn(call) + "," + turn(`{"text":"later"}`) + "," + turn(result),
		"intervening text": turn(call+`,{"text":"wait"}`) + "," + turn(result),
		"also a call":      turn(call) + "," + turn(strings.Replace(result, `"functionResponse"`, `"functionCall":{"name":"other"},"functionResponse"`, 1)),
		"already open":     turn(call) + "," + pair,
		"reused":           pair + "," + turn(`{"functionCall":{"id":"r","name":"other"}}`),
		"repeated":         pair + "," + turn(result),
		"conflict":         strings.Replace(pair, `"args"`, `"id":"c","args"`, 1),
	} {
		r, err := parseGemini([]byte(`{"contents":[` + contents + `]}`))
		if err != nil {
			t.Fatal(err)
		}
		if name == "conflict" && r.Messages[0].Parts[0].ID != "c" {
			t.Error("explicit call id changed")
		}
		for _, m := range r.Messages {
			for _, p := range m.Parts {
				if p.Kind == ToolCall && p.Name != "other" && p.ID == "r" {
					t.Errorf("%s: guessed a match", name)
				}
			}
		}
	}
	// Thought before the call, background status after the result
	// (#650, #8872). Still consume the ordinal for that id-less call.
	r, err := parseGemini([]byte(`{"contents":[` + turn(`{"thought":true,"text":"thinking"},`+call) + "," + turn(result+`,{"text":"done"}`) + "," + turn(call) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if r.Messages[0].Parts[1].ID != "r" || r.Messages[1].Parts[0].CallID != "r" || r.Messages[1].Parts[1].Text != "done" || r.Messages[2].Parts[0].ID != "call_g_2" {
		t.Errorf("paired call or later ordinal changed: %+v", r.Messages)
	}
}
