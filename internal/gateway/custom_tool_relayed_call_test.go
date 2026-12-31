package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// piCodemodeRequest is Pi 1.8.0's request with supportsOpenAIGrammarTools
// on, cut to its tools: codemode as the custom grammar tool it sends a
// Responses GPT, read as a function.
const piCodemodeRequest = `{"model":"relay/gpt-6.3-astra","stream":%t,"store":false,` +
	`"input":[{"role":"user","content":[{"type":"input_text","text":"run it"}]}],` +
	`"tools":[{"type":"custom","name":"codemode","description":"Run JavaScript.","format":{"type":"grammar","syntax":"lark","definition":"start: /.+/"}},` +
	`{"type":"function","name":"read","description":"Read a file.","parameters":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]},"strict":false},` +
	`{"type":"namespace","name":"tools","tools":[{"type":"custom","name":"apply_patch","description":"Patch.","format":{"type":"text"}}]}]}`

// relayedCallStream is a relay's model calling name as a function, the
// arguments in two pieces, as a relay that offered the custom tool as a
// function streams it, each event under its event: line.
func relayedCallStream(name, args string) string {
	half := len(args) / 2
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	call := `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"` + name + `","arguments":` + q(args) + `,"status":"completed"}`
	ev := func(typ, data string) string { return "event: " + typ + "\ndata: " + data }
	return sse(
		ev("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`),
		ev("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"`+name+`","arguments":""}}`),
		ev("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":`+q(args[:half])+`}`),
		ev("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":`+q(args[half:])+`}`),
		ev("response.function_call_arguments.done", `{"type":"response.function_call_arguments.done","item_id":"fc_1","output_index":0,"arguments":`+q(args)+`}`),
		ev("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":`+call+`}`),
		ev("response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[`+call+`],"usage":{"input_tokens":10,"output_tokens":5}}}`),
	)
}

// A relay that offers its model a custom tool as a function hands the
// call back as a function_call with {"input": …}. magpie relayed it as it
// came, and Pi, which sent codemode as a custom tool since e8d63ca873 told
// it Responses models take grammar tools, stored {"input": …} where it
// reads {"code": …}: its next turn threw "Grammar tool call \"codemode\"
// requires argument \"code\" to be a string" (fylcr on Discord, a GPT-6.3
// Astra on two relays). The call now reaches the client as the custom
// tool's call, streamed as its input, as magpie's own translation gives
// it; Codex's apply_patch in a namespace likewise. A declared function's
// call, and a call the relay made custom itself, go as they came.
func TestRelayedFunctionCallToCustomToolGoesBackCustom(t *testing.T) {
	const code = "const r = await read({path: \"a.txt\"});\nconsole.log(\"done\\n\", r);"
	argsOf := func(key string) string { b, _ := json.Marshal(map[string]string{key: code}); return string(b) }
	for _, tt := range []struct {
		name, tool, args string
		stream           bool
		custom           bool // the client gets a custom_tool_call
		input            string
		namespace        string
	}{
		{name: "stream", tool: "codemode", args: argsOf("input"), stream: true, custom: true, input: code},
		{name: "whole", tool: "codemode", args: argsOf("input"), custom: true, input: code},
		{name: "another key", tool: "codemode", args: argsOf("code"), stream: true, custom: true, input: code},
		{name: "namespaced", tool: "tools__apply_patch", args: argsOf("input"), stream: true, custom: true, input: code, namespace: "tools"},
		{name: "declared function", tool: "read", args: `{"path":"a.txt"}`, stream: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fresh(t)
			noRests()
			t.Cleanup(noRests)
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.ReadAll(r.Body)
				if !tt.stream {
					w.Header().Set("Content-Type", "application/json")
					b, _ := json.Marshal(tt.args)
					io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","output":[{"type":"function_call","id":"fc_1","call_id":"call_1","name":"`+tt.tool+`","arguments":`+string(b)+`,"status":"completed"}],"usage":{"input_tokens":10,"output_tokens":5}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, relayedCallStream(tt.tool, tt.args))
			}))
			t.Cleanup(relay.Close)
			if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{"gpt-6.3-astra"}, Responses: relay.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(fmt.Sprintf(piCodemodeRequest, tt.stream)))
			req.Header.Set("User-Agent", "pi/1.8.0 (darwin; node/v22.22.0; arm64)")
			New().Handler().ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}

			var items []map[string]any // the call as each item the client got has it
			var streamed, doneInput string
			var sawArgs, sawInputDone bool
			if !tt.stream {
				var res struct {
					Output []map[string]any `json:"output"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
					t.Fatalf("%v: %s", err, rec.Body)
				}
				items = res.Output
			}
			for block := range strings.SplitSeq(rec.Body.String(), "\n\n") {
				var evName, data string
				for line := range strings.SplitSeq(block, "\n") {
					if v, ok := strings.CutPrefix(line, "event: "); ok {
						evName = v
					} else if v, ok := strings.CutPrefix(line, "data: "); ok {
						data = v
					}
				}
				if data == "" || data == "[DONE]" {
					continue
				}
				var ev map[string]any
				if err := json.Unmarshal([]byte(data), &ev); err != nil {
					t.Fatalf("%v: %s", err, data)
				}
				if evName != "" && evName != ev["type"] {
					t.Errorf("event: %s over a %v event", evName, ev["type"])
				}
				switch ev["type"] {
				case "response.output_item.added", "response.output_item.done":
					it, _ := ev["item"].(map[string]any)
					items = append(items, it)
				case "response.completed":
					out, _ := ev["response"].(map[string]any)["output"].([]any)
					for _, it := range out {
						im, _ := it.(map[string]any)
						items = append(items, im)
					}
				case "response.function_call_arguments.delta", "response.function_call_arguments.done":
					sawArgs = true
				case "response.custom_tool_call_input.delta":
					d, _ := ev["delta"].(string)
					streamed += d
				case "response.custom_tool_call_input.done":
					sawInputDone = true
					doneInput, _ = ev["input"].(string)
				}
			}
			if len(items) == 0 {
				t.Fatalf("no call reached the client:\n%s", rec.Body)
			}
			for _, it := range items {
				if !tt.custom {
					if it["type"] != "function_call" || it["name"] != tt.tool {
						t.Errorf("a declared function's call changed: %v", it)
					}
					continue
				}
				want := tt.tool
				if tt.namespace != "" {
					want = "apply_patch"
				}
				if it["type"] != "custom_tool_call" || it["name"] != want || it["arguments"] != nil {
					t.Fatalf("the client got %v, not a custom_tool_call to %s", it, want)
				}
				if ns, _ := it["namespace"].(string); ns != tt.namespace {
					t.Errorf("namespace %q, want %q", ns, tt.namespace)
				}
				if in, _ := it["input"].(string); in != tt.input && !(in == "" && it["status"] == nil) {
					t.Errorf("input %q, want %q", in, tt.input)
				}
			}
			if !tt.stream {
				return
			}
			if !tt.custom {
				if !sawArgs || sawInputDone {
					t.Errorf("a declared function's arguments events changed:\n%s", rec.Body)
				}
				return
			}
			if sawArgs {
				t.Errorf("a custom call's arguments went as a function's:\n%s", rec.Body)
			}
			if !sawInputDone || doneInput != tt.input {
				t.Errorf("custom_tool_call_input.done %v %q, want %q", sawInputDone, doneInput, tt.input)
			}
			if tt.args == argsOf("input") && streamed != tt.input {
				t.Errorf("streamed input %q, want %q", streamed, tt.input)
			}
		})
	}
}

// #11901: a relay can add a custom_tool_call and then stream its JSON
// argument wrapper under function_call_arguments, sometimes after giving
// the wrapper's opening bytes as a custom_tool_call_input delta. Pi reads
// only the custom input deltas for that item, so the stray `{"` makes its
// accumulated input a non-prefix of the final input and aborts codemode.
// Every upstream delta must stay one ordered custom input delta, with its
// identity and sequence number, while a native custom stream stays as it
// came.
func TestRelayedCustomToolMixedArgumentDeltas(t *testing.T) {
	const (
		code   = "const [grepRes, readRes] = await Promise.all([\n  tools.grep({ pattern: \"TODO\" }),\n  tools.read({ path: \"README.md\" }),\n]);\nconsole.log(grepRes, readRes);"
		itemID = "msg_74c735cb-04e3-4e11-96f8-3ff42255d306"
		callID = "call_00_XuF2AGNvPWk9BLlGvHiN4395"
	)
	encoded, err := json.Marshal(code)
	if err != nil {
		t.Fatal(err)
	}
	body := string(encoded[1 : len(encoded)-1])
	type delta struct {
		typ, text string
	}
	for _, tt := range []struct {
		name   string
		input  string
		deltas []delta
	}{
		{name: "custom prefix then function arguments", deltas: []delta{
			{typ: "response.custom_tool_call_input.delta", text: `{"`},
			{typ: "response.function_call_arguments.delta", text: `input": "`},
			{typ: "response.function_call_arguments.delta", text: body},
			{typ: "response.function_call_arguments.delta", text: `"}`},
		}},
		{name: "function arguments only", deltas: []delta{
			{typ: "response.function_call_arguments.delta", text: `{"input": "`},
			{typ: "response.function_call_arguments.delta", text: body},
			{typ: "response.function_call_arguments.delta", text: `"}`},
		}},
		{name: "native custom input", deltas: []delta{
			{typ: "response.custom_tool_call_input.delta", text: code[:49]},
			{typ: "response.custom_tool_call_input.delta", text: code[49:101]},
			{typ: "response.custom_tool_call_input.delta", text: code[101:]},
		}},
		{name: "native ambiguous prefix", input: `{"raw`, deltas: []delta{
			{typ: "response.custom_tool_call_input.delta", text: `{"`},
			{typ: "response.custom_tool_call_input.delta", text: "raw"},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fresh(t)
			noRests()
			t.Cleanup(noRests)
			wantInput := tt.input
			if wantInput == "" {
				wantInput = code
			}
			q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
			event := func(typ, data string) string { return "event: " + typ + "\ndata: " + data }
			item := `{"type":"custom_tool_call","id":"` + itemID + `","call_id":"` + callID + `","name":"codemode","input":""}`
			blocks := []string{
				event("response.created", `{"type":"response.created","sequence_number":47,"response":{"id":"resp_1","status":"in_progress","output":[]}}`),
				event("response.output_item.added", `{"type":"response.output_item.added","sequence_number":48,"output_index":1,"item":`+item+`}`),
			}
			for i, d := range tt.deltas {
				data := `{"type":"` + d.typ + `","sequence_number":` + fmt.Sprint(49+i) + `,"output_index":1,"item_id":"` + itemID + `","delta":` + q(d.text)
				if d.typ == "response.custom_tool_call_input.delta" {
					data += `,"call_id":"` + callID + `"`
				}
				blocks = append(blocks, event(d.typ, data+`}`))
			}
			doneSeq := 49 + len(tt.deltas)
			blocks = append(blocks,
				event("response.custom_tool_call_input.done", `{"type":"response.custom_tool_call_input.done","sequence_number":`+fmt.Sprint(doneSeq)+`,"output_index":1,"item_id":"`+itemID+`","call_id":"`+callID+`","input":`+q(wantInput)+`}`),
				event("response.output_item.done", `{"type":"response.output_item.done","sequence_number":`+fmt.Sprint(doneSeq+1)+`,"output_index":1,"item":{"type":"custom_tool_call","id":"`+itemID+`","call_id":"`+callID+`","name":"codemode","input":`+q(wantInput)+`,"status":"completed"}}`),
				event("response.completed", `{"type":"response.completed","sequence_number":`+fmt.Sprint(doneSeq+2)+`,"response":{"id":"resp_1","status":"completed","output":[{"type":"custom_tool_call","id":"`+itemID+`","call_id":"`+callID+`","name":"codemode","input":`+q(wantInput)+`,"status":"completed"}],"usage":{"input_tokens":10,"output_tokens":5}}}`),
			)
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, sse(blocks...))
			}))
			t.Cleanup(relay.Close)
			if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{"gpt-6.3-astra"}, Responses: relay.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(fmt.Sprintf(piCodemodeRequest, true)))
			req.Header.Set("User-Agent", "pi/1.12.0 (linux; node/v22.22.0; x64)")
			New().Handler().ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}

			var streamed, doneInput string
			var gotDeltas []map[string]any
			var doneCount, functionDeltas int
			for block := range strings.SplitSeq(rec.Body.String(), "\n\n") {
				var evName, data string
				for line := range strings.SplitSeq(block, "\n") {
					if v, ok := strings.CutPrefix(line, "event: "); ok {
						evName = v
					} else if v, ok := strings.CutPrefix(line, "data: "); ok {
						data = v
					}
				}
				if data == "" || data == "[DONE]" {
					continue
				}
				var ev map[string]any
				if err := json.Unmarshal([]byte(data), &ev); err != nil {
					t.Fatalf("%v: %s", err, data)
				}
				if evName != "" && evName != ev["type"] {
					t.Errorf("event: %s over a %v event", evName, ev["type"])
				}
				switch ev["type"] {
				case "response.function_call_arguments.delta", "response.function_call_arguments.done":
					functionDeltas++
				case "response.custom_tool_call_input.delta":
					d, _ := ev["delta"].(string)
					streamed += d
					gotDeltas = append(gotDeltas, ev)
				case "response.custom_tool_call_input.done":
					doneCount++
					doneInput, _ = ev["input"].(string)
					if ev["item_id"] != itemID || ev["call_id"] != callID || ev["output_index"] != float64(1) || ev["sequence_number"] != float64(doneSeq) {
						t.Errorf("done identity changed: %v", ev)
					}
				}
			}
			if functionDeltas != 0 {
				t.Errorf("%d function argument events reached the custom tool client:\n%s", functionDeltas, rec.Body)
			}
			if len(gotDeltas) != len(tt.deltas) {
				t.Fatalf("got %d custom input deltas, want one for each of %d upstream deltas:\n%s", len(gotDeltas), len(tt.deltas), rec.Body)
			}
			for i, ev := range gotDeltas {
				if ev["item_id"] != itemID || ev["output_index"] != float64(1) || ev["sequence_number"] != float64(49+i) {
					t.Errorf("delta %d identity or order changed: %v", i, ev)
				}
				wantCallID := ""
				if tt.deltas[i].typ == "response.custom_tool_call_input.delta" {
					wantCallID = callID
				}
				if call, _ := ev["call_id"].(string); call != wantCallID {
					t.Errorf("delta %d call_id %q, want %q", i, call, wantCallID)
				}
				if strings.HasPrefix(tt.name, "native ") && ev["delta"] != tt.deltas[i].text {
					t.Errorf("native delta %d changed: %q, want %q", i, ev["delta"], tt.deltas[i].text)
				}
			}
			if streamed != wantInput {
				t.Errorf("streamed input %q, want %q", streamed, wantInput)
			}
			if doneCount != 1 || doneInput != wantInput {
				t.Errorf("custom input done count %d, input %q; want one with %q", doneCount, doneInput, wantInput)
			}
		})
	}
}

// The one-event look-ahead is independent of network chunks and of other
// items interleaved in the stream. A second ambiguous prefix must not
// displace the first, and an unresolved native prefix still flushes in its
// original place.
func TestRelayedCustomToolMixedDeltasAcrossWrites(t *testing.T) {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	event := func(typ, data string) string { return "event: " + typ + "\ndata: " + data }
	added := func(seq, index int, id string) string {
		return event("response.output_item.added", fmt.Sprintf(`{"type":"response.output_item.added","sequence_number":%d,"output_index":%d,"item":{"type":"custom_tool_call","id":%q,"name":"codemode","input":""}}`, seq, index, id))
	}
	delta := func(typ string, seq, index int, id, text string) string {
		return event(typ, fmt.Sprintf(`{"type":%q,"sequence_number":%d,"output_index":%d,"item_id":%q,"delta":%s}`, typ, seq, index, id, q(text)))
	}
	text := func(seq int, s string) string {
		return event("response.output_text.delta", fmt.Sprintf(`{"type":"response.output_text.delta","sequence_number":%d,"output_index":0,"item_id":"msg_0","content_index":0,"delta":%s}`, seq, q(s)))
	}
	done := func(seq, index int, id, input string) string {
		return event("response.custom_tool_call_input.done", fmt.Sprintf(`{"type":"response.custom_tool_call_input.done","sequence_number":%d,"output_index":%d,"item_id":%q,"input":%s}`, seq, index, id, q(input)))
	}
	raw := sse(
		added(1, 1, "ctc_1"),
		added(2, 2, "ctc_2"),
		delta("response.custom_tool_call_input.delta", 3, 1, "ctc_1", `{"`),
		text(4, "between"),
		delta("response.custom_tool_call_input.delta", 5, 2, "ctc_2", `{"`),
		delta("response.custom_tool_call_input.delta", 6, 2, "ctc_2", "raw"),
		delta("response.function_call_arguments.delta", 7, 1, "ctc_1", `input": "x"}`),
		done(8, 1, "ctc_1", "x"),
		done(9, 2, "ctc_2", `{"raw`),
		added(10, 3, "ctc_3"),
		delta("response.custom_tool_call_input.delta", 11, 3, "ctc_3", `{"`),
		text(12, "end"),
	)
	for _, size := range []int{1, 2, 3, 7, 31, len(raw)} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s := &nsTidy{named: map[string]nsTool{"codemode": {Name: "codemode", Custom: true}}, sse: true}
			var out []byte
			for off := 0; off < len(raw); {
				n := min(size, len(raw)-off)
				out = append(out, s.write([]byte(raw[off:off+n]))...)
				off += n
			}
			out = append(out, s.flush()...)
			var got []map[string]any
			for block := range strings.SplitSeq(string(out), "\n\n") {
				var evName, data string
				for line := range strings.SplitSeq(block, "\n") {
					if v, ok := strings.CutPrefix(line, "event: "); ok {
						evName = v
					} else if v, ok := strings.CutPrefix(line, "data: "); ok {
						data = v
					}
				}
				if data == "" {
					continue
				}
				var ev map[string]any
				if err := json.Unmarshal([]byte(data), &ev); err != nil {
					t.Fatalf("%v: %s", err, data)
				}
				if evName != ev["type"] {
					t.Errorf("event: %s over a %v event", evName, ev["type"])
				}
				got = append(got, ev)
			}
			if len(got) != 12 {
				t.Fatalf("got %d events, want 12:\n%s", len(got), out)
			}
			wantDelta := map[int]string{3: "", 5: `{"`, 6: "raw", 7: "x", 11: `{"`}
			for i, ev := range got {
				seq := i + 1
				if ev["sequence_number"] != float64(seq) {
					t.Fatalf("event %d has sequence %v; events reordered:\n%s", i, ev["sequence_number"], out)
				}
				if ev["type"] == "response.function_call_arguments.delta" || ev["type"] == "response.function_call_arguments.done" {
					t.Errorf("function argument event %d reached the custom client", seq)
				}
				if want, ok := wantDelta[seq]; ok {
					if ev["type"] != "response.custom_tool_call_input.delta" || ev["delta"] != want {
						t.Errorf("delta %d = %v %q, want custom input %q", seq, ev["type"], ev["delta"], want)
					}
				}
			}
		})
	}
}
