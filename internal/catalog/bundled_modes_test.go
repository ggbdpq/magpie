package catalog

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"testing"
)

// #8148: the shipped copy predates models.dev's fast (service_tier
// "priority") modes for OpenAI's gpt-6.2 models: a Fast call there was
// priced at the standard rate, about half of the priority price the
// maker bills (twice the standard one, on both models' pricing pages).
func TestShippedCopyListsFastModes(t *testing.T) {
	r, err := gzip.NewReader(bytes.NewReader(bundledGz))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]mdProvider
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatalf("the shipped copy doesn't read as a catalog: %v", err)
	}
	for _, model := range []string{"gpt-6.2-astra", "gpt-6.2-sol"} {
		m, ok := all["openai"].Models[model]
		if !ok || m.Cost == nil {
			t.Fatalf("%s: the shipped copy predates the model or its price, so a Fast call on it is priced at no maker's rate at all", model)
		}
		mode, ok := m.Experimental.Modes["fast"]
		if !ok || mode.Cost == nil {
			t.Fatalf("%s: the shipped copy lists no fast mode with a cost, so a Fast call is priced at the standard rate ($%v/M in, $%v/M out)", model, m.Cost.Input, m.Cost.Output)
		}
		if mode.Provider.Body.ServiceTier != "priority" {
			t.Fatalf("%s: the fast mode's tier is %q, want \"priority\"", model, mode.Provider.Body.ServiceTier)
		}
		if mode.Cost.Input != 2*m.Cost.Input || mode.Cost.Output != 2*m.Cost.Output {
			t.Fatalf("%s: the fast mode bills $%v/$%v per M, want twice the standard $%v/$%v", model, mode.Cost.Input, mode.Cost.Output, m.Cost.Input, m.Cost.Output)
		}
	}
}
