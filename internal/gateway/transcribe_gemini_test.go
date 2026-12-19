package gateway

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// geminiTranscribed is an interaction answered for a transcription, in
// Google's shape: the transcript as output_text, its words as word_info
// annotations with their offsets in seconds, the language it heard, tokens
// counted.
var geminiTranscribed = `{"object":"interaction","id":"ix_1","model":"gemini-transcribe-1","status":"completed",` +
	`"output_text":"hello from the magpie.",` +
	`"steps":[{"type":"model_output","content":[{"type":"text","text":"hello from the magpie.","annotations":[` +
	`{"type":"word_info","text":"hello","start_offset":"0.160s","end_offset":"0.520s","language_code":"en-US"},` +
	`{"type":"word_info","text":"from","start_offset":"0.600s","end_offset":"0.760s","language_code":"en-US"},` +
	`{"type":"word_info","text":"the","start_offset":"0.800s","end_offset":"0.880s","language_code":"en-US"},` +
	`{"type":"word_info","text":"magpie.","start_offset":"0.920s","end_offset":"1.240s","language_code":"en-US"}]}]}],` +
	`"usage":{"total_input_tokens":304,"total_output_tokens":28}}`

// geminiAsked records what an AI Studio-shaped upstream was asked, its key
// in the header Google's API takes.
type geminiAsked struct {
	url, key string
	body     []byte
}

// geminiTranscribeUp is Google's AI Studio behind a counting transport: every
// request's URL, key and body kept, answered with transcript.
type geminiTranscribeUp struct {
	mu         sync.Mutex
	seen       []geminiAsked
	transcript string
}

func (g *geminiTranscribeUp) serve(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	g.seen = append(g.seen, geminiAsked{r.URL.String(), r.Header.Get("x-goog-api-key"), b})
	g.mu.Unlock()
	return &http.Response{StatusCode: 200,
		Header: http.Header{"Content-Type": {"application/json; charset=UTF-8"}},
		Body:   io.NopCloser(strings.NewReader(g.transcript))}, nil
}

func (g *geminiTranscribeUp) got() []geminiAsked {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]geminiAsked(nil), g.seen...)
}

// A Gemini transcription model of Google's own AI Studio is asked on the
// Interactions API, the form's file riding in as a base64 audio input and
// its timestamp_granularities as a verbatim mode's — not on the
// /v1beta/openai/audio/transcriptions Google refuses with a bare 404
// (#10730) — and the transcript comes back as verbose_json with a word for
// each word_info annotation, json with the text alone, or the bare text.
func TestGeminiTranscriptionOnAIStudio(t *testing.T) {
	fresh(t)
	up := &geminiTranscribeUp{transcript: geminiTranscribed}
	s := New()
	s.client = &http.Client{Transport: countTransport(up.serve)}
	if err := provider.Save(provider.Provider{ID: "google", Name: "Google Gemini",
		Chat: provider.AIStudioChat, Key: "AIzaSy-test",
		Models: []string{"models/gemini-transcribe-1", "gemini-3.5-transcribe"}}); err != nil {
		t.Fatal(err)
	}

	// 1. the form the reporter sent: verbose_json with word timestamps
	sample := voice
	body, ctype := audioNamedFormBody(t, "test.wav", sample,
		"model", "google/models/gemini-transcribe-1",
		"response_format", "verbose_json",
		"timestamp_granularities[]", "word")
	code, h, got := postAudio(t, s, "/v1/audio/transcriptions", ctype, body)
	asked := up.got()
	if len(asked) != 1 || asked[0].url != "https://generativelanguage.googleapis.com/v1beta/interactions" {
		t.Fatalf("Google was asked %s, want the Interactions API", askedOf(asked))
	}
	if code != 200 || h.Get("Content-Type") != "application/json" {
		t.Fatalf("%d %q %s", code, h.Get("Content-Type"), got)
	}
	if asked[0].key != "AIzaSy-test" {
		t.Fatalf("Google was asked with key %q", asked[0].key)
	}
	if g := gjson.GetBytes(asked[0].body, "model").String(); g != "gemini-transcribe-1" {
		t.Fatalf("Google was sent model %q: %s", g, asked[0].body)
	}
	if g := gjson.GetBytes(asked[0].body, "input.0.type").String(); g != "audio" ||
		gjson.GetBytes(asked[0].body, "input.0.mime_type").String() != "audio/wav" {
		t.Fatalf("Google was sent input %s", gjson.GetBytes(asked[0].body, "input").Raw)
	}
	if data := gjson.GetBytes(asked[0].body, "input.0.data").String(); data != base64.StdEncoding.EncodeToString(sample) {
		t.Fatalf("the audio didn't ride in whole: %s", asked[0].body)
	}
	if gjson.GetBytes(asked[0].body, "store").Bool() {
		t.Fatalf("store isn't false: %s", asked[0].body)
	}
	mode := gjson.GetBytes(asked[0].body, "generation_config.transcription_config.mode")
	if mode.Get("type").String() != "verbatim" || mode.Get("timestamp_granularities").Raw != `["word"]` {
		t.Fatalf("the timestamps weren't asked: %s", mode.Raw)
	}
	if gjson.GetBytes(asked[0].body, "generation_config.transcription_config.language_codes").Exists() {
		t.Fatalf("language_codes went out unasked: %s", asked[0].body)
	}
	if g := gjson.Get(got, "text").String(); g != "hello from the magpie." {
		t.Fatalf("verbose_json says text %q: %s", g, got)
	}
	words := gjson.Get(got, "words").Array()
	if len(words) != 4 || words[0].Get("word").String() != "hello" ||
		words[0].Get("start").Num != 0.16 || words[0].Get("end").Num != 0.52 ||
		words[3].Get("word").String() != "magpie." || words[3].Get("end").Num != 1.24 {
		t.Fatalf("verbose_json says words %s", gjson.Get(got, "words").Raw)
	}
	if g := gjson.Get(got, "duration").Num; g != 1.24 {
		t.Fatalf("verbose_json says duration %v: %s", g, got)
	}
	if g := gjson.Get(got, "language").String(); g != "en-US" {
		t.Fatalf("verbose_json says language %q: %s", g, got)
	}

	// 2. json is the default, and a language with a region rides as
	// language_codes, with no mode unasked
	body, ctype = audioNamedFormBody(t, "test.wav", sample,
		"model", "google/models/gemini-transcribe-1", "language", "en-US")
	code, h, got = postAudio(t, s, "/v1/audio/transcriptions", ctype, body)
	if code != 200 || h.Get("Content-Type") != "application/json" || gjson.Get(got, "text").String() != "hello from the magpie." {
		t.Fatalf("json: %d %q %s", code, h.Get("Content-Type"), got)
	}
	asked = up.got()
	if len(asked) != 2 {
		t.Fatalf("Google was asked %d times for one more transcription", len(asked))
	}
	if g := gjson.GetBytes(asked[1].body, "generation_config.transcription_config.language_codes").Raw; g != `["en-US"]` {
		t.Fatalf("Google was sent language_codes %s: %s", g, asked[1].body)
	}
	if gjson.GetBytes(asked[1].body, "generation_config.transcription_config.mode").Exists() {
		t.Fatalf("Google was sent a mode unasked: %s", asked[1].body)
	}

	// 3. text comes back as the bare transcript
	body, ctype = audioNamedFormBody(t, "test.wav", sample,
		"model", "google/models/gemini-transcribe-1", "response_format", "text")
	code, h, got = postAudio(t, s, "/v1/audio/transcriptions", ctype, body)
	if code != 200 || h.Get("Content-Type") != "text/plain; charset=utf-8" || got != "hello from the magpie." {
		t.Fatalf("text: %d %q %q", code, h.Get("Content-Type"), got)
	}
}

// A translation — which Google's transcribe models don't make — and a
// transcript asked in srt or vtt, in a timestamp_granularities value
// OpenAI's form doesn't name, and a form with no file are turned away
// before Google is asked. A transcription model of a relay's own, behind
// an OpenAI-style API that may have the path, is still asked there as the
// form came.
func TestGeminiTranscriptionTurnedAway(t *testing.T) {
	fresh(t)
	up := &geminiTranscribeUp{transcript: geminiTranscribed}
	s := New()
	s.client = &http.Client{Transport: countTransport(up.serve)}
	if err := provider.Save(provider.Provider{ID: "google", Name: "Google Gemini",
		Chat: provider.AIStudioChat, Key: "AIzaSy-test",
		Models: []string{"models/gemini-transcribe-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay",
		Chat: "https://relay.example/v1", Key: "rk",
		Models: []string{"gemini-3.5-transcribe"}}); err != nil {
		t.Fatal(err)
	}
	sample := voice
	for _, tc := range []struct {
		path, want string
		fields     []string
	}{
		{"/v1/audio/translations", "no translation",
			[]string{"model", "google/models/gemini-transcribe-1"}},
		{"/v1/audio/transcriptions", "verbose_json",
			[]string{"model", "google/models/gemini-transcribe-1", "response_format", "srt"}},
		{"/v1/audio/transcriptions", "word or segment",
			[]string{"model", "google/models/gemini-transcribe-1", "timestamp_granularities[]", "syllable"}},
	} {
		body, ctype := audioNamedFormBody(t, "test.wav", sample, tc.fields...)
		code, _, got := postAudio(t, s, tc.path, ctype, body)
		if code != 400 || !strings.Contains(got, tc.want) {
			t.Fatalf("%v: got %d, want 400 with %q: %s", tc.fields, code, tc.want, got)
		}
	}
	body, ctype := audioNamedFormBody(t, "", nil, "model", "google/models/gemini-transcribe-1")
	if code, _, got := postAudio(t, s, "/v1/audio/transcriptions", ctype, body); code != 400 || !strings.Contains(got, "file") {
		t.Fatalf("no file: %d %s", code, got)
	}
	if asked := up.got(); len(asked) != 0 {
		t.Fatalf("Google was asked %s for requests turned away", askedOf(asked))
	}

	// a relay's own OpenAI-style API is asked as the form came
	body, ctype = audioNamedFormBody(t, "test.wav", sample, "model", "relay/gemini-3.5-transcribe")
	code, _, got := postAudio(t, s, "/v1/audio/transcriptions", ctype, body)
	if code != 200 {
		t.Fatalf("relay: %d %s", code, got)
	}
	asked := up.got()
	if len(asked) != 1 || asked[0].url != "https://relay.example/v1/audio/transcriptions" {
		t.Fatalf("the relay was asked %s", askedOf(asked))
	}
}

func askedOf(asked []geminiAsked) string {
	urls := make([]string, len(asked))
	for i, a := range asked {
		urls[i] = a.url
	}
	return fmt.Sprintf("%v", urls)
}
