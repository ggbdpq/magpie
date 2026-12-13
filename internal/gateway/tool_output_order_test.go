package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

// outBlock is one block of a built function_call_output's output, as a
// Responses upstream reads it.
type outBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ImageURL string `json:"image_url"`
}

// outputBlocks is the output of a built request's function_call_output: its
// blocks, or the whole output when it went as a plain string, which no
// block view can be read from.
func outputBlocks(t *testing.T, body []byte) ([]outBlock, string) {
	t.Helper()
	var q struct {
		Input []struct {
			Type   string          `json:"type"`
			Output json.RawMessage `json:"output"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	for _, it := range q.Input {
		if it.Type != "function_call_output" {
			continue
		}
		var blocks []outBlock
		if err := json.Unmarshal(it.Output, &blocks); err == nil && blocks != nil {
			return blocks, ""
		}
		return nil, string(it.Output)
	}
	t.Fatalf("no function_call_output: %s", body)
	return nil, ""
}

// blocksMismatch says how a built output's blocks differ from the ones
// wanted, "" when they don't: a want in quotes is the whole output expected
// as one plain string, anything else is a block list.
func blocksMismatch(got []outBlock, gotString, want string) string {
	if strings.HasPrefix(want, `"`) {
		if gotString != want {
			return want + ", got " + gotString
		}
		return ""
	}
	if gotString != "" || got == nil {
		return want + ", got the plain string " + gotString
	}
	var wantBlocks []outBlock
	if err := json.Unmarshal([]byte(want), &wantBlocks); err != nil {
		panic(err)
	}
	if len(got) != len(wantBlocks) {
		return want + ", got " + gotJSON(got)
	}
	for i, b := range got {
		if b != wantBlocks[i] {
			return want + ", got " + gotJSON(got)
		}
	}
	return ""
}

func gotJSON(got []outBlock) string {
	b, _ := json.Marshal(got)
	return string(b)
}

// toolResultBody is a Messages client's request whose tool result holds
// blocks, as Claude Code sends a screenshot tool's answer.
func toolResultBody(blocks string) []byte {
	r, err := parseAnthropic([]byte(`{"model":"m","max_tokens":32,"messages":[
		{"role":"user","content":"look"},
		{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[` + blocks + `]}]}]}`))
	if err != nil {
		panic(err)
	}
	return buildResponses(r, "m", "api.example.com", false)
}

// A tool result's text and image blocks reach a Responses upstream in the
// order the client sent them, one block each (#10036): the text was merged
// into one input_text ahead of every image, so where an image stood between
// the words was lost, and two text blocks were merged into one string.
func TestToolResultBlockOrderToResponses(t *testing.T) {
	const img = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngA + `"}}`
	for _, tc := range []struct {
		name, blocks, want string
	}{
		{"text, image, text", `{"type":"text","text":"A"},` + img + `,{"type":"text","text":"B"}`,
			`[{"type":"input_text","text":"A"},{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"},{"type":"input_text","text":"B"}]`},
		{"two texts", `{"type":"text","text":"A"},{"type":"text","text":"B"}`,
			`[{"type":"input_text","text":"A"},{"type":"input_text","text":"B"}]`},
		{"image first", img + `,{"type":"text","text":"A"},{"type":"text","text":"B"}`,
			`[{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"},{"type":"input_text","text":"A"},{"type":"input_text","text":"B"}]`},
		{"image last", `{"type":"text","text":"A"},{"type":"text","text":"B"},` + img,
			`[{"type":"input_text","text":"A"},{"type":"input_text","text":"B"},{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"}]`},
		{"text then image", `{"type":"text","text":"A"},` + img,
			`[{"type":"input_text","text":"A"},{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"}]`},
		{"one text", `{"type":"text","text":"A"}`, `"A"`},
		{"one image", img,
			`[{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, gotString := outputBlocks(t, toolResultBody(tc.blocks))
			if m := blocksMismatch(got, gotString, tc.want); m != "" {
				t.Fatalf("output blocks in the wrong order or merged: want %s", m)
			}
		})
	}
}

// A tool_reference's sentence stands where the client put it, joined onto
// the text before it as stringOrText tells it: the block view says the same
// words as the merged text does.
func TestToolResultReferenceKeepsItsWords(t *testing.T) {
	got, gotString := outputBlocks(t, toolResultBody(`{"type":"text","text":"A"},{"type":"tool_reference","tool_name":"X"},{"type":"text","text":"B"}`))
	const loaded = "Tool X is loaded and can be called now."
	want := `[{"type":"input_text","text":"A\n` + loaded + `"},{"type":"input_text","text":"B"}]`
	if m := blocksMismatch(got, gotString, want); m != "" {
		t.Fatalf("tool_reference words differ from the merged text: want %s", m)
	}
	// the merged text, which every other upstream reads, is unchanged
	if r, err := parseAnthropic([]byte(`{"model":"m","max_tokens":32,"messages":[
		{"role":"user","content":"look"},
		{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"A"},{"type":"tool_reference","tool_name":"X"},{"type":"text","text":"B"}]}]}]}`)); err != nil {
		t.Fatal(err)
	} else if r.Messages[2].Parts[0].Text != "A\n"+loaded+"B" {
		t.Fatalf("merged text changed: %q", r.Messages[2].Parts[0].Text)
	}
}

// An orphaned tool output (a Responses client's, with no call ID) keeps its
// blocks in the order the client sent them as a user message's content.
func TestOrphanedToolOutputBlockOrder(t *testing.T) {
	const img = `{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"}`
	for _, tc := range []struct {
		name, blocks, want string
	}{
		{"text, image, text", `{"type":"input_text","text":"A"},` + img + `,{"type":"input_text","text":"B"}`,
			`[{"type":"input_text","text":"A"},{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"},{"type":"input_text","text":"B"}]`},
		{"two texts", `{"type":"input_text","text":"A"},{"type":"input_text","text":"B"}`,
			`[{"type":"input_text","text":"A"},{"type":"input_text","text":"B"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := orphanedToolOutputs([]byte(`{"model":"m","input":[{"type":"function_call_output","output":[` + tc.blocks + `]}]}`))
			var q struct {
				Input []struct {
					Type    string          `json:"type"`
					Content json.RawMessage `json:"content"`
				} `json:"input"`
			}
			if err := json.Unmarshal(out, &q); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if len(q.Input) != 1 || q.Input[0].Type != "message" {
				t.Fatalf("no user message built: %s", out)
			}
			var got []outBlock
			if err := json.Unmarshal(q.Input[0].Content, &got); err != nil {
				t.Fatalf("content: %s", q.Input[0].Content)
			}
			if m := blocksMismatch(got, "", tc.want); m != "" {
				t.Fatalf("content blocks in the wrong order or merged: want %s", m)
			}
		})
	}
}

// A result with a recording keeps going as before: its notice stands at the
// end of the merged text and the images follow, where the block view has no
// place for the notice.
func TestToolAudioKeepsMergedText(t *testing.T) {
	const audio = "UklGRiQAAABXQVZFZm10IBAAAAABAAEAQB8AAIA+AAACABAAZGF0YQAAAAA="
	r, err := parseChat([]byte(`{"model":"m","messages":[
		{"role":"user","content":"record it"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"record","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":[{"type":"text","text":"A"},{"type":"input_audio","input_audio":{"data":"` + audio + `","format":"wav"}},{"type":"text","text":"B"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + pngA + `"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got, gotString := outputBlocks(t, buildResponses(r, "m", "api.example.com", false))
	want := `[{"type":"input_text","text":"AB\n[attachment audio/wav]"},{"type":"input_image","image_url":"data:image/png;base64,` + pngA + `"}]`
	if m := blocksMismatch(got, gotString, want); m != "" {
		t.Fatalf("recording notice moved: want %s", m)
	}
	if !strings.Contains(string(buildAnthropic(r, "m")), `[attachment audio/wav]`) {
		t.Fatal("the Messages upstream is no longer told of the recording")
	}
}
