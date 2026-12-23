package provider

import (
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
)

// Google's OpenAI-compatible endpoint at AI Studio refuses a Gemini image
// model's answer now: "Image generation is not yet supported on the
// chat.completions endpoint for this model. Please use … the native Gemini
// API" (#11135). Its models are the Gemini API's list again (AIStudioPair),
// and a draw of one is asked there (the gateway's viaFor), so a Gemini
// image model — named for one (catalog.DrawsID: gemini-2.5-flash-image,
// gemini-nano-banana-2.1) or the user's word (ModelKind) — is served on the
// Gemini API at the same place with the same key, not translated to chat
// completions. A model that chats keeps Chat first, and one the user set
// an API for keeps it.
func TestAIStudioImageModelsServedOnGemini(t *testing.T) {
	arkHome(t)
	g, err := FromPreset("google")
	if err != nil {
		t.Fatal(err)
	}
	g.Key = "AIza-test"
	if err := Save(g); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("google", AIStudioChat, []catalog.Model{
		{ID: "models/gemini-2.5-flash-image"},
		{ID: "models/gemini-nano-banana-2.1"},
		{ID: "models/gemini-3-pro"},
	}); err != nil {
		t.Fatal(err)
	}
	gp, err := Find("google")
	if err != nil {
		t.Fatal(err)
	}
	for model, want := range map[string][]Protocol{
		"models/gemini-2.5-flash-image": {Gemini},
		"models/gemini-nano-banana-2.1": {Gemini},
		"gemini-2.5-flash-image":        {Gemini}, // the bare id an agent hands over
		"models/gemini-3-pro":           nil,      // a model that chats: Chat first, as before
	} {
		if got := gp.APIs(model); !slices.Equal(got, want) {
			t.Errorf("APIs(%s) = %v, want %v", model, got, want)
		}
	}
	// Native names none: Gemini isn't one of chat, responses and
	// anthropic, so the model is asked translated, and the agents' list
	// hands it to their Gemini clients as gemini (agent's modelAPIs)
	if n := gp.Native("models/gemini-2.5-flash-image"); n != "" {
		t.Errorf("Native(models/gemini-2.5-flash-image) = %q, want none", n)
	}
	// the user's word (the editor's Makes: Image) says so of one whose name
	// names no images
	if err := SetModelKind("google/models/gemini-3-pro", KindImage); err != nil {
		t.Fatal(err)
	}
	if got := gp.APIs("models/gemini-3-pro"); !slices.Equal(got, []Protocol{Gemini}) {
		t.Errorf("a model the user said makes images: APIs = %v, want [gemini]", got)
	}
}

// What the fix leaves as it was: one the user set an API for (the
// reporter's workaround, a hand-edited settings.json, since image models
// aren't in the provider's chat list for `magpie model api`), a provider
// whose Gemini base is another vendor's, and an AI Studio key whose
// Gemini URL the user cleared (TestAIStudioGeminiClearedStays).
func TestAIStudioImageModelsKeptTheirDefaults(t *testing.T) {
	arkHome(t)
	g, err := FromPreset("google")
	if err != nil {
		t.Fatal(err)
	}
	g.Key = "AIza-test"
	relay := Provider{ID: "relay", Name: "Relay", Chat: AIStudioChat, Gemini: "https://relay.example/v1beta", Key: "AIza-k"}
	for _, p := range []Provider{g, relay} {
		if err := Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := catalog.SaveLive("google", AIStudioChat, []catalog.Model{
		{ID: "models/gemini-2.5-flash-image"},
		{ID: "models/gemini-3-pro"},
	}); err != nil {
		t.Fatal(err)
	}
	// the user's pick, as a hand-edited settings.json keeps it
	s := settings.Load()
	if s.ModelAPIs == nil {
		s.ModelAPIs = map[string]string{}
	}
	s.ModelAPIs["google/models/gemini-2.5-flash-image"] = string(Chat)
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	gp, err := Find("google")
	if err != nil {
		t.Fatal(err)
	}
	if got := gp.APIs("models/gemini-2.5-flash-image"); !slices.Equal(got, []Protocol{Chat}) {
		t.Errorf("one the user set to chat: APIs = %v, want [chat]", got)
	}
	// a Gemini base of the user's own: nothing is known of its image output
	rp, err := Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	if got := rp.APIs("models/gemini-2.5-flash-image"); got != nil {
		t.Errorf("a relay's Gemini base: APIs = %v, want none listed", got)
	}
	// the Gemini URL the user cleared stays cleared, and nothing says gemini
	gp.Gemini = ""
	if err := Save(*gp); err != nil {
		t.Fatal(err)
	}
	gp, err = Find("google")
	if err != nil {
		t.Fatal(err)
	}
	if gp.Gemini != "" {
		t.Fatalf("the cleared Gemini URL came back: %q", gp.Gemini)
	}
	if got := gp.APIs("models/gemini-2.5-flash-image"); got != nil {
		t.Errorf("no Gemini base: APIs = %v, want none listed", got)
	}
}
