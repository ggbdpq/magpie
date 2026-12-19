package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
)

// ccPlugin is the Command Code plan as its plugin serves it: its
// requests go to plugin://, which names no vendor (treeman on Discord).
var ccPlugin = Provider{ID: CommandCodePlanID, Chat: pluginBase + CommandCodePlanID + "/v1", Responses: pluginBase + CommandCodePlanID + "/v1"}

// Only the vendors whose own pricing bills DeepSeek's models by the hour
// are: DeepSeek's API, Command Code's DeepSeek V4 models (not its flat
// deepseek-v4-flash-fast) and OpenCode Go's two. OpenCode Zen, a relay, a
// lookalike host and every other model keep one price.
func TestPeakOf(t *testing.T) {
	preset := func(id string) Provider {
		p, err := FromPreset(id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct {
		name  string
		p     Provider
		model string
		want  catalog.Peak
	}{
		{"deepseek", preset("deepseek"), "deepseek-flash", catalog.PeakDeepSeek},
		{"deepseek pro", preset("deepseek"), "deepseek-v4-pro", catalog.PeakDeepSeek},
		{"commandcode", preset("commandcode"), "deepseek/deepseek-v4.1-flash", catalog.PeakWeekdays},
		{"commandcode pro", preset("commandcode"), "deepseek/deepseek-v4-pro", catalog.PeakWeekdays},
		{"commandcode flash-fast", preset("commandcode"), "deepseek/deepseek-v4-flash-fast", ""},
		{"commandcode other", preset("commandcode"), "moonshotai/kimi-k3", ""},
		{"commandcode plan", Provider{ID: CommandCodePlanID}, "deepseek/deepseek-v4.1-flash", catalog.PeakWeekdays},
		{"commandcode plan's plugin", ccPlugin, "deepseek/deepseek-v4.1-flash", catalog.PeakWeekdays},
		{"commandcode plan's plugin flash-fast", ccPlugin, "deepseek/deepseek-v4-flash-fast", ""},
		{"another plugin", Provider{ID: "zen-free", Chat: pluginBase + "zen-free/v1"}, "deepseek-v4.1-flash", ""},
		{"opencode go", preset("opencode-go"), "deepseek-v4.1-flash", catalog.PeakWeekdays},
		{"opencode go other", preset("opencode-go"), "kimi-k3", ""},
		{"opencode zen", preset("opencode-zen"), "deepseek-v4.1-flash", ""},
		{"relay", Provider{ID: "relay", Chat: "https://relay.example/v1"}, "deepseek-v4.1-flash", ""},
		{"relay named deepseek", Provider{ID: "deepseek", Preset: "deepseek", Chat: "https://relay.example/v1"}, "deepseek-flash", ""},
		{"lookalike host", Provider{ID: "x", Chat: "https://api.deepseek.com.evil.example/v1"}, "deepseek-flash", ""},
		{"removed deepseek", Provider{ID: "deepseek"}, "deepseek-flash", catalog.PeakDeepSeek},
		{"openai", preset("openai"), "gpt-6-astra", ""},
		// Ollama Cloud: the two models its pricing page gives an Off-Peak
		// row, their dated tags too, and nothing else it serves
		{"ollama cloud flash", preset("ollama-cloud"), "deepseek-v4.1-flash", catalog.PeakOllama},
		{"ollama cloud pro", preset("ollama-cloud"), "deepseek-v4-pro", catalog.PeakOllama},
		{"ollama cloud dated flash", preset("ollama-cloud"), "deepseek-v4.1-flash:1017", catalog.PeakOllama},
		{"ollama cloud dated pro", preset("ollama-cloud"), "deepseek-v4-pro:0813", catalog.PeakOllama},
		{"ollama cloud v4-flash", preset("ollama-cloud"), "deepseek-v4-flash", ""},
		{"ollama cloud glm", preset("ollama-cloud"), "glm-5.3", ""},
		{"ollama cloud gpt-oss", preset("ollama-cloud"), "gpt-oss:120b", ""},
		{"ollama cloud lookalike tag", preset("ollama-cloud"), "deepseek-v4-pro-max:1", ""},
		{"removed ollama cloud", Provider{ID: "ollama-cloud"}, "deepseek-v4-pro", catalog.PeakOllama},
		{"ollama local", preset("ollama"), "deepseek-v4-pro", ""},
		{"relay named ollama cloud", Provider{ID: "ollama-cloud", Preset: "ollama-cloud", Chat: "https://relay.example/v1"}, "deepseek-v4-pro", ""},
		{"ollama lookalike host", Provider{ID: "x", Chat: "https://ollama.com.evil.example/v1"}, "deepseek-v4-pro", ""},
		{"opencode go at ollama's model", preset("opencode-go"), "deepseek-v4-pro:0813", ""},
		// Bailian's and the Qwen AI platform's China Token Plans (2026-12-14):
		// the five DeepSeek models their personal and team plans halve outside
		// DeepSeek's peak hours, never flat deepseek-v4-pro, Qwen/GLM models,
		// the international plans, DashScope pay as you go or a relay
		{"bailian plan flash", preset("bailian-token-plan"), "deepseek-v4.1-flash", catalog.PeakDeepSeek},
		{"bailian plan flash 1214", preset("bailian-token-plan"), "deepseek-v4.1-flash-1214", catalog.PeakDeepSeek},
		{"bailian plan flash 1017", preset("bailian-token-plan"), "deepseek-v4.1-flash-1017", catalog.PeakDeepSeek},
		{"bailian plan pro 0813", preset("bailian-token-plan"), "deepseek-v4-pro-0813", catalog.PeakDeepSeek},
		{"bailian plan v4 flash 0731", preset("bailian-token-plan"), "deepseek-v4-flash-0731", catalog.PeakDeepSeek},
		{"bailian plan prefixed flash", preset("bailian-token-plan"), "deepseek/deepseek-v4.1-flash-1214", catalog.PeakDeepSeek},
		{"bailian plan flat v4 pro", preset("bailian-token-plan"), "deepseek-v4-pro", ""},
		{"bailian plan qwen", preset("bailian-token-plan"), "qwen4-max", ""},
		{"bailian plan glm", preset("bailian-token-plan"), "glm-5.4", ""},
		{"qwen plan flash", preset("qwen-token-plan"), "deepseek-v4.1-flash", catalog.PeakDeepSeek},
		{"qwen plan flash 1214", preset("qwen-token-plan"), "deepseek-v4.1-flash-1214", catalog.PeakDeepSeek},
		{"qwen plan flash 1017", preset("qwen-token-plan"), "deepseek-v4.1-flash-1017", catalog.PeakDeepSeek},
		{"qwen plan pro 0813", preset("qwen-token-plan"), "deepseek-v4-pro-0813", catalog.PeakDeepSeek},
		{"qwen plan v4 flash 0731", preset("qwen-token-plan"), "deepseek-v4-flash-0731", catalog.PeakDeepSeek},
		{"qwen plan flat v4 pro", preset("qwen-token-plan"), "deepseek-v4-pro", ""},
		{"custom at bailian plan host", Provider{ID: "my-bailian", Chat: bailianTokenPlanBase}, "deepseek-v4.1-flash-1214", catalog.PeakDeepSeek},
		{"custom at qwen plan host", Provider{ID: "my-qwen", Chat: "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1"}, "deepseek-v4-pro-0813", catalog.PeakDeepSeek},
		{"removed bailian plan", Provider{ID: "bailian-token-plan"}, "deepseek-v4.1-flash", catalog.PeakDeepSeek},
		{"removed qwen plan", Provider{ID: "qwen-token-plan"}, "deepseek-v4-flash-0731", catalog.PeakDeepSeek},
		{"alibaba intl token plan", preset("alibaba-token-plan"), "deepseek-v4.1-flash", ""},
		{"qwencloud intl token plan", preset("qwencloud-token-plan"), "deepseek-v4.1-flash", ""},
		{"qwen cn pay as you go", preset("qwen-cn"), "deepseek-v4.1-flash", ""},
		{"qwen cn third-party flat", preset("qwen-cn"), "vanchin/deepseek-v4.1-flash", ""},
		{"relay cloned from bailian plan", Provider{ID: "r", Preset: "bailian-token-plan", Chat: "https://relay.example/v1"}, "deepseek-v4.1-flash", ""},
		{"bailian lookalike host", Provider{ID: "x", Chat: "https://token-plan.cn-beijing.maas.aliyuncs.com.evil.example/compatible-mode/v1"}, "deepseek-v4.1-flash", ""},
	} {
		if got := c.p.PeakOf(c.model); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.name, c.model, got, c.want)
		}
	}
}

// useDeepSeekCatalog puts a catalog in the cache that lists DeepSeek's
// deepseek-flash at its off-peak price, as models.dev's api.json does
// (its peak multiplier left out), OpenCode Zen's deepseek-v4.1-flash at
// its flat price and an OpenAI model: no network.
func useDeepSeekCatalog(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	model := func(id string, in, out float64) map[string]any {
		return map[string]any{"id": id, "cost": map[string]any{"input": in, "output": out}}
	}
	b, _ := json.Marshal(map[string]any{
		"deepseek": map[string]any{"id": "deepseek", "models": map[string]any{
			"deepseek-flash": model("deepseek-flash", 0.15, 0.6), "deepseek-v4.1-flash": model("deepseek-v4.1-flash", 0.15, 0.6)}},
		"opencode": map[string]any{"id": "opencode", "models": map[string]any{
			"deepseek-v4.1-flash": model("deepseek-v4.1-flash", 0.3, 1.2)}},
		"openai": map[string]any{"id": "openai", "models": map[string]any{
			"gpt-6-astra": model("gpt-6-astra", 2, 8)}},
	})
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
}

// A DeepSeek model's list price doubles at DeepSeek's peak hours, at the
// provider's price rate still, and so does a price the user set for it:
// the vendor doubles whatever its off-peak price is. OpenCode Zen's flat
// price and another vendor's model hold at every hour, set or not.
func TestPriceOfPeak(t *testing.T) {
	useDeepSeekCatalog(t)
	peak := time.Date(2026, 10, 29, 2, 0, 0, 0, time.UTC) // a Thursday
	off := time.Date(2026, 10, 29, 11, 0, 0, 0, time.UTC)
	preset := func(id string) Provider {
		p, err := FromPreset(id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	at := func(s settings.Settings, p Provider, model string, tm time.Time) float64 {
		t.Helper()
		pr, ok := priceOf(s, p, true, model, time.Time{})
		if !ok {
			t.Fatalf("%s %s: unpriced", p.ID, model)
		}
		return pr.In(tm).Input
	}
	none := settings.Settings{}
	ds := preset("deepseek")
	if a, b := at(none, ds, "deepseek-flash", peak), at(none, ds, "deepseek-flash", off); a != 0.3 || b != 0.15 {
		t.Errorf("deepseek-flash: %v at peak, %v off-peak; want 0.3, 0.15", a, b)
	}
	half := ds
	half.PriceRate = 0.5
	if a := at(none, half, "deepseek-flash", peak); a != 0.15 {
		t.Errorf("deepseek-flash at a 0.5 rate: %v at peak, want 0.15", a)
	}
	cc := preset("commandcode") // no catalog of its own: DeepSeek's price
	if a, b := at(none, cc, "deepseek/deepseek-v4.1-flash", peak), at(none, cc, "deepseek/deepseek-v4.1-flash", off); a != 0.3 || b != 0.15 {
		t.Errorf("commandcode deepseek-v4.1-flash: %v at peak, %v off-peak", a, b)
	}
	zen := preset("opencode-zen")
	if a, b := at(none, zen, "deepseek-v4.1-flash", peak), at(none, zen, "deepseek-v4.1-flash", off); a != 0.3 || b != 0.3 {
		t.Errorf("opencode zen deepseek-v4.1-flash: %v at peak, %v off-peak; want 0.3 both", a, b)
	}
	oa := preset("openai")
	if a, b := at(none, oa, "gpt-6-astra", peak), at(none, oa, "gpt-6-astra", off); a != 2 || b != 2 {
		t.Errorf("gpt-6-astra: %v at peak, %v off-peak; want 2 both", a, b)
	}
	// the user's own price for the model, or for every model of DeepSeek
	in, out, cache := 0.2, 0.8, 0.02
	for _, key := range []string{"deepseek/deepseek-flash", "deepseek/*", AnyPriceKey("deepseek-flash")} {
		s := settings.Settings{ModelPrices: map[string]settings.ModelPrice{key: {Input: &in, Output: &out, CacheRead: &cache, CacheWrite: &cache}}}
		if a, b := at(s, ds, "deepseek-flash", peak), at(s, ds, "deepseek-flash", off); a != 0.4 || b != 0.2 {
			t.Errorf("set at %s: %v at peak, %v off-peak; want 0.4, 0.2", key, a, b)
		}
	}
	for _, c := range []struct {
		p     Provider
		model string
	}{{zen, "deepseek-v4.1-flash"}, {oa, "gpt-6-astra"}} {
		for _, key := range []string{c.p.ID + "/" + c.model, AnyPriceKey(c.model)} {
			s := settings.Settings{ModelPrices: map[string]settings.ModelPrice{key: {Input: &in, Output: &out, CacheRead: &cache, CacheWrite: &cache}}}
			if a, b := at(s, c.p, c.model, peak), at(s, c.p, c.model, off); a != 0.2 || b != 0.2 {
				t.Errorf("%s set at %s: %v at peak, %v off-peak; want 0.2 both", c.p.ID, key, a, b)
			}
		}
	}
	// a provider gone since, priced at its maker's
	if pr, ok := priceOf(none, Provider{ID: "deepseek"}, false, "deepseek-flash", time.Time{}); !ok || pr.In(peak).Input != 0.3 {
		t.Errorf("removed deepseek: %+v %v", pr, ok)
	}
}

// ollamaCloudCatalog is models.dev's api.json as magpie had it on
// 2026-11-01, these entries byte for byte (descriptions and the like left
// out): Ollama Cloud's DeepSeek models at their Off-Peak row of
// https://ollama.com/pricing, its GLM at its one price, and DeepSeek's own
// API beside it.
const ollamaCloudCatalog = `{
"ollama-cloud":{"id":"ollama-cloud","api":"https://ollama.com/v1","name":"Ollama Cloud","models":{
"deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash","cost":{"input":0.15,"output":0.6,"cache_read":0.003}},
"deepseek-v4.1-flash:1017":{"id":"deepseek-v4.1-flash:1017","cost":{"input":0.15,"output":0.6,"cache_read":0.003}},
"deepseek-v4-pro":{"id":"deepseek-v4-pro","cost":{"input":0.66,"output":1.98,"cache_read":0.022}},
"glm-5.3":{"id":"glm-5.3","cost":{"input":1.4,"output":4.4,"cache_read":0.26}}}},
"deepseek":{"id":"deepseek","api":"https://api.deepseek.com","name":"DeepSeek","models":{
"deepseek-v4-pro":{"id":"deepseek-v4-pro","cost":{"input":0.66,"output":1.98,"cache_read":0.013}}}}
}`

// Ollama Cloud's DeepSeek V4.1 Flash and V4 Pro cost their listed
// (off-peak) price outside 12:00 to 18:00 UTC on weekdays and all of
// Saturday and Sunday, and double in those hours, which is its pricing page's peak
// row ($0.30/$1.20, $1.32/$3.96). Every edge is checked a minute either
// side, on the clock of the far zones a call can be written in. Its GLM,
// and DeepSeek's own API in Ollama's peak hours, cost what they did.
func TestOllamaCloudOffPeakPrice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), []byte(ollamaCloudCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	oc, err := FromPreset("ollama-cloud")
	if err != nil {
		t.Fatal(err)
	}
	ds, err := FromPreset("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	none := settings.Settings{}
	price := func(p Provider, model string, tm time.Time) catalog.Price {
		t.Helper()
		pr, ok := p.PriceAt(none, model, tm)
		if !ok {
			t.Fatalf("%s %s: unpriced", p.ID, model)
		}
		return pr.In(tm)
	}
	zones := []*time.Location{time.UTC, time.FixedZone("+14", 14*3600), time.FixedZone("-11", -11*3600)}
	utc := func(day, hm string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", day+" "+hm)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		day, hm string
		peak    bool
	}{
		{"2026-10-28", "11:59", false}, // a Wednesday
		{"2026-10-28", "12:00", true},
		{"2026-10-28", "17:59", true},
		{"2026-10-28", "18:00", false},
		{"2026-10-28", "02:00", false}, // DeepSeek's peak, not Ollama's
		{"2026-10-26", "12:00", true},  // a Monday
		{"2026-10-30", "17:59", true},  // a Friday
		{"2026-10-05", "13:00", true},  // a Chinese holiday: Ollama names none
		{"2026-10-31", "12:00", false}, // a Saturday
		{"2026-11-01", "17:59", false}, // a Sunday
	} {
		for _, z := range zones {
			tm := utc(c.day, c.hm).In(z)
			name := c.day + " " + c.hm + " UTC in " + z.String()
			f, pro := price(oc, "deepseek-v4.1-flash", tm), price(oc, "deepseek-v4-pro", tm)
			dated := price(oc, "deepseek-v4.1-flash:1017", tm)
			wantF := catalog.Price{Input: 0.15, Output: 0.6, CacheRead: 0.003}
			wantP := catalog.Price{Input: 0.66, Output: 1.98, CacheRead: 0.022}
			if c.peak {
				wantF, wantP = wantF.Times(2), wantP.Times(2)
			}
			if !f.Same(wantF) || !dated.Same(wantF) {
				t.Errorf("%s: flash %+v, dated %+v, want %+v", name, f, dated, wantF)
			}
			if !pro.Same(wantP) {
				t.Errorf("%s: pro %+v, want %+v", name, pro, wantP)
			}
			if g := price(oc, "glm-5.3", tm); !g.Same(catalog.Price{Input: 1.4, Output: 4.4, CacheRead: 0.26}) {
				t.Errorf("%s: glm-5.3 %+v, want its one price", name, g)
			}
			// DeepSeek's own API keeps its own hours: off-peak at Ollama's
			// peak, at peak at 02:00 on a weekday that isn't a holiday
			dsWant := catalog.Price{Input: 0.66, Output: 1.98, CacheRead: 0.013}
			if catalog.PeakDeepSeek.At(tm) {
				dsWant = dsWant.Times(2)
			}
			if d := price(ds, "deepseek-v4-pro", tm); !d.Same(dsWant) {
				t.Errorf("%s: deepseek's own %+v, want %+v", name, d, dsWant)
			}
		}
	}
	// the page's peak row, to the cent
	peak := price(oc, "deepseek-v4-pro", utc("2026-10-28", "15:00"))
	if peak.Input != 1.32 || peak.Output != 3.96 || peak.CacheRead != 0.044 {
		t.Errorf("deepseek-v4-pro at peak: %+v, want $1.32/$3.96/$0.044", peak)
	}
}

// commandCodeCatalog is models.dev's api.json as magpie had it on
// 2026-10-30, these entries byte for byte (descriptions and the like left
// out). DeepSeek lists V4.1 Flash only as deepseek-flash, by a dated
// canonical id; Command Code's own catalog lists its undated
// deepseek/deepseek-v4.1-flash, which comes first for its plan.
const commandCodeCatalog = `{
"deepseek":{"id":"deepseek","api":"https://api.deepseek.com","name":"DeepSeek","models":{
"deepseek-flash":{"id":"deepseek-flash","name":"DeepSeek Flash","cost":{"input":0.15,"output":0.6,"cache_read":0.003},"canonical_model_id":"deepseek/deepseek-v4.1-flash-1017"},
"deepseek-v4-pro":{"id":"deepseek-v4-pro","name":"DeepSeek V4 Pro","cost":{"input":0.66,"output":1.98,"cache_read":0.013},"canonical_model_id":"deepseek/deepseek-v4-pro"}}},
"commandcode":{"id":"commandcode","env":["CMD_API_KEY"],"npm":"@ai-sdk/openai-compatible","api":"https://api.commandcode.ai/provider/v1","name":"CommandCode","doc":"https://commandcode.ai/docs/provider","models":{
"deepseek/deepseek-v4.1-flash":{"id":"deepseek/deepseek-v4.1-flash","name":"DeepSeek V4.1 Flash","family":"deepseek-flash","cost":{"input":0.15,"output":0.6,"cache_read":0.003},"canonical_model_id":"deepseek/deepseek-v4.1-flash"},
"deepseek/deepseek-v4-pro":{"id":"deepseek/deepseek-v4-pro","name":"DeepSeek V4 Pro","cost":{"input":0.9,"output":2.7,"cache_read":0.02},"canonical_model_id":"deepseek/deepseek-v4-pro"}}}
}`

// The Command Code plan, served by its plugin, prices DeepSeek V4.1 Flash
// at Command Code's list price, doubled in its peak hours, where it showed
// no price at all and its calls were counted at nothing (treeman on
// Discord). A model DeepSeek prices keeps DeepSeek's price, and a price
// the user set is doubled at peak too.
func TestCommandCodePlanPrice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), []byte(commandCodeCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	peak := time.Date(2026, 10, 29, 2, 0, 0, 0, time.UTC) // a Thursday
	off := time.Date(2026, 10, 29, 11, 0, 0, 0, time.UTC)
	price := func(s settings.Settings, model string) catalog.Price {
		t.Helper()
		pr, ok := priceOf(s, ccPlugin, true, model, time.Time{})
		if !ok {
			t.Fatalf("%s: unpriced", model)
		}
		return pr
	}
	none := settings.Settings{}
	if pr, ok := ccPlugin.ListPrice("deepseek/deepseek-v4.1-flash"); !ok || pr.Input != 0.15 || pr.Output != 0.6 || pr.CacheRead != 0.003 {
		t.Errorf("list price: %+v %v; want 0.15/0.6/0.003", pr, ok)
	}
	pr := price(none, "deepseek/deepseek-v4.1-flash")
	if a, b := pr.In(peak), pr.In(off); a.Input != 0.3 || a.Output != 1.2 || b.Input != 0.15 || b.Output != 0.6 {
		t.Errorf("deepseek-v4.1-flash: %+v at peak, %+v off-peak", a, b)
	}
	// DeepSeek's own price comes first, as before
	if pr := price(none, "deepseek/deepseek-v4-pro"); pr.In(off).Input != 0.66 || pr.In(peak).Input != 1.32 {
		t.Errorf("deepseek-v4-pro: %+v", pr)
	}
	in, out, cache := 0.1, 0.4, 0.0
	for _, key := range []string{CommandCodePlanID + "/deepseek/deepseek-v4.1-flash", AnyPriceKey("deepseek/deepseek-v4.1-flash")} {
		s := settings.Settings{ModelPrices: map[string]settings.ModelPrice{key: {Input: &in, Output: &out, CacheRead: &cache, CacheWrite: &cache}}}
		pr := price(s, "deepseek/deepseek-v4.1-flash")
		if a, b := pr.In(peak), pr.In(off); a.Input != 0.2 || a.Output != 0.8 || b.Input != 0.1 || b.Output != 0.4 {
			t.Errorf("set at %s: %+v at peak, %+v off-peak", key, a, b)
		}
	}
	// another provider's id says nothing of Command Code's catalog: a relay
	// has its maker's price, DeepSeek's deepseek-flash, whose dated
	// canonical id (deepseek-v4.1-flash-1017) is this model's snapshot
	if pr, ok := (Provider{ID: "relay", Chat: "https://relay.example/v1"}).ListPrice("deepseek/deepseek-v4.1-flash"); !ok || pr.Input != 0.15 || pr.Output != 0.6 || pr.CacheRead != 0.003 {
		t.Errorf("a relay's price: %+v %v; want DeepSeek's 0.15/0.6/0.003", pr, ok)
	}
}

// A call an agent's own session file has (its provider session-unknown)
// is priced at its model's maker's list price; at DeepSeek's, it doubles
// in DeepSeek's peak hours, as DeepSeek bills it, not half its cost at
// peak (迎风渡 on Discord: local DeepSeek sessions came to half the bill).
// Each time is read on the clock of a far zone too. Another maker's model
// costs what it did at every hour, and so does a provider removed since,
// such as WorkBuddy, which bills its DeepSeek models by its own hours.
func TestUnknownProviderAtMakersPeak(t *testing.T) {
	useDeepSeekCatalog(t)
	none := settings.Settings{}
	zones := []*time.Location{time.UTC, time.FixedZone("+14", 14*3600), time.FixedZone("-11", -11*3600)}
	for _, c := range []struct {
		at   time.Time
		peak bool
	}{
		{time.Date(2026, 11, 26, 2, 0, 0, 0, time.UTC), true},    // a Thursday, 10:00 in China
		{time.Date(2026, 11, 26, 9, 59, 0, 0, time.UTC), true},   // its last minute
		{time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC), false},  // its end
		{time.Date(2026, 11, 26, 4, 30, 0, 0, time.UTC), false},  // between the two
		{time.Date(2026, 11, 28, 2, 0, 0, 0, time.UTC), false},   // a Saturday
		{time.Date(2026, 10, 5, 2, 0, 0, 0, time.UTC), false},    // 国庆节
		{time.Date(2026, 11, 25, 16, 30, 0, 0, time.UTC), false}, // the old 2025 night window
	} {
		for _, id := range []string{SessionFileProvider, "a-relay-removed-since", "workbuddy"} {
			for _, model := range []string{"deepseek-flash", "deepseek-v4.1-flash", "deepseek/deepseek-v4.1-flash"} {
				pr, ok := priceOf(none, Provider{ID: id}, false, model, time.Time{})
				if !ok {
					t.Fatalf("%s %s: unpriced", id, model)
				}
				want := 0.15
				if c.peak && id == SessionFileProvider {
					want = 0.3
				}
				for _, z := range zones {
					if got := pr.In(c.at.In(z)).Input; got != want {
						t.Errorf("%s %s at %v: %v, want %v", id, model, c.at.In(z), got, want)
					}
				}
			}
			pr, ok := priceOf(none, Provider{ID: id}, false, "gpt-6-astra", time.Time{})
			if !ok || pr.Peak != "" || pr.In(c.at).Input != 2 {
				t.Errorf("%s gpt-6-astra at %v: %+v %v, want 2 at every hour", id, c.at, pr, ok)
			}
		}
	}
}

// bailianPlanCatalog is models.dev's api.json as of 2026-12-17, these entries
// byte for byte (descriptions and the like left out): alibaba-token-plan-cn at
// its membership's $0, alibaba (Model Studio international) listing its
// standard/peak rates for deepseek-v4.1-flash-1214 ($0.30/$1.20/$0.006),
// deepseek-v4-flash-0731 ($0.44/$1.32/$0.044) and April's flat deepseek-v4-pro
// ($1.65/$3.30), DeepSeek's own API with deepseek-flash moved to
// deepseek/deepseek-v4.1-flash-1214, Mistral reselling -1017 at $0.30/$1.20,
// and OpenRouter for a user's catalog override.
const bailianPlanCatalog = `{
"alibaba-token-plan-cn":{"id":"alibaba-token-plan-cn","models":{
"deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash","cost":{"input":0,"output":0,"cache_read":0},"canonical_model_id":"deepseek/deepseek-v4.1-flash"},
"deepseek-v4.1-flash-1214":{"id":"deepseek-v4.1-flash-1214","cost":{"input":0,"output":0,"cache_read":0},"canonical_model_id":"deepseek/deepseek-v4.1-flash-1214"},
"deepseek-v4.1-flash-1017":{"id":"deepseek-v4.1-flash-1017","cost":{"input":0,"output":0,"cache_read":0},"canonical_model_id":"deepseek/deepseek-v4.1-flash-1017"},
"deepseek-v4-pro-0813":{"id":"deepseek-v4-pro-0813","cost":{"input":0,"output":0,"cache_read":0},"canonical_model_id":"deepseek/deepseek-v4-pro-0813"},
"deepseek-v4-flash-0731":{"id":"deepseek-v4-flash-0731","cost":{"input":0,"output":0,"cache_read":0}},
"deepseek-v4-pro":{"id":"deepseek-v4-pro","cost":{"input":0,"output":0,"cache_read":0}},
"qwen4-max":{"id":"qwen4-max","cost":{"input":0,"output":0}}}},
"alibaba":{"id":"alibaba","api":"https://dashscope-intl.aliyuncs.com/compatible-mode/v1","models":{
"deepseek-v4.1-flash-1214":{"id":"deepseek-v4.1-flash-1214","cost":{"input":0.3,"output":1.2,"cache_read":0.006},"canonical_model_id":"deepseek/deepseek-v4.1-flash-1214"},
"deepseek-v4-flash-0731":{"id":"deepseek-v4-flash-0731","cost":{"input":0.44,"output":1.32,"cache_read":0.044}},
"deepseek-v4-pro":{"id":"deepseek-v4-pro","cost":{"input":1.65,"output":3.3,"cache_read":0.14}},
"qwen4-max":{"id":"qwen4-max","cost":{"input":1.5,"output":6,"cache_read":0.3}}}},
"deepseek":{"id":"deepseek","api":"https://api.deepseek.com","models":{
"deepseek-flash":{"id":"deepseek-flash","cost":{"input":0.15,"output":0.6,"cache_read":0.003},"canonical_model_id":"deepseek/deepseek-v4.1-flash-1214"},
"deepseek-v4-pro":{"id":"deepseek-v4-pro","cost":{"input":0.66,"output":1.98,"cache_read":0.022},"canonical_model_id":"deepseek/deepseek-v4-pro-0813"}}},
"mistral":{"id":"mistral","models":{
"deepseek-v4-1-flash-1017":{"id":"deepseek-v4-1-flash-1017","cost":{"input":0.3,"output":1.2,"cache_read":0.007},"canonical_model_id":"deepseek/deepseek-v4.1-flash-1017"}}},
"openrouter":{"id":"openrouter","models":{
"deepseek-v4.1-flash-1214":{"id":"deepseek-v4.1-flash-1214","cost":{"input":0.28,"output":1.12,"cache_read":0.01}}}}
}`

// Bailian's and the Qwen AI platform's China Token Plans halve the five
// DeepSeek models their 2026-12-14 overviews name outside DeepSeek's peak
// hours (09:00–12:00 and 14:00–18:00 UTC+8 on weekdays, weekends and China's
// public holidays off-peak all day), matching DeepSeek's official rates:
// V4.1 Flash (undated, -1017 and -1214) is $0.15/$0.60/$0.003 off-peak and
// $0.30/$1.20/$0.006 at peak, V4 Pro 0813 is $0.66/$1.98/$0.022 and
// $1.32/$3.96/$0.044, and V4 Flash 0731 is half Alibaba's standard rate
// ($0.22/$0.66/$0.022 off-peak, $0.44/$1.32/$0.044 at peak), never 4x from
// alibaba's international flat entry and never Mistral's resale on -1017.
// Un-suffixed deepseek-v4-pro, Qwen models, the international Token Plans, a
// user's price or catalog override, and a relay keep their own prices.
func TestBailianTokenPlanDeepSeekOffPeakPrice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), []byte(bailianPlanCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)

	preset := func(id string) Provider {
		p, err := FromPreset(id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, id := range []string{"bailian-token-plan", "qwen-token-plan"} {
		pr := Preset(id)
		found := false
		for _, m := range pr.Models {
			if m == "deepseek-v4.1-flash-1214" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s preset models %v lack deepseek-v4.1-flash-1214", id, pr.Models)
		}
	}

	none := settings.Settings{}
	price := func(s settings.Settings, p Provider, model string, tm time.Time) catalog.Price {
		t.Helper()
		pr, ok := p.PriceAt(s, model, tm)
		if !ok {
			t.Fatalf("%s %s: unpriced", p.ID, model)
		}
		return pr.In(tm)
	}
	utc := func(day, hm string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", day+" "+hm)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	peak := utc("2026-12-17", "02:00") // Thursday, 10:00 in China
	off := utc("2026-12-17", "11:00")  // Thursday, 19:00 in China

	for _, id := range []string{"bailian-token-plan", "qwen-token-plan"} {
		plan := preset(id)
		pricer := plan.Pricer()
		for _, c := range []struct {
			model string
			off   catalog.Price
			peaks bool
		}{
			{"deepseek-v4.1-flash", catalog.Price{Input: 0.15, Output: 0.6, CacheRead: 0.003}, true},
			{"deepseek-v4.1-flash-1214", catalog.Price{Input: 0.15, Output: 0.6, CacheRead: 0.003}, true},
			{"deepseek-v4.1-flash-1017", catalog.Price{Input: 0.15, Output: 0.6, CacheRead: 0.003}, true},
			{"deepseek-v4-pro-0813", catalog.Price{Input: 0.66, Output: 1.98, CacheRead: 0.022}, true},
			{"deepseek-v4-flash-0731", catalog.Price{Input: 0.22, Output: 0.66, CacheRead: 0.022}, true},
			{"deepseek-v4-pro", catalog.Price{Input: 1.65, Output: 3.3, CacheRead: 0.14}, false},
			{"qwen4-max", catalog.Price{Input: 1.5, Output: 6, CacheRead: 0.3}, false},
		} {
			if list, ok := plan.ListPrice(c.model); !ok || !list.Same(c.off) {
				t.Errorf("%s ListPrice(%s) = %+v, %v; want %+v", id, c.model, list, ok, c.off)
			}
			if list, ok, free := pricer.Prices(none, c.model); !ok || free || !list.Same(c.off) {
				t.Errorf("%s Pricer(%s) = %+v, %v, free=%v; want %+v", id, c.model, list, ok, free, c.off)
			}
			wantPeak := c.off
			if c.peaks {
				wantPeak = c.off.Times(2)
			}
			if gotOff, gotPeak := price(none, plan, c.model, off), price(none, plan, c.model, peak); !gotOff.Same(c.off) || !gotPeak.Same(wantPeak) {
				t.Errorf("%s %s: off %+v (want %+v), peak %+v (want %+v)", id, c.model, gotOff, c.off, gotPeak, wantPeak)
			}
		}
	}

	// Every boundary minute of DeepSeek's schedule, weekends and statutory
	// holidays, across far zones.
	bailian := preset("bailian-token-plan")
	zones := []*time.Location{time.UTC, time.FixedZone("+14", 14*3600), time.FixedZone("-11", -11*3600)}
	for _, c := range []struct {
		day, hm string
		peak    bool
	}{
		{"2026-12-17", "00:59", false}, // 08:59 in China
		{"2026-12-17", "01:00", true},  // 09:00 in China
		{"2026-12-17", "03:59", true},  // 11:59 in China
		{"2026-12-17", "04:00", false}, // 12:00 noon break
		{"2026-12-17", "05:59", false}, // 13:59 noon break
		{"2026-12-17", "06:00", true},  // 14:00 in China
		{"2026-12-17", "09:59", true},  // 17:59 in China
		{"2026-12-17", "10:00", false}, // 18:00 in China
		{"2026-12-19", "02:00", false}, // Saturday
		{"2026-12-20", "07:00", false}, // Sunday
		{"2026-10-05", "02:00", false}, // 国庆节 on a Monday
	} {
		for _, z := range zones {
			tm := utc(c.day, c.hm).In(z)
			want := catalog.Price{Input: 0.15, Output: 0.6, CacheRead: 0.003}
			if c.peak {
				want = want.Times(2)
			}
			if got := price(none, bailian, "deepseek-v4.1-flash-1214", tm); !got.Same(want) {
				t.Errorf("%s %s in %s: %+v, want %+v", c.day, c.hm, z, got, want)
			}
		}
	}

	// International Token Plans keep alibaba's flat prices at every hour.
	for _, id := range []string{"alibaba-token-plan", "qwencloud-token-plan"} {
		intl := preset(id)
		want := catalog.Price{Input: 0.3, Output: 1.2, CacheRead: 0.006}
		if a, b := price(none, intl, "deepseek-v4.1-flash-1214", peak), price(none, intl, "deepseek-v4.1-flash-1214", off); !a.Same(want) || !b.Same(want) {
			t.Errorf("%s deepseek-v4.1-flash-1214: peak %+v, off %+v; want flat %+v", id, a, b, want)
		}
	}

	// User-set price is the off-peak base and doubles at peak, untouched by alibaba's halving.
	in, out, cache := 0.12, 0.48, 0.01
	userSet := settings.Settings{ModelPrices: map[string]settings.ModelPrice{
		"bailian-token-plan/deepseek-v4.1-flash-1214": {Input: &in, Output: &out, CacheRead: &cache, CacheWrite: &cache},
	}}
	if a, b := price(userSet, bailian, "deepseek-v4.1-flash-1214", off), price(userSet, bailian, "deepseek-v4.1-flash-1214", peak); a.Input != 0.12 || b.Input != 0.24 {
		t.Errorf("user-set price: off %+v, peak %+v; want 0.12, 0.24", a, b)
	}

	// User-set Catalog override keeps that catalog's own list price unhalved as the off-peak base.
	customCat := bailian
	customCat.Catalog = "openrouter"
	if list, ok := customCat.ListPrice("deepseek-v4.1-flash-1214"); !ok || list.Input != 0.28 || list.Output != 1.12 {
		t.Errorf("user-set catalog ListPrice = %+v, %v; want OpenRouter's 0.28/1.12", list, ok)
	}

	// A relay cloned from bailian-token-plan at its own URL bills flat, not halved or doubled.
	relay := bailian
	relay.ID = "my-relay"
	relay.Chat, relay.Responses, relay.Anthropic = "https://relay.example/v1", "", ""
	if a, b := price(none, relay, "deepseek-v4.1-flash-1214", off), price(none, relay, "deepseek-v4.1-flash-1214", peak); a.Input != 0.3 || b.Input != 0.3 {
		t.Errorf("cloned relay: off %+v, peak %+v; want flat 0.30", a, b)
	}
}
