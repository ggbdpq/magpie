package provider

import (
	"slices"
	"testing"
)

// #10604: a save whose picks predate the remap — an editor left open over
// `magpie model id`, or ids typed as the vendor spells them — wrote the
// provider's own ids into providers.json while ModelIDs still listed the
// models by the user's ids. The remapped models then showed twice (the own
// id served beside the one it is listed by), and a later save that held
// both spells appended the listed ids at the end (the reporter's models
// grew from 8 to 12). Picks are saved by the ids the models are listed by:
// one id is one model.
func TestSavePicksOfRemappedModelsByTheirListedIDs(t *testing.T) {
	localIDHome(t)
	picks := []string{"deepseek-v4.1-flash-1017", "grok-4.6", "grok-4.6@500k"}
	if err := SavePicks(Provider{ID: "relay-a", Name: "relay-a", Key: "sk-relay-a", Chat: "https://relay-a.example.invalid/v1", Models: picks}); err != nil {
		t.Fatal(err)
	}
	setID(t, "relay-a/deepseek-v4.1-flash-1017", "deepseek-v4.1-flash")
	if got := findProvider(t, "relay-a").Models; !slices.Equal(got, []string{"deepseek-v4.1-flash", "grok-4.6", "grok-4.6@500k"}) {
		t.Fatalf("after the remap the picks are %v", got)
	}
	// an editor whose draft still holds the ids the vendor spells
	if err := SavePicks(Provider{ID: "relay-a", Name: "relay-a", Key: "sk-relay-a", Chat: "https://relay-a.example.invalid/v1", Models: picks}); err != nil {
		t.Fatal(err)
	}
	if got := findProvider(t, "relay-a").Models; !slices.Equal(got, []string{"deepseek-v4.1-flash", "grok-4.6", "grok-4.6@500k"}) {
		t.Fatalf("a save of picks picked before the remap wrote %v, want the ids the models are listed by [deepseek-v4.1-flash grok-4.6 grok-4.6@500k]", got)
	}
	// both spells of one model — what the duplicated list shows — keep one
	both := []string{"deepseek-v4.1-flash-1017", "deepseek-v4.1-flash", "grok-4.6", "grok-4.6@500k"}
	if err := SavePicks(Provider{ID: "relay-a", Name: "relay-a", Key: "sk-relay-a", Chat: "https://relay-a.example.invalid/v1", Models: both}); err != nil {
		t.Fatal(err)
	}
	if got := findProvider(t, "relay-a").Models; !slices.Equal(got, []string{"deepseek-v4.1-flash", "grok-4.6", "grok-4.6@500k"}) {
		t.Fatalf("a save of both spells wrote %v, want one of the pair kept [deepseek-v4.1-flash grok-4.6 grok-4.6@500k]", got)
	}
}
