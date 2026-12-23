package agentplug

import (
	"strings"
	"testing"
)

// agent.currentModelsFrom names the key path whose entries connect is
// given as currentModels, for an agent whose entries are kept outside its
// merge key. It is json only, and never the model's own key.
func TestCurrentModelsFromRefused(t *testing.T) {
	src := func(format, extra string) string {
		return `export const agent = { id: "lx", config: "~/.lx.json", format: "` + format + `", model: "llm.model", ` + extra + ` };`
	}
	if a, err := compileSrc(t, src("json", `merge: ["mods"], currentModelsFrom: "models"`)); err != nil || a.Desc.CurrentModels != "models" {
		t.Fatalf("currentModelsFrom: %v %+v", err, a)
	}
	// a blank one is no key at all: the module loads and names none
	if a, err := compileSrc(t, src("json", `currentModelsFrom: "   "`)); err != nil || a.Desc.CurrentModels != "" {
		t.Fatalf("blank currentModelsFrom: %v %+v", err, a)
	}
	bad := map[string]string{
		src("json", `currentModelsFrom: "llm.model"`): "the model's own key",
		src("yaml", `currentModelsFrom: "models"`):    "for a json agent.config",
	}
	for s, want := range bad {
		if _, err := compileSrc(t, s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", s, err, want)
		}
	}
}
