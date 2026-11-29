package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// #8146: the providers.yaml magpie writes for Raycast said
// abilities.temperature.supported: true for copilot/auto. Copilot's Auto
// picks its model per request, and one it picks (gpt-6-luna) refuses
// temperature, Copilot turning the whole request away with 400
// "Unsupported parameter: 'temperature' is not supported with this
// model." The Auto entry promises no ability Raycast may send for, while
// a Copilot model the user picks by hand keeps the answer the catalog
// gives.
func TestRaycastAutoSaysNoTemperature(t *testing.T) {
	home := syncHome(t)
	provider.ForgetCopilotForTest()

	var mu sync.Mutex
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			mu.Lock()
			defer mu.Unlock()
			io.WriteString(w, `{"data":[
			  {"id":"gpt-6-luna","name":"GPT-6 Luna","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/chat/completions"],"capabilities":{"type":"chat"}}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			json.NewEncoder(w).Encode(map[string]any{"token": "sess", "expires_at": time.Now().Add(time.Hour).Unix(), "endpoints": map[string]string{"api": api.URL}})
			return
		}
		io.WriteString(w, `{"copilot_plan":"individual","access_type_sku":"free_educational_quota"}`)
	}))
	defer gh.Close()
	oldTok, oldUser := provider.CopilotTokenURL, provider.CopilotUserURL
	provider.CopilotTokenURL, provider.CopilotUserURL = gh.URL+"/token", gh.URL+"/user"
	defer func() { provider.CopilotTokenURL, provider.CopilotUserURL = oldTok, oldUser }()

	cfg := os.Getenv("XDG_CONFIG_HOME")
	os.MkdirAll(filepath.Join(cfg, "github-copilot"), 0o755)
	os.WriteFile(filepath.Join(cfg, "github-copilot", "apps.json"),
		[]byte(`{"github.com:Iv1.x":{"user":"student","oauth_token":"gho_student8146"}}`), 0o600)
	// the list the account serves, Copilot's own fetched
	if ls := provider.RefreshLists(context.Background()); !slices.ContainsFunc(ls, func(l provider.Listed) bool { return l.ID == "copilot" }) {
		t.Fatalf("Copilot's list wasn't fetched: %+v", ls)
	}

	a := raycast(home)
	f := a.Field("provider")
	if err := f.Set(magpieID); err != nil {
		t.Fatal(err)
	}

	got := raycastRead(t, a.Path)
	m := raycastOf(got, magpieID)
	if m == nil {
		t.Fatalf("magpie's entry is gone:\n%s", readFile(a.Path))
	}
	var auto, picked bool
	for _, x := range m.Models {
		ab, ok := x.Abilities["temperature"]
		if !ok || ab.Supported == nil {
			continue
		}
		switch x.ID {
		case "copilot/auto":
			auto = true
			if *ab.Supported {
				t.Fatalf("copilot/auto says temperature supported: %v in\n%s\nCopilot's Auto picks its model per request and one it picks (gpt-6-luna) refuses temperature, Copilot answering 400 \"Unsupported parameter: 'temperature' is not supported with this model.\"",
					*ab.Supported, readFile(a.Path))
			}
		case "copilot/gpt-6-luna":
			picked = true
			if !*ab.Supported {
				t.Fatalf("copilot/gpt-6-luna, picked by hand, says temperature supported: %v in\n%s\na model the user picks by hand keeps the answer the catalog gives",
					*ab.Supported, readFile(a.Path))
			}
		}
	}
	if !auto {
		t.Fatalf("copilot/auto is not listed:\n%s", readFile(a.Path))
	}
	if !picked {
		t.Fatalf("copilot/gpt-6-luna is not listed:\n%s", readFile(a.Path))
	}
}
