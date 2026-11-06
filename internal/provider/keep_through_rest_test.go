package provider

import "testing"

// The editor offers "Keep the conversation through a short rest" to a
// provider the user added, to a plugin's provider, and to a signed-in
// subscription's pool (#4030, the reporter's Kimi subscription: the rest
// stays the vendor's judgement, so a subscription may hold its seat), a
// moved built-in's among them, which is a plugin's provider too; never to
// a preset vendor's, whose editor stays as it is.
func TestTakesKeepThroughRest(t *testing.T) {
	moved := PluginForTest("cursor", "cursor")
	moved.Account.moved = true
	for _, c := range []struct {
		name string
		p    Provider
		want bool
	}{
		{"a relay of the user's", Provider{ID: "agg", Key: "k", Chat: "http://127.0.0.1:8317/v1"}, true},
		{"a plugin's", PluginAccountForTest("sensenova", "sensenova", "sensenova"), true},
		{"a moved built-in's", moved, true},
		{"a signed-in subscription's", Provider{ID: "codex", Account: &Account{Agent: "codex", User: "me@example.com"}}, true},
		{"a preset's", Provider{ID: "openai", Preset: "openai", Key: "k", Chat: "https://api.openai.com/v1"}, false},
	} {
		if got := c.p.TakesKeepThroughRest(); got != c.want {
			t.Errorf("%s: takes it %v, want %v", c.name, got, c.want)
		}
	}
}
