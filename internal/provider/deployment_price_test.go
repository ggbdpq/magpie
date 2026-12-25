package provider

import (
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

func TestDeploymentPriceFallback(t *testing.T) {
	useCatalog(t, `{
        "google":{"models":{"gemini-4-neon":{"id":"gemini-4-neon","cost":{"input":3,"output":15}},
                             "gemini-4-argon":{"id":"gemini-4-argon","cost":{"input":2,"output":10}}}},
        "anthropic":{"models":{"claude-opus-4-6":{"id":"claude-opus-4-6","cost":{"input":5,"output":25}}}},
        "deepseek":{"models":{"deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash","cost":{"input":0.15,"output":0.6}}}}
    }`)
	relay := Provider{ID: "relay"}
	for id, base := range map[string]string{
		"google/Gemini-4-Neon-Control":                 "google/gemini-4-neon",
		"claude-opus-4-6-thinking":                     "claude-opus-4-6",
		"deepseek/DeepSeek-V4.1-Flash-Expires-On-0910": "deepseek-v4.1-flash",
		"deepseek-v4.1-flash-expires-on-2026-09-10":    "deepseek-v4.1-flash",
	} {
		want, ok := MakerPrice(base)
		if !ok || PricedName(id) != base {
			t.Errorf("%s priced as %s, want %s", id, PricedName(id), base)
		}
		for via, price := range map[string]func(string) (catalog.Price, bool){"MakerPrice": MakerPrice, "ListPrice": relay.ListPrice} {
			if pr, ok := price(id); !ok || !pr.Same(want) {
				t.Errorf("%s(%s): %+v, %v; want %+v", via, id, pr, ok, want)
			}
		}
	}
	for _, id := range []string{
		"gemini-4-argon-control", "gemini-4-neon-thinking", "claude-opus-4-6-control",
		"deepseek-v4.1-flash-expires-on-0231", "deepseek-v4.1-flash-expires-on-0910-test",
		"deepseek-v4.1-flash-expires-on", "deepseek-v4.1-flash-other-0910",
		"gemini-4-neon-expires-on-0910",
	} {
		if pr, ok := MakerPrice(id); ok {
			t.Errorf("%s priced %+v", id, pr)
		}
	}
}

func TestDeploymentPriceOwnNameFirst(t *testing.T) {
	useCatalog(t, `{
        "google":{"models":{"gemini-4-neon":{"id":"gemini-4-neon","cost":{"input":3,"output":15}},
                             "gemini-4-neon-control":{"id":"gemini-4-neon-control","cost":{"input":7,"output":12}}}},
        "anthropic":{"models":{"claude-opus-4-6":{"id":"claude-opus-4-6","cost":{"input":5,"output":25}},
                               "claude-opus-4-6-thinking":{"id":"claude-opus-4-6-thinking","cost":{"input":7,"output":12}}}},
        "deepseek":{"models":{"deepseek-v4.1-flash":{"id":"deepseek-v4.1-flash","cost":{"input":0.15,"output":0.6}},
                              "deepseek-v4.1-flash-expires-on-0910":{"id":"deepseek-v4.1-flash-expires-on-0910","cost":{"input":7,"output":12}}}}
    }`)
	for _, id := range []string{"gemini-4-neon-control", "claude-opus-4-6-thinking", "deepseek-v4.1-flash-expires-on-0910"} {
		if pr, ok := MakerPrice(id); !ok || pr.Input != 7 || PricedName(id) != id {
			t.Errorf("%s: priced as %s, %+v, %v", id, PricedName(id), pr, ok)
		}
	}
}
