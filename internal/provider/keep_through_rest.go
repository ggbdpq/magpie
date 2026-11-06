package provider

// TakesKeepThroughRest says KeepThroughRest can be set for p in its
// editor: a provider the user added, a plugin's provider, a moved
// built-in's among them, and a subscription signed in in magpie. The
// rest itself stays the vendor's judgement either way — what the
// setting changes is only where magpie puts the conversation next —
// so a subscription's pool may hold its seat through a short rest
// (#4030, a Kimi subscription's pool). A preset vendor's editor stays
// as it is.
func (p Provider) TakesKeepThroughRest() bool {
	if p.IsPlugin() {
		return true
	}
	if subscriptionID(p.ID) {
		return true
	}
	return p.Account == nil && p.Preset == "" && hasEndpoint(p)
}
