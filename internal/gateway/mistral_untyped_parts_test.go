package gateway

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// mistralRefuseUntyped answers as Mistral does an assistant turn whose
// content holds a part with no "type" (a tagged union there): 422
// union_tag_not_found, the shape CodeBuddy's injected history got (#7639):
// loc ["body","messages",2,"assistant","content","list[tagged-union[…]]"].
func mistralRefuseUntyped(body []byte) (int, string) {
	var q struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &q) != nil {
		return 400, `{"message":"bad body"}`
	}
	var detail []map[string]any
	for i, m := range q.Messages {
		if m.Role != "assistant" || len(m.Content) == 0 || m.Content[0] != '[' {
			continue
		}
		var parts []map[string]any
		if json.Unmarshal(m.Content, &parts) != nil {
			continue
		}
		for j, p := range parts {
			if kind, _ := p["type"].(string); kind == "" {
				detail = append(detail, map[string]any{"type": "union_tag_not_found", "msg": "Unable to extract tag using discriminator 'type'",
					"loc": []any{"body", "messages", i, "assistant", "content", "list[tagged-union]", j}})
				continue
			} else if kind == "thinking" {
				chunks, _ := p["thinking"].([]any)
				for k, c := range chunks {
					if in, _ := c.(map[string]any); in != nil {
						if t, _ := in["type"].(string); t == "" {
							detail = append(detail, map[string]any{"type": "union_tag_not_found",
								"loc": []any{"body", "messages", i, "assistant", "content", j, "thinking", "list[tagged-union]", k}})
						}
					}
				}
			}
		}
	}
	if len(detail) == 0 {
		return 0, ""
	}
	b, _ := json.Marshal(map[string]any{"detail": detail})
	return 422, string(b)
}

// CodeBuddy injects the history it writes with an assistant turn whose
// content parts have no "type" ({"thinking":[{"text":…}]}, {"text":…}),
// which Mistral's tagged union turns away with 422 union_tag_not_found
// (#7639): every turn of the session after one is refused. Mistral takes
// the same parts with the tag on, so the tag is what goes out.
func TestMistralUntypedContentPartsGetTheirType(t *testing.T) {
	f := &fake{t: t, reply: sse(mistralOK...), refuse: mistralRefuseUntyped}
	srv := mistralChatServer(t, f, "mistral")
	body := `{"model":"m1","stream":true,"messages":[{"role":"user","content":"hi","skipRun":true},` +
		`{"role":"assistant","content":[{"thinking":[{"text":"the user greets"}]},{"text":"hello"}]},{"role":"user","content":"go on"}]}`
	code, reply := postTo(t, srv, "/v1/chat/completions", body)
	if code != 200 || f.calls != 1 {
		t.Fatalf("%d after %d calls: %s", code, f.calls, reply)
	}
	var sent struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(f.got, &sent); err != nil || len(sent.Messages) != 3 {
		t.Fatalf("Mistral was sent %s", f.got)
	}
	want := `[{"type":"thinking","thinking":[{"type":"text","text":"the user greets"}]},{"type":"text","text":"hello"}]`
	if string(sent.Messages[1].Content) != want {
		t.Errorf("assistant parts reached Mistral as %s, want %s", sent.Messages[1].Content, want)
	}
}

// A part with no "type" takes the one its key names, and a thinking part's
// own chunks theirs; a typed part, another role's parts and every other
// byte keep their place, and a part whose key names no type Mistral has
// is left for Mistral to answer for.
func TestMistralUntypedPartsBytes(t *testing.T) {
	for _, c := range [][2]string{
		{`{"messages":[{"role":"assistant","content":[{"text":"hi"}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"type":"text","text":"hi"}]}]}`},
		{`{"messages":[{"role":"assistant","content":[ {"thinking":[{"text":"t"}],"closed":true} , {"text":"hi"} ]}]}`,
			`{"messages":[{"role":"assistant","content":[ {"type":"thinking","thinking":[{"type":"text","text":"t"}],"closed":true} , {"type":"text","text":"hi"} ]}]}`},
		{`{"messages":[{"role":"assistant","content":[{"type":"text","text":"a","cache_control":1},{"redacted_data":"x"}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"type":"text","text":"a"},{"redacted_data":"x"}]}]}`},
		{`{"messages":[{"role":"user","content":[{"text":"a"}]}]}`,
			`{"messages":[{"role":"user","content":[{"text":"a"}]}]}`},
		{`{"messages":[{"role":"assistant","content":[{"thinking":[{"type":"text","text":"typed already"}]},{"type":"image_url","image_url":"u"}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"typed already"}]},{"type":"image_url","image_url":"u"}]}]}`},
		{`{"messages":[{"role":"assistant","content":[{"type":null,"text":"n"}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"type":null,"text":"n"}]}]}`},
		{`{"messages":[{"role":"assistant","content":"\"type\" is not here"}]}`, ""},
		{`{"messages":[{"role":"assistant","content":[1,"type",null,{"text":1}]}]}`,
			`{"messages":[{"role":"assistant","content":[1,"type",null,{"text":1}]}]}`},
		{`{"messages":[{"role":"assistant","content":[{"text":"broken'}]}`, ""},
	} {
		want := c[1]
		if want == "" {
			want = c[0]
		}
		if got := string(mistralChatFit([]byte(c[0]))); got != want {
			t.Errorf("fit:\n%s\nwant\n%s", got, want)
		}
	}
}

// What a vendor other than Mistral is sent keeps its bytes: the parts are
// the client's to that vendor, and Mistral's union is Mistral's alone.
func TestOtherVendorKeepsUntypedParts(t *testing.T) {
	body := `{"model":"m1","stream":true,"messages":[{"role":"assistant","content":[{"thinking":[{"text":"t"}]},{"text":"hi"}]}]}`
	f := &fake{t: t, reply: sse(mistralOK...)}
	up := setup(t, provider.Chat, f)
	p, _ := provider.Find("fake")
	p.Chat = up.URL + "/v1"
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if code, reply := postTo(t, New(), "/v1/chat/completions", body); code != 200 {
		t.Fatalf("%d: %s", code, reply)
	}
	var sent struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	json.Unmarshal(f.got, &sent)
	if !bytes.Equal(sent.Messages[0].Content, []byte(`[{"thinking":[{"text":"t"}]},{"text":"hi"}]`)) {
		t.Errorf("another vendor's parts were touched: %s", sent.Messages[0].Content)
	}
}
