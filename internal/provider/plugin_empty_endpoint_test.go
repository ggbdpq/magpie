package provider

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
)

// A plugin provider whose model list is currently empty (for instance after a
// cold-start listing failure before any list was cached) still derives its
// protocol endpoint from its declared AI SDK package, API base, or fallback
// state, matching how pluginFetch already sends unlisted models (#9436).
// Auth-only plugins (with no npm, api, or failed models hook) and decide-only
// plugins keep no conversation endpoint.
func TestPluginProviderKeepsEndpointWhenModelsEmpty(t *testing.T) {
	claudeHome(t)
	cases := []struct {
		name      string
		pp        plugin.Provider
		wantProto []Protocol
		wantBase  map[Protocol]string
		decide    bool
	}{
		{
			name:      "openai-compatible",
			pp:        plugin.Provider{ID: "myplug", Name: "MyPlug", NPM: "@ai-sdk/openai-compatible", API: "https://api.example.com/v1"},
			wantProto: []Protocol{Chat},
			wantBase:  map[Protocol]string{Chat: "plugin://myplug/v1"},
		},
		{
			name:      "anthropic",
			pp:        plugin.Provider{ID: "anthplug", Name: "AnthPlug", NPM: "@ai-sdk/anthropic"},
			wantProto: []Protocol{Anthropic},
			wantBase:  map[Protocol]string{Anthropic: "plugin://anthplug"},
		},
		{
			name:      "openai-responses",
			pp:        plugin.Provider{ID: "oaiplug", Name: "OAIPlug", NPM: "@ai-sdk/openai"},
			wantProto: []Protocol{Responses},
			wantBase:  map[Protocol]string{Responses: "plugin://oaiplug/v1"},
		},
		{
			name:      "google-code-assist",
			pp:        plugin.Provider{ID: "gemplug", Name: "GemPlug", NPM: "@ai-sdk/google"},
			wantProto: []Protocol{CodeAssist},
			wantBase:  map[Protocol]string{CodeAssist: "plugin://gemplug"},
		},
		{
			name:      "api-only-defaults-to-chat",
			pp:        plugin.Provider{ID: "apiplug", Name: "APIPlug", API: "https://api.example.com/v1"},
			wantProto: []Protocol{Chat},
			wantBase:  map[Protocol]string{Chat: "plugin://apiplug/v1"},
		},
		{
			name:      "fellback-without-config-defaults-to-chat",
			pp:        plugin.Provider{ID: "fbplug", Name: "FBPlug", FellBack: true},
			wantProto: []Protocol{Chat},
			wantBase:  map[Protocol]string{Chat: "plugin://fbplug/v1"},
		},
		{
			name:      "auth-only-search-plugin-stays-empty",
			pp:        plugin.Provider{ID: "seekco", Name: "SeekCo"},
			wantProto: nil,
		},
		{
			name:      "decide-only-plugin-stays-decide-only",
			pp:        plugin.Provider{ID: "decplug", Name: "DecPlug", NPM: "@ai-sdk/openai-compatible", API: "https://api.example.com/v1", Decide: true},
			wantProto: nil,
			decide:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := pluginProvider(tc.pp, pluginLogin{acct: plugin.Account{Key: tc.pp.ID}})
			if got := p.Speaks(); !slices.Equal(got, tc.wantProto) {
				t.Fatalf("Speaks() = %v, want %v", got, tc.wantProto)
			}
			for proto, want := range tc.wantBase {
				if got := p.Base(proto); got != want {
					t.Fatalf("Base(%s) = %q, want %q", proto, got, want)
				}
			}
			if tc.decide && !p.DecideOnly() {
				t.Fatalf("DecideOnly() = false, want true (Chat=%q Responses=%q Anthropic=%q)", p.Chat, p.Responses, p.Anthropic)
			}
		})
	}
}

// When relistPlugins fails with an error (for example a cold-start host or RPC
// failure), KeepPluginsListed retries once after relistSoon instead of waiting
// an hour, and does not spin in a quick-relist loop while errors persist.
func TestRelistErrorRetriesSoonOnce(t *testing.T) {
	claudeHome(t)
	plugin.UseCached(nil)
	t.Cleanup(func() { plugin.UseCached(nil) })

	var calls atomic.Int32
	asked := make(chan int32, 8)
	oldList, oldFirst, oldEvery, oldSoon := relistPlugins, relistFirst, relistEvery, relistSoon
	relistPlugins = func(context.Context) ([]plugin.Provider, error) {
		n := calls.Add(1)
		asked <- n
		return nil, errors.New("proxy dns unavailable")
	}
	relistFirst, relistSoon, relistEvery = time.Millisecond, 15*time.Millisecond, time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
		relistPlugins, relistFirst, relistEvery, relistSoon = oldList, oldFirst, oldEvery, oldSoon
	})
	go func() {
		defer close(done)
		KeepPluginsListed(ctx)
	}()

	// First ask (after relistFirst)
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("initial relist did not run")
	}
	// Second ask (after relistSoon)
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("a failed relist was not retried soon")
	}
	// Persistent errors must not spin on relistSoon.
	select {
	case n := <-asked:
		t.Fatalf("persistent relist error spun into quick retry #%d", n)
	case <-time.After(120 * time.Millisecond):
	}
}
