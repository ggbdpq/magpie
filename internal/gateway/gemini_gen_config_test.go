package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// genAsks are generationConfigs a Gemini client sends, each with the keys a
// Gemini upstream should be sent beside what magpie rebuilds, and the keys
// it must not be sent that the client didn't ask for.
var genAsks = []struct {
	name   string
	gen    string
	want   map[string]string
	absent []string
}{
	{
		"the reporter's fields",
		`{"topK":40,"seed":42,"candidateCount":2,"presencePenalty":0.5,"frequencyPenalty":-0.5,` +
			`"responseModalities":["TEXT"],"mediaResolution":"MEDIA_RESOLUTION_LOW",` +
			`"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Aoede"}}},"responseFormat":{"text":{}}}`,
		map[string]string{
			"topK": `40`, "seed": `42`,
			"presencePenalty": `0.5`, "frequencyPenalty": `-0.5`,
			"responseModalities": `["TEXT"]`,
			"mediaResolution":    `"MEDIA_RESOLUTION_LOW"`,
			"speechConfig":       `{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Aoede"}}}`,
			"responseFormat":     `{"text":{}}`,
		},
		// magpie reads one answer: a second candidate would be mixed in
		[]string{"candidateCount"},
	},
	{
		"snake_case, as Google's API also reads it (geminiCamel)",
		`{"top_k":40,"candidate_count":2}`,
		map[string]string{"topK": `40`},
		[]string{"candidateCount"},
	},
	{
		"beside what magpie reads",
		`{"temperature":0.4,"topK":40}`,
		map[string]string{"topK": `40`, "temperature": `0.4`},
		nil,
	},
	{
		"none asked, none sent",
		`{"temperature":0.4}`,
		map[string]string{},
		[]string{"topK", "seed", "candidateCount", "presencePenalty", "frequencyPenalty",
			"responseModalities", "mediaResolution", "speechConfig", "responseFormat"},
	},
}

// saysGemini is a Gemini API's stream with a plain text answer.
const saysGemini = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":1}}`

// genUpstream is a relay whose only API is a Gemini one that answers saysGemini,
// with what its upstream was asked kept in rec.
func genUpstream(t *testing.T, model string) (*asksKept, error) {
	t.Helper()
	rec := &asksKept{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.keep(r)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(saysGemini))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{model}, Gemini: up.URL + "/v1beta"}); err != nil {
		return nil, err
	}
	return rec, nil
}

// A Gemini client's generationConfig fields magpie doesn't read — topK,
// seed, the penalties, responseModalities, mediaResolution,
// speechConfig, responseFormat — reach a Gemini API as they were sent
// (#3937, yinwu01): a request asked for one body is translated, and was
// built again without everything else the client asked. What magpie reads
// or writes itself goes as magpie builds it.
func TestGeminiGenConfigReachesTheGeminiAPI(t *testing.T) {
	const model = "gemini-3-pro"
	fresh(t)
	rec, err := genUpstream(t, model)
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	for _, ask := range genAsks {
		code, body := post(t, "/v1beta/models/relay/"+model+":generateContent", imageAsk(ask.gen))
		if code != 200 || !strings.Contains(body, "hello") {
			t.Fatalf("%s: asked %s: %d %s", ask.name, ask.gen, code, body)
		}
		got, n := rec.last()
		if n <= asked {
			t.Fatalf("%s: asked %s: nothing reached the relay", ask.name, ask.gen)
		}
		asked = n
		for k, want := range ask.want {
			if sent := gjson.GetBytes(got.body, "generationConfig."+k).Raw; !sameConfig(sent, want) {
				t.Errorf("%s: asked %s: %s was sent generationConfig.%s = %s, want %s: %s", ask.name, ask.gen, got.path, k, sent, want, got.body)
			}
		}
		for _, k := range ask.absent {
			if sent := gjson.GetBytes(got.body, "generationConfig."+k).Raw; sent != "" {
				t.Errorf("%s: asked %s: %s was sent generationConfig.%s = %s, asked for none", ask.name, ask.gen, got.path, k, sent)
			}
		}
	}
}

// A model whose id says it draws is sent magpie's own responseModalities
// even when the client asked for its own: magpie's word for a draw model
// stands (buildCodeAssistSent), and the rest of what the client asked goes
// beside it.
func TestGeminiGenConfigDrawModelKeepsMagpiesModalities(t *testing.T) {
	const model = "gemini-3-pro-image-preview"
	fresh(t)
	rec := &asksKept{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.keep(r)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(drawnGemini))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{model}, Gemini: up.URL + "/v1beta"}); err != nil {
		t.Fatal(err)
	}
	code, body := post(t, "/v1beta/models/relay/"+model+":generateContent", imageAsk(`{"responseModalities":["TEXT"],"topK":40}`))
	if code != 200 || !strings.Contains(body, "aGVsbG8=") {
		t.Fatalf("asked: %d %s", code, body)
	}
	got, _ := rec.last()
	if sent := gjson.GetBytes(got.body, "generationConfig.responseModalities").Raw; !sameConfig(sent, `["TEXT","IMAGE"]`) {
		t.Errorf("a draw model was sent responseModalities %s, want [\"TEXT\",\"IMAGE\"]: %s", sent, got.body)
	}
	if sent := gjson.GetBytes(got.body, "generationConfig.topK").Raw; !sameConfig(sent, `40`) {
		t.Errorf("a draw model was sent topK %s, want 40: %s", sent, got.body)
	}
}

// Code Assist gets the media controls Gemini CLI carries, not the rest
// of a Gemini client's generationConfig (#6083, handong66; #3937).
func TestGeminiMediaConfig(t *testing.T) {
	const model = "gemini-3.8-flash"
	const ask = `{"contents":[{"role":"user","parts":[` +
		`{"inlineData":{"mimeType":"video/mp4","data":"AAAA"},` +
		`"videoMetadata":{"fps":8,"startOffset":"1s","endOffset":"3.5s"},` +
		`"mediaResolution":{"level":"MEDIA_RESOLUTION_HIGH"}},` +
		`{"text":"Describe the camera movement."}]}],` +
		`"generationConfig":{"mediaResolution":"MEDIA_RESOLUTION_LOW","candidateCount":2,"topK":40}}`
	check := func(t *testing.T, body []byte) {
		t.Helper()
		for key, want := range map[string]string{
			"generationConfig.mediaResolution":   `"MEDIA_RESOLUTION_LOW"`,
			"contents.0.parts.0.inlineData.data": `"AAAA"`,
			"contents.0.parts.0.videoMetadata":   `{"fps":8,"startOffset":"1s","endOffset":"3.5s"}`,
			"contents.0.parts.0.mediaResolution": `{"level":"MEDIA_RESOLUTION_HIGH"}`,
		} {
			if got := gjson.GetBytes(body, key).Raw; !sameConfig(got, want) {
				t.Errorf("sent %s = %q, want %s: %s", key, got, want, body)
			}
		}
		for _, key := range []string{"generationConfig.topK", "generationConfig.candidateCount",
			"contents.0.parts.1.mediaResolution", "contents.0.parts.1.videoMetadata"} {
			if gjson.GetBytes(body, key).Exists() {
				t.Errorf("unexpected %s: %s", key, body)
			}
		}
	}
	t.Run("Gemini CLI", func(t *testing.T) {
		r, err := parseGemini([]byte(ask))
		if err != nil {
			t.Fatal(err)
		}
		p := provider.Provider{ID: "gemini", Account: &provider.Account{Agent: "gemini"}}
		check(t, []byte(gjson.GetBytes(codeAssistBody(p, r, model, nil), "request").Raw))
		other := codeAssistBody(provider.PluginForTest("other", "other"), r, "claude-sonnet-4-5", nil)
		if strings.Contains(string(other), "mediaResolution") || strings.Contains(string(other), "videoMetadata") {
			t.Errorf("Gemini settings sent to a plugin's non-Gemini model: %s", other)
		}
	})
	t.Run("Gemini plugin", func(t *testing.T) {
		t.Setenv("FAKE_GEMINI_BASE", "https://relay.example/v1beta")
		rec := &asksKept{}
		pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec.keep(r)
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(saysGemini))
		}))
		for i, method := range []string{"generateContent", "streamGenerateContent?alt=sse"} {
			code, body := post(t, "/v1beta/models/"+pid+"/"+model+":"+method, ask)
			if code != http.StatusOK || !strings.Contains(body, "hello") {
				t.Fatalf("%s: %d %s", method, code, body)
			}
			got, n := rec.last()
			if n != i+1 {
				t.Fatalf("%s: got %d vendor requests, want %d", method, n, i+1)
			}
			check(t, got.body)
		}
	})
}

func TestGeminiMediaConfigStaysWithItsPart(t *testing.T) {
	const ask = `{"contents":[{"parts":[` +
		`{"file_data":{"mime_type":"video/mp4","file_uri":"gs://example/clip"},` +
		`"video_metadata":{"fps":0.5,"start_offset":"0s"},"media_resolution":{"level":"MEDIA_RESOLUTION_LOW"}},` +
		`{"inline_data":{"mime_type":"image/png","data":"AAAA"},` +
		`"media_resolution":{"level":"MEDIA_RESOLUTION_HIGH"},"video_metadata":{"fps":8}},` +
		`{"inlineData":{"mimeType":"image/svg+xml","data":"AAAA"},"mediaResolution":{"level":"MEDIA_RESOLUTION_LOW"}}]}]}`
	r, err := parseGemini([]byte(ask))
	if err != nil {
		t.Fatal(err)
	}
	body, err := buildVertex(r, "gemini-3.8-flash")
	if err != nil {
		t.Fatal(err)
	}
	parts := gjson.GetBytes(body, "contents.0.parts")
	if parts.Get("0.fileData.fileUri").Str != "gs://example/clip" ||
		!sameConfig(parts.Get("0.videoMetadata").Raw, `{"fps":0.5,"startOffset":"0s"}`) ||
		parts.Get("0.mediaResolution.level").Str != "MEDIA_RESOLUTION_LOW" ||
		parts.Get("1.mediaResolution.level").Str != "MEDIA_RESOLUTION_HIGH" ||
		parts.Get("1.videoMetadata").Exists() || !parts.Get("2.text").Exists() ||
		parts.Get("2.mediaResolution").Exists() || gjson.GetBytes(body, "generationConfig.mediaResolution").Exists() {
		t.Errorf("media options did not stay with their own media: %s", body)
	}
}
