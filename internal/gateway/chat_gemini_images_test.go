package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// OpenRouter's Chat API returns pictures alongside text in message.images
// or delta.images. Both reach a Gemini client as inlineData (#3935).
func TestChatImagesReachGemini(t *testing.T) {
	const ask = `{"contents":[{"role":"user","parts":[{"text":"draw a dot"}]}],"generationConfig":{"responseModalities":["TEXT","IMAGE"],"imageConfig":{"aspectRatio":"1:1"}}}`
	const image = `{"type":"image_url","image_url":{"url":"data:image/png;base64,` + onePNG + `"}}`
	const inline = `"inlineData":{"data":"` + onePNG + `","mimeType":"image/png"}`
	const skipped = `{"image_url":{"url":"https://example.invalid/a.png"}},{"image_url":{"url":"data:text/plain;base64,eA=="}},{"image_url":{"url":"data:image/png;base64,!"}},{"image_url":{"url":"data:image/;base64,eA=="}},42`
	const usage = `"usage":{"prompt_tokens":7,"completion_tokens":43,"total_tokens":50}`
	for _, method := range []string{"generateContent", "streamGenerateContent"} {
		stream := method == "streamGenerateContent"
		for _, tc := range []struct {
			name, fields string
			want         int
		}{
			{"alone", `"images":[` + image + `]`, 1},
			{"mixed", `"content":"Here.","images":[` + image + `,` + skipped + `,` + image + `]`, 2},
			{"invalid", `"content":"Here.","images":42`, 0},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				f := &fake{t: t}
				if stream {
					f.reply = sse(`data: {"choices":[{"index":0,"delta":{`+tc.fields+`}}]}`,
						`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],`+usage+`}`, "data: [DONE]")
					if tc.name != "alone" {
						f.reply = sse(`data: {"choices":[{"index":0,"delta":{"role":"assistant"}}]}`) + f.reply
					}
				} else {
					f.ctype = "application/json"
					f.reply = `{"choices":[{"index":0,"message":{"role":"assistant",` + tc.fields + `},"finish_reason":"stop"}],` + usage + `}`
				}
				setup(t, provider.Chat, f)
				code, body := post(t, "/v1beta/models/fake/m1:"+method, ask)
				t.Logf("Chat %s x%d %s -> %s; Gemini %d %s", f.path, f.calls, f.got, f.reply, code, body)
				if f.path != "/v1/chat/completions" || f.calls != 1 || topGet(f.got, "stream").Bool() != stream {
					t.Fatalf("wrong Chat request: %d %s %s", f.calls, f.path, f.got)
				}
				if code != 200 || strings.Count(body, inline) != tc.want || strings.Count(body, `"inlineData"`) != tc.want || strings.HasPrefix(body, "data:") != stream {
					t.Errorf("want %d inline images: %d %s", tc.want, code, body)
				}
				if tc.name != "alone" && (strings.Count(body, "Here.") != 1 || tc.want != 0 && strings.Index(body, "Here.") > strings.Index(body, inline)) {
					t.Errorf("want text once before images: %s", body)
				}
				if !strings.Contains(body, `"promptTokenCount":7`) || !strings.Contains(body, `"candidatesTokenCount":43`) {
					t.Errorf("lost usage: %s", body)
				}
			})
		}
	}
}
