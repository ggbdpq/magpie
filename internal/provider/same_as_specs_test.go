package provider

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
)

// pinmmis on X (10-29): one model from several relays, renamed to be told
// apart ("ds.4.1(WB)" for deepseek-v4.1-flash), had none of its specs, and
// there was no way to say which model it is short of typing each spec.
// The editor's Same as (ModelSameAs) now gives it that model's window,
// reply limit, levels and images wherever a model's entry is read; what
// the user set of its own still wins, and the provider's own list too.
func TestSameAsGivesAnUnlistedModelItsSpecs(t *testing.T) {
	priceHome(t)
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), []byte(`{
	  "deepseek":{"id":"deepseek","models":{"deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash","limit":{"context":1048576,"output":393216},
	    "reasoning":true,"reasoning_options":[{"type":"effort","values":["high","max"]}],"modalities":{"input":["text"]},"cost":{"input":0.14,"output":0.28}}}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	if err := Save(Provider{ID: "wb", Name: "WB", Key: "k", Chat: "https://wb.example/v1",
		Models: []string{"ds.4.1(WB)", "ds.4.1(own)", "deepseek-v4.1-flash [WB]"}}); err != nil {
		t.Fatal(err)
	}
	entry := func(id string) Entry {
		t.Helper()
		for _, e := range Catalog() {
			if e.ID == id {
				return e
			}
		}
		t.Fatalf("no entry %s", id)
		return Entry{}
	}
	if e := entry("wb/ds.4.1(WB)"); e.Context == 1048576 || len(e.Efforts) > 0 {
		t.Fatalf("specs before any Same as: %d %v", e.Context, e.Efforts)
	}
	// a channel's tag in brackets on an id models.dev knows: no word needed
	if e := entry("wb/deepseek-v4.1-flash [WB]"); e.Context != 1048576 || !slices.Equal(e.Efforts, []string{"high", "max"}) {
		t.Errorf("tagged id: %d %v", e.Context, e.Efforts)
	}
	same := "deepseek-v4.1-flash"
	if err := SetModelPrefs("wb", map[string]ModelPref{"ds.4.1(WB)": {Same: &same}, "ds.4.1(own)": {Same: &same}}); err != nil {
		t.Fatal(err)
	}
	p, err := Find("wb")
	if err != nil {
		t.Fatal(err)
	}
	if err := SetContext(*p, "ds.4.1(own)", 200000); err != nil {
		t.Fatal(err)
	}
	e := entry("wb/ds.4.1(WB)")
	if e.Context != 1048576 || e.Output != 393216 || !e.Reasoning || !slices.Equal(e.Efforts, []string{"high", "max"}) || e.Images {
		t.Errorf("after Same as: window %d, out %d, reasoning %v, levels %v, images %v", e.Context, e.Output, e.Reasoning, e.Efforts, e.Images)
	}
	if e := entry("wb/ds.4.1(own)"); e.Context != 200000 {
		t.Errorf("the user's own window lost to Same as: %d", e.Context)
	}
	// taken back: its specs go with it
	none := ""
	if err := SetModelPrefs("wb", map[string]ModelPref{"ds.4.1(WB)": {Same: &none}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := settings.Load().ModelSameAs["wb/ds.4.1(WB)"]; ok {
		t.Fatal("Same as kept")
	}
	if e := entry("wb/ds.4.1(WB)"); e.Context == 1048576 || len(e.Efforts) > 0 {
		t.Errorf("specs kept after Same as was taken back: %d %v", e.Context, e.Efforts)
	}
}

// ZJH100 (#10743): a self-hosted endpoint keeps the id glm-4.6 while what
// answers behind it became deepseek-v4.1-flash. Same as said so, and the
// routing groups and the price followed it, but the levels stayed
// glm-4.6's: the catalog lists glm-4.6, and its word was heard only where
// it has nothing to say (the test above). Same as now gives a listed model
// the levels of the model the user named too, in place of its own entry's;
// an override and the levels the user keeps still win, and a target the
// catalog lists with no levels of its own leaves the entry's own.
func TestSameAsGivesAListedModelItsLevels(t *testing.T) {
	priceHome(t)
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), []byte(`{
	  "zai":{"id":"zai","models":{
	    "glm-4.6":{"id":"glm-4.6","limit":{"context":200000,"output":32000},"reasoning":true,
	      "reasoning_options":[{"type":"effort","values":["high","max"]}],"modalities":{"input":["text"]},"cost":{"input":0.2,"output":0.6}},
	    "glm-4.7":{"id":"glm-4.7","limit":{"context":200000,"output":32000},"reasoning":true,
	      "reasoning_options":[{"type":"effort","values":["high"]}],"modalities":{"input":["text"]},"cost":{"input":0.2,"output":0.6}}}},
	  "deepseek":{"id":"deepseek","models":{
	    "deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash","limit":{"context":1048576,"output":393216},"reasoning":true,
	      "reasoning_options":[{"type":"effort","values":["off","low"]}],"modalities":{"input":["text"]},"cost":{"input":0.14,"output":0.28}},
	    "quiet-1":{"id":"quiet-1","limit":{"context":65536,"output":8192},"reasoning":true,
	      "modalities":{"input":["text"]},"cost":{"input":0.1,"output":0.2}}}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	if err := Save(Provider{ID: "self", Name: "Self", Key: "k", Chat: "https://self.example/v1",
		Models: []string{"glm-4.6", "glm-4.7"}}); err != nil {
		t.Fatal(err)
	}
	entry := func(id string) Entry {
		t.Helper()
		for _, e := range Catalog() {
			if e.ID == id {
				return e
			}
		}
		t.Fatalf("no entry %s", id)
		return Entry{}
	}
	if e := entry("self/glm-4.6"); !slices.Equal(e.Efforts, []string{"high", "max"}) {
		t.Fatalf("levels before any Same as: %v", e.Efforts)
	}
	same := "deepseek-v4.1-flash"
	if err := SetModelPrefs("self", map[string]ModelPref{"glm-4.6": {Same: &same}}); err != nil {
		t.Fatal(err)
	}
	if e := entry("self/glm-4.6"); !slices.Equal(e.Efforts, []string{"off", "low"}) {
		t.Errorf("levels after Same as: %v, want the target's [off low]", e.Efforts)
	}
	p, err := Find("self")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Known("glm-4.6"); !slices.Equal(got, []string{"off", "low"}) {
		t.Errorf("levels the gateway fits an effort to: %v, want the target's [off low]", got)
	}
	// the user's own word on the levels wins: an override in place of them
	override := []string{"low"}
	if err := SetModelPrefs("self", map[string]ModelPref{"glm-4.6": {Override: &override}}); err != nil {
		t.Fatal(err)
	}
	if e := entry("self/glm-4.6"); !slices.Equal(e.Efforts, []string{"low"}) {
		t.Errorf("levels under the user's override: %v, want [low]", e.Efforts)
	}
	// and the levels the user keeps of what is offered narrow it
	none := []string{}
	empty := ""
	kept := []string{"low"}
	if err := SetModelPrefs("self", map[string]ModelPref{"glm-4.6": {Override: &none, Efforts: &kept}}); err != nil {
		t.Fatal(err)
	}
	if e := entry("self/glm-4.6"); !slices.Equal(e.Efforts, []string{"low"}) {
		t.Errorf("levels the user kept: %v, want [low]", e.Efforts)
	}
	// taken back: its own levels again
	if err := SetModelPrefs("self", map[string]ModelPref{"glm-4.6": {Same: &empty, Efforts: &none}}); err != nil {
		t.Fatal(err)
	}
	if e := entry("self/glm-4.6"); !slices.Equal(e.Efforts, []string{"high", "max"}) {
		t.Errorf("levels after Same as was taken back: %v, want its own [high max]", e.Efforts)
	}
	// a target the catalog lists with no levels of its own: nothing to
	// inherit, the entry's own stay
	quiet := "quiet-1"
	if err := SetModelPrefs("self", map[string]ModelPref{"glm-4.7": {Same: &quiet}}); err != nil {
		t.Fatal(err)
	}
	if e := entry("self/glm-4.7"); !slices.Equal(e.Efforts, []string{"high"}) {
		t.Errorf("levels with a levelless target: %v, want its own [high]", e.Efforts)
	}
}
