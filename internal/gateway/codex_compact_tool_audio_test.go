package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #11142: the summary ask magpie makes for a Codex compaction goes to the
// model set for it as Codex's history stands, the turn's tool results in
// it, sounds among them. A model that takes no sound (takesAudio) is sent
// no input_audio part in a tool's output: DeepSeek's Responses API turns
// the output item away and answers 400 "No tool output found for tool
// call …", its tool call left unpaired. Each recording in a tool's output
// is told of in words, as a translation tells of one (toolOutput,
// attachmentText), and the ask is kept otherwise as magpie made it.
func TestCodexCompactToolAudioToWords(t *testing.T) {
	f := &fake{t: t, reply: sse(
		`data: {"type":"response.created","response":{"id":"resp_a1","status":"in_progress","output":[]}}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"SUMMARY"}]}}`,
		`data: {"type":"response.completed","response":{"id":"resp_a1","status":"completed","output":[],"usage":{"input_tokens":9,"output_tokens":2,"total_tokens":11}}}`)}
	setup(t, provider.Responses, f)
	code, body := codexPost(t, `{"model":"fake/m1","stream":true,"store":false,
	  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"play a sound"}]},
	    {"type":"custom_tool_call","call_id":"call_1","name":"exec","input":"emit('x')"},
	    {"type":"custom_tool_call_output","call_id":"call_1","output":[
	      {"type":"input_text","text":"Script completed"},
	      {"type":"input_audio","audio_url":"data:audio/wav;base64,AAAA"},
	      {"type":"input_audio","audio_url":"data:audio/wav;base64,BBBB"}]},
	    {"type":"compaction_trigger"}]}`)
	if code != 200 {
		t.Fatalf("%d %s\nrelay got %s", code, body, f.got)
	}
	var q map[string]any
	if json.Unmarshal(f.got, &q) != nil {
		t.Fatalf("relay got %s", f.got)
	}
	input, _ := q["input"].([]any)
	var out map[string]any
	var asked bool
	for _, it := range input {
		item, ok := it.(map[string]any)
		if !ok {
			continue
		}
		switch item["type"] {
		case "custom_tool_call_output":
			out = item
		case "message":
			if c, ok := item["content"].([]any); ok && len(c) > 0 {
				if p, ok := c[0].(map[string]any); ok {
					if s, _ := p["text"].(string); strings.Contains(s, "CONTEXT CHECKPOINT COMPACTION") {
						asked = true
					}
				}
			}
		}
	}
	if !asked {
		t.Errorf("the summary ask never reached the relay: %s", f.got)
	}
	if out == nil {
		t.Fatalf("the tool's output never reached the relay: %s", f.got)
	}
	if out["call_id"] != "call_1" {
		t.Errorf("the tool call went unpaired: %s", f.got)
	}
	parts, _ := out["output"].([]any)
	var words, sounds int
	var text bool
	for _, pt := range parts {
		p, ok := pt.(map[string]any)
		if !ok {
			continue
		}
		if p["type"] == "input_audio" {
			sounds++
			continue
		}
		if s, _ := p["text"].(string); strings.Contains(s, "attachment audio") {
			words++
		}
		if s, _ := p["text"].(string); s == "Script completed" {
			text = true
		}
	}
	if sounds != 0 || words != 2 || !text {
		t.Errorf("a model that takes no sound was sent a tool output with %d input_audio parts, %d told of in words, its text %s: %s", sounds, words, map[bool]string{true: "kept", false: "lost"}[text], f.got)
	}
}

// A tool output with no sound in it goes as it came, no words added.
func TestCodexCompactToolTextStays(t *testing.T) {
	f := &fake{t: t, reply: sse(
		`data: {"type":"response.created","response":{"id":"resp_a2","status":"in_progress","output":[]}}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"SUMMARY"}]}}`,
		`data: {"type":"response.completed","response":{"id":"resp_a2","status":"completed","output":[],"usage":{"input_tokens":9,"output_tokens":2,"total_tokens":11}}}`)}
	setup(t, provider.Responses, f)
	code, body := codexPost(t, `{"model":"fake/m1","stream":true,"store":false,
	  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"run it"}]},
	    {"type":"custom_tool_call","call_id":"call_2","name":"exec","input":"emit('x')"},
	    {"type":"custom_tool_call_output","call_id":"call_2","output":[
	      {"type":"input_text","text":"Script completed"}]},
	    {"type":"compaction_trigger"}]}`)
	if code != 200 {
		t.Fatalf("%d %s\nrelay got %s", code, body, f.got)
	}
	if strings.Contains(string(f.got), "attachment audio") {
		t.Errorf("a soundless summary ask was rewritten: %s", f.got)
	}
	var q map[string]any
	if json.Unmarshal(f.got, &q) != nil {
		t.Fatalf("relay got %s", f.got)
	}
	input, _ := q["input"].([]any)
	for _, it := range input {
		item, ok := it.(map[string]any)
		if !ok || item["type"] != "custom_tool_call_output" {
			continue
		}
		parts, _ := item["output"].([]any)
		if len(parts) != 1 || parts[0].(map[string]any)["text"] != "Script completed" {
			t.Errorf("a soundless tool output was rewritten: %s", f.got)
		}
	}
}

// A turn with no compaction in it is no compaction: its relayed tool
// output goes as it came, whatever sound it carries (#11142 is a kept
// compaction's alone).
func TestNoCompactRelayToolAudioStays(t *testing.T) {
	f := &fake{t: t, reply: sse(
		`data: {"type":"response.created","response":{"id":"resp_a3","status":"in_progress","output":[]}}`,
		`data: {"type":"response.completed","response":{"id":"resp_a3","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`)}
	setup(t, provider.Responses, f)
	code, body := codexPost(t, `{"model":"fake/m1","stream":true,"store":false,
	  "tools":[{"type":"function","name":"run","parameters":{"type":"object"}}],
	  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"play a sound"}]},
	    {"type":"function_call","call_id":"call_3","name":"run","arguments":"{}"},
	    {"type":"function_call_output","call_id":"call_3","output":[
	      {"type":"input_text","text":"Script completed"},
	      {"type":"input_audio","audio_url":"data:audio/wav;base64,AAAA"}]}]}`)
	if code != 200 {
		t.Fatalf("%d %s\nrelay got %s", code, body, f.got)
	}
	var q map[string]any
	if json.Unmarshal(f.got, &q) != nil {
		t.Fatalf("relay got %s", f.got)
	}
	input, _ := q["input"].([]any)
	var sounds int
	for _, it := range input {
		item, ok := it.(map[string]any)
		if !ok || item["type"] != "function_call_output" {
			continue
		}
		parts, _ := item["output"].([]any)
		for _, pt := range parts {
			if p, ok := pt.(map[string]any); ok && p["type"] == "input_audio" {
				sounds++
			}
		}
	}
	if sounds != 1 {
		t.Errorf("a relayed turn's tool output lost its input_audio parts: %s", f.got)
	}
}
