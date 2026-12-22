package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// A custom OpenAI-compatible list that declares its reply limit, reasoning
// levels and input modalities in nested objects (OpenRouter's schema and a
// capabilities block) has them read, where only the row's top level was read
// before (#9691). The top level wins when both say the same thing, an odd
// nested value drops that field alone, and a row without any nested
// declaration reads as it did.
func TestFetchNestedLimits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Write([]byte(`{"object":"list","data":[
		  {"id":"example-model","object":"model","context_length":131072,
		   "architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},
		   "top_provider":{"context_length":131072,"max_completion_tokens":32768},
		   "reasoning":{"default_enabled":true,"default_effort":"high","supported_efforts":["low","high","xhigh","none"]}},
		  {"id":"capped-model","capabilities":{"vision":true,"limits":{"context_window":131072,"max_output_tokens":32767}},
		   "reasoning":{"default_enabled":true,"supported_efforts":[{"effort":"low"},{"effort":"high"}]},
		   "input_types":["text","image"]},
		  {"id":"vision-only","capabilities":{"vision":true}},
		  {"id":"top-wins","max_output_tokens":50000,"top_provider":{"max_completion_tokens":32768}},
		  {"id":"odd-nested","supported_reasoning_levels":["high"],"top_provider":{"max_completion_tokens":"lots"},"architecture":{"input_modalities":"text"}},
		  {"id":"plain-model","context_length":8192,"max_output_tokens":4096,"supported_reasoning_levels":["high"]}
		]}`))
	}))
	defer srv.Close()
	ms, _, err := FetchAt(context.Background(), srv.URL+"/v1", "k", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*Model{}
	for i := range ms {
		got[ms[i].ID] = &ms[i]
	}
	m := got["example-model"]
	if m == nil {
		t.Fatal("example-model dropped")
	}
	if m.Output != 32768 {
		t.Errorf("example-model output %d, want 32768 (top_provider.max_completion_tokens)", m.Output)
	}
	if m.Context != 131072 {
		t.Errorf("example-model context %d, want 131072", m.Context)
	}
	if want := []string{"low", "high", "xhigh", "none"}; !slices.Equal(m.Efforts, want) {
		t.Errorf("example-model efforts %v, want %v (reasoning.supported_efforts)", m.Efforts, want)
	}
	if m.DefaultEffort != "high" {
		t.Errorf("example-model default effort %q, want high (reasoning.default_effort)", m.DefaultEffort)
	}
	if !slices.Equal(m.InputModalities, []string{"text", "image"}) {
		t.Errorf("example-model input modalities %v, want [text image] (architecture.input_modalities)", m.InputModalities)
	}
	if !slices.Equal(m.OutputModalities, []string{"text"}) {
		t.Errorf("example-model output modalities %v, want [text] (architecture.output_modalities)", m.OutputModalities)
	}
	if m.ImageInput == nil || !*m.ImageInput {
		t.Errorf("example-model image input %v, want true", m.ImageInput)
	}
	m = got["capped-model"]
	if m == nil {
		t.Fatal("capped-model dropped")
	}
	if m.Output != 32767 {
		t.Errorf("capped-model output %d, want 32767 (capabilities.limits.max_output_tokens)", m.Output)
	}
	if want := []string{"low", "high"}; !slices.Equal(m.Efforts, want) {
		t.Errorf("capped-model efforts %v, want %v", m.Efforts, want)
	}
	if !slices.Equal(m.InputModalities, []string{"text", "image"}) {
		t.Errorf("capped-model input modalities %v, want [text image] (input_types)", m.InputModalities)
	}
	if m.ImageInput == nil || !*m.ImageInput {
		t.Errorf("capped-model image input %v, want true (input_types)", m.ImageInput)
	}
	m = got["vision-only"]
	if m == nil {
		t.Fatal("vision-only dropped")
	}
	if m.ImageInput == nil || !*m.ImageInput {
		t.Errorf("vision-only image input %v, want true (capabilities.vision)", m.ImageInput)
	}
	if m.InputModalities != nil {
		t.Errorf("vision-only input modalities %v, want none", m.InputModalities)
	}
	m = got["top-wins"]
	if m == nil {
		t.Fatal("top-wins dropped")
	}
	if m.Output != 50000 {
		t.Errorf("top-wins output %d, want 50000 (top level first)", m.Output)
	}
	m = got["odd-nested"]
	if m == nil {
		t.Fatal("odd-nested dropped")
	}
	if m.Output != 0 {
		t.Errorf("odd-nested output %d, want 0 (odd nested value skipped)", m.Output)
	}
	if want := []string{"high"}; !slices.Equal(m.Efforts, want) {
		t.Errorf("odd-nested efforts %v, want %v (top level kept)", m.Efforts, want)
	}
	if m.InputModalities != nil {
		t.Errorf("odd-nested input modalities %v, want none (odd nested value skipped)", m.InputModalities)
	}
	m = got["plain-model"]
	if m == nil {
		t.Fatal("plain-model dropped")
	}
	if m.Context != 8192 || m.Output != 4096 {
		t.Errorf("plain-model windows %d/%d, want 8192/4096", m.Context, m.Output)
	}
	if want := []string{"high"}; !slices.Equal(m.Efforts, want) {
		t.Errorf("plain-model efforts %v, want %v", m.Efforts, want)
	}
}
