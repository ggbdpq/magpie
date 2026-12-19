package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"path"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// geminiTranscribeBase is the Gemini API base p is asked for model at, a
// Gemini transcription model (gemini-transcribe-1, gemini-3.5-transcribe…),
// on Google's own Interactions API; "" when it is asked on OpenAI's
// /audio/transcriptions as the form came. Only Google's own AI Studio:
// its OpenAI-compatible API has no /audio/transcriptions to answer with
// but an empty 404 (oranguice, #10730), while its Gemini API beside it
// transcribes (speech_gemini.go asks its speech the same way). Vertex AI's
// REST path for the Interactions API isn't this one, and a relay with an
// OpenAI-style API of its own may have the path, so both are asked there.
func geminiTranscribeBase(p provider.Provider, model string) string {
	if p.IsPlugin() || p.IsRemoteMagpie() || p.Account != nil ||
		catalog.ServesOf(model) != catalog.ServesTranscription ||
		!strings.Contains(strings.ToLower(model), "gemini") {
		return ""
	}
	if isGoogle(p) {
		return strings.TrimSuffix(strings.TrimRight(p.Base(provider.Chat), "/"), "/openai")
	}
	return ""
}

// geminiTranscription asks a Gemini transcription model on Google's
// Interactions API: the form's file rides in as a base64 audio input, its
// language, when it names one with a region (as Google's language_codes
// take, a bare code left for Google to hear), and its
// timestamp_granularities as a verbatim mode's. The prompt has no field on
// the Interactions API and isn't sent. The transcript comes back as
// OpenAI's json (the default), verbose_json or text; srt and vtt, which
// need timings Google's word_info annotations don't give a subtitle line
// by, and a translation, which Google's transcribe models don't make, are
// turned away.
func (a *audioForm) geminiTranscription(p provider.Provider, model, base string) (*vendorAsk, string) {
	if a.op == "translations" {
		return nil, model + " transcribes in the language spoken; Google's transcribe models make no translation: ask /v1/audio/transcriptions"
	}
	format := strings.ToLower(a.format)
	switch format {
	case "", "json", "text", "verbose_json":
	default:
		return nil, fmt.Sprintf("response_format %q isn't one Google's transcript can be given back in: json (the default), text or verbose_json", a.format)
	}
	for _, g := range a.granularities {
		switch g {
		case "word", "segment":
		default:
			return nil, fmt.Sprintf("timestamp_granularities %q isn't one OpenAI's form names: word or segment", g)
		}
	}
	audio, name, ftype, err := a.file()
	if err != nil {
		return nil, err.Error()
	}
	if len(audio) == 0 {
		return nil, `the form has no "file": send the audio as its file part`
	}
	mt, _, _ := mime.ParseMediaType(ftype)
	if !strings.HasPrefix(mt, "audio/") {
		switch strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".") {
		case "wav", "wave":
			mt = "audio/wav"
		case "mpeg", "mpga", "mp3":
			mt = "audio/mpeg"
		case "oga", "ogg", "opus":
			mt = "audio/ogg"
		case "aac", "flac", "aiff", "webm", "mp4", "m4a":
			mt = "audio/" + strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
		default:
			return nil, fmt.Sprintf("%q isn't audio Google's transcribe models read, by its type or its name", name)
		}
	}
	ask := map[string]any{
		"model": strings.TrimPrefix(model, "models/"),
		"input": []map[string]any{{"type": "audio", "mime_type": mt,
			"data": base64.StdEncoding.EncodeToString(audio)}},
		"store": false,
	}
	var tc map[string]any
	if l := strings.TrimSpace(a.language); strings.Contains(l, "-") {
		tc = map[string]any{"language_codes": []string{l}}
	}
	if len(a.granularities) > 0 {
		if tc == nil {
			tc = map[string]any{}
		}
		tc["mode"] = map[string]any{"type": "verbatim", "timestamp_granularities": a.granularities}
	}
	if tc != nil {
		ask["generation_config"] = map[string]any{"transcription_config": tc}
	}
	body, _ := json.Marshal(ask)
	return &vendorAsk{url: base + "/interactions", body: body, proto: provider.Gemini,
		answer: func(_ context.Context, b []byte) ([]byte, string, int, int, error) {
			return geminiTranscript(b, format)
		}}, ""
}

// geminiTranscript is an interaction's transcript as OpenAI's answer: the
// interaction's output_text (its model_output steps' text when the field
// is empty) as json, text or verbose_json, the verbose one with a word for
// each word_info annotation, at the offsets they say, the language Google
// heard, and the tokens the interaction counted.
func geminiTranscript(b []byte, format string) ([]byte, string, int, int, error) {
	var res struct {
		Status     string `json:"status"`
		OutputText string `json:"output_text"`
		Steps      []struct {
			Type    string `json:"type"`
			Content []struct {
				Text        string `json:"text"`
				Annotations []struct {
					Type     string          `json:"type"`
					Text     string          `json:"text"`
					Start    json.RawMessage `json:"start_offset"`
					End      json.RawMessage `json:"end_offset"`
					Language string          `json:"language_code"`
				} `json:"annotations"`
			} `json:"content"`
		} `json:"steps"`
		Usage struct {
			Input  int `json:"total_input_tokens"`
			Output int `json:"total_output_tokens"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, "", 0, 0, fmt.Errorf("the answer isn't the Interactions API's transcript: %.200s", b)
	}
	if res.Error != nil && res.Error.Message != "" {
		return nil, "", 0, 0, fmt.Errorf("%s", res.Error.Message)
	}
	text := res.OutputText
	var words []map[string]any
	var lang string
	for _, s := range res.Steps {
		for _, c := range s.Content {
			if text == "" && s.Type == "model_output" {
				text += c.Text
			}
			for _, an := range c.Annotations {
				if an.Type != "word_info" {
					continue
				}
				start, end, ok := wordOffsets(an.Start, an.End)
				if ok {
					words = append(words, map[string]any{"word": an.Text, "start": start, "end": end})
				}
				if lang == "" {
					lang = an.Language
				}
			}
		}
	}
	if text == "" {
		return nil, "", 0, 0, fmt.Errorf("the interaction has no transcript: %.200s", b)
	}
	in, outTokens := res.Usage.Input, res.Usage.Output
	switch format {
	case "text":
		return []byte(text), "text/plain; charset=utf-8", in, outTokens, nil
	case "verbose_json":
		out := map[string]any{"task": "transcribe", "text": text, "segments": []any{}}
		if lang != "" {
			out["language"] = lang
		}
		if len(words) > 0 {
			out["words"] = words
			out["duration"] = words[len(words)-1]["end"]
		}
		j, _ := json.Marshal(out)
		return j, "application/json", in, outTokens, nil
	}
	j, _ := json.Marshal(map[string]string{"text": text})
	return j, "application/json", in, outTokens, nil
}

// wordOffsets is a word_info annotation's start_offset and end_offset,
// which Google gives as seconds ("0.160s", or a bare number), as OpenAI's
// words take them; false when neither parses.
func wordOffsets(start, end json.RawMessage) (float64, float64, bool) {
	s, ok1 := wordOffset(start)
	e, ok2 := wordOffset(end)
	return s, e, ok1 && ok2
}

func wordOffset(v json.RawMessage) (float64, bool) {
	s := strings.TrimSpace(string(v))
	if s == "" || s == "null" {
		return 0, false
	}
	if strings.HasPrefix(s, `"`) {
		s = strings.TrimSpace(strings.Trim(s, `"`))
		s = strings.TrimSuffix(s, "s")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0, false
	}
	return f, true
}
