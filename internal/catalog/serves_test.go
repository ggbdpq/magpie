package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A vendor's list keeps its models made for another API, each marked with
// the API (#5339): an embedding, a rerank, a speech and a transcription
// model. They were dropped before, so no route could find them under a
// group. They stay out of the chat models (Chat), and a moderation model,
// which no route of magpie's serves, is still dropped.
func TestFetchKeepsModelsOfOtherAPIs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Write([]byte(`{"object":"list","data":[{"id":"chat-model"},{"id":"text-embedding-3-small"},{"id":"BAAI/bge-reranker-v2-m3"},{"id":"tts-1"},{"id":"whisper-1"},{"id":"omni-moderation-latest"}]}`))
	}))
	defer srv.Close()
	ms, _, err := FetchAt(context.Background(), srv.URL+"/v1", "k", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range ms {
		got[m.ID] = m.Serves
	}
	want := map[string]string{
		"chat-model":              "",
		"text-embedding-3-small":  ServesEmbedding,
		"BAAI/bge-reranker-v2-m3": ServesRerank,
		"tts-1":                   ServesSpeech,
		"whisper-1":               ServesTranscription,
	}
	if len(got) != len(want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	for id, s := range want {
		if v, ok := got[id]; !ok || v != s {
			t.Errorf("%s: %q %v, want %q", id, v, ok, s)
		}
	}
	if c := Chat(ms); len(c) != 1 || c[0].ID != "chat-model" {
		t.Errorf("Chat %v", c)
	}
}

// A list that says no kind of its rows (an OpenAI-compatible relay's) leaves
// an embedding model to its id, and the ids of gte-*, e5-*, m3e-* and
// text2vec-* name no "embed" (#5416), nor does a vendor's name before bge
// (HeathLee: a relay's vendor-BGE-M3). Each was kept as a chat model.
func TestFetchKeepsEmbeddingModelsNamedByFamily(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Write([]byte(`{"object":"list","data":[{"id":"gte-base"},{"id":"intfloat/e5-large"},{"id":"m3e-base"},{"id":"text2vec-base-chinese"},{"id":"vendor-BGE-M3"},{"id":"vendor-bge-reranker-v2-m3"},{"id":"vendor-bge-chat"},{"id":"vendor-bge-m3-chat"},{"id":"chat-model"}]}`))
	}))
	defer srv.Close()
	ms, _, err := FetchAt(context.Background(), srv.URL+"/v1", "k", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range ms {
		got[m.ID] = m.Serves
	}
	want := map[string]string{
		"gte-base":                  ServesEmbedding,
		"intfloat/e5-large":         ServesEmbedding,
		"m3e-base":                  ServesEmbedding,
		"text2vec-base-chinese":     ServesEmbedding,
		"vendor-BGE-M3":             ServesEmbedding,
		"vendor-bge-reranker-v2-m3": ServesRerank,
		"vendor-bge-chat":           "",
		"vendor-bge-m3-chat":        "",
		"chat-model":                "",
	}
	if len(got) != len(want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	for id, s := range want {
		if v, ok := got[id]; !ok || v != s {
			t.Errorf("%s: %q %v, want %q", id, v, ok, s)
		}
	}
	if c := Chat(ms); len(c) != 3 || c[0].ID != "vendor-bge-chat" || c[1].ID != "vendor-bge-m3-chat" || c[2].ID != "chat-model" {
		t.Errorf("Chat %v", c)
	}
}

// A saved list's models of other APIs are found by API, and the list says
// it kept them, so a list saved before they were kept is known by it.
func TestLiveServingByAPI(t *testing.T) {
	ms := []Model{{ID: "chat-model"}, {ID: "embed-1", Serves: ServesEmbedding}, {ID: "tts-1", Serves: ServesSpeech}}
	if err := SaveLive("kinds-kp", "http://x/v1", ms); err != nil {
		t.Fatal(err)
	}
	if !LiveKinded("kinds-kp") || LiveKinded("none") {
		t.Fatal("LiveKinded")
	}
	var all []string
	for _, m := range LiveServing("kinds-kp", "") {
		all = append(all, m.ID)
	}
	if strings.Join(all, ",") != "embed-1,tts-1" {
		t.Fatalf("LiveServing any: %v", all)
	}
	if e := LiveServing("kinds-kp", ServesEmbedding); len(e) != 1 || e[0].ID != "embed-1" {
		t.Fatalf("LiveServing embedding: %v", e)
	}
	if live, _, _ := Live("kinds-kp"); len(Chat(live)) != 1 {
		t.Fatalf("Chat of the saved list: %v", Chat(live))
	}
}

func TestServesOf(t *testing.T) {
	for id, want := range map[string]string{
		"text-embedding-3-large": ServesEmbedding, "BAAI/bge-m3": ServesEmbedding, "Qwen/Qwen3-Embedding-8B": ServesEmbedding,
		"bge-reranker-v2-m3": ServesRerank, "jina-reranker-m0": ServesRerank,
		"tts-1-hd": ServesSpeech, "gpt-4o-mini-tts": ServesSpeech,
		"whisper-1": ServesTranscription, "gpt-4o-transcribe": ServesTranscription,
		"gpt-transcribe": ServesTranscription, "gpt-4o-transcribe-diarize": ServesTranscription,
		// OpenAI's over its Realtime API alone: no answer to a file
		"gpt-live-transcribe": "", "gpt-live-transcribe-2026-08-26": "", "gpt-realtime-whisper": "", "openai/gpt-realtime-whisper": "",
		"mimo-v2.5-asr": ServesTranscription, "xiaomi/mimo-v2.5-asr": ServesTranscription,
		"mimo-v2.6-flash": "",
		"gpt-5.5":         "", "claude-sonnet-5": "", "embedder-chat": ServesEmbedding,
		// Voyage AI's, which name no "embed" (heatonz on Discord)
		"voyage-4-large": ServesEmbedding, "voyage-code-3": ServesEmbedding, "voyage/voyage-3.5-lite": ServesEmbedding,
		"rerank-3": ServesRerank, "rerank-2.5-lite": ServesRerank,
		// gte-*, e5-*, m3e-* and text2vec-* name no "embed" (#5416), nor does
		// a vendor's name before bge (HeathLee: a relay's vendor-BGE-M3)
		"gte-base":                          ServesEmbedding,
		"Alibaba-NLP/gte-Qwen2-7B-instruct": ServesEmbedding,
		"intfloat/e5-large":                 ServesEmbedding,
		"moka-ai/m3e-base":                  ServesEmbedding,
		"shibing624/text2vec-base-chinese":  ServesEmbedding,
		"vendor-BGE-M3":                     ServesEmbedding,
		"vendor-bge-reranker-v2-m3":         ServesRerank,
		// bge alone names no kind: no hyphen before it, or a chat model
		// after its family's name
		"vendorxbge-m3":      "",
		"vendor-bge-chat":    "",
		"vendor-bge-m3-chat": "",
	} {
		if got := ServesOf(id); got != want {
			t.Errorf("ServesOf(%q) = %q, want %q", id, got, want)
		}
	}
}
