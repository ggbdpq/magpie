package usage

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// #9787: one key bills 0.8 times OpenAI's price, the other its full
// price. Which price that is depends on the tier the reply named. An
// absolute price of the same amount is not OpenAI's price.
func TestOpenAITierAtCallRate(t *testing.T) {
	resetUsageTest(t)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), ".cache"))
	if err := os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.CachePath(), []byte(`{
  "openai":{"id":"openai","models":{"gpt-6.2-sol":{"id":"gpt-6.2-sol","cost":{"input":2,"output":10},
  "experimental":{"modes":{"fast":{"provider":{"body":{"service_tier":"priority"}},"cost":{"input":4,"output":20}}}}}}},
  "reseller":{"id":"reseller","models":{"gpt-6.2-sol":{"id":"gpt-6.2-sol","cost":{"input":2,"output":10}}}}
 }`), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)

	const model = "gpt-6.2-sol"
	const qualified = "openai/" + model
	discounted, plain := provider.KeyID("one"), provider.KeyID("two")
	for _, id := range []string{"metered", "fixed", "other"} {
		p := provider.Provider{ID: id, Name: id, Chat: "https://relay.example/v1", Catalog: "openai", Key: "one",
			Keys: []provider.KeyAccount{{Name: "Second", Key: "two"}}, KeyPriceRates: map[string]float64{discounted: 0.8}}
		if id == "other" {
			p.Catalog = "reseller,openai"
		}
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := settings.Save(settings.Settings{ModelPrices: map[string]settings.ModelPrice{
		"fixed/" + model:     settings.StatedPrice(catalog.Price{Input: 2, Output: 10}),
		"fixed/" + qualified: settings.StatedPrice(catalog.Price{}),
	}}); err != nil {
		t.Fatal(err)
	}
	price := Pricer()
	for _, c := range []struct {
		provider, key, model, tier string
		want                       float64
	}{
		{"metered", discounted, model, "priority", 0.0128},
		{"metered", discounted, model, "default", 0.0064},
		{"metered", plain, model, "priority", 0.016},
		{"metered", plain, model, "default", 0.008},
		{"metered", plain, qualified, "priority", 0.016},
		{"metered", discounted, qualified, "priority", 0.0128},
		{"other", plain, model, "priority", 0.008},
		{"fixed", discounted, model, "priority", 0.008},
		{"fixed", plain, qualified, "priority", 0},
	} {
		r := Record{Time: time.Now(), Provider: c.provider, ProviderKeyID: c.key, Model: c.model, Served: c.model,
			TierSent: "priority", TierServed: c.tier, Input: 2000, Output: 400}
		pr := price(r)
		if pr == nil {
			t.Fatalf("%s %s: unpriced", c.provider, c.model)
		}
		if got := r.CostAt(*pr); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s %s %s key %s: $%v, want $%v", c.provider, c.model, c.tier, c.key, got, c.want)
		}
	}
}
