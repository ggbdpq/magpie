package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// #7996: the pool's reset, not a failure of this thread's summary.
// Keep the same server and thread through the compaction guard's limit.
func TestCodexCompactAgyQuota(t *testing.T) {
	for _, tc := range []struct {
		name, id, message string
		wait              time.Duration
	}{
		{"short", "agy-cli", "agy bridge: Antigravity quota reached: " + strings.Replace(agyQuotaNotice, "1h18m40s", "2m10s", 1), 130 * time.Second},
		{"long", "agy-cli", "agy bridge: Antigravity quota reached: " + agyQuotaNotice, time.Hour + 18*time.Minute + 40*time.Second},
		{"transient", "agy-cli", "temporarily rate limited, try again later", 0},
		{"pool rate", "agy-cli", "Antigravity rate limited (RESOURCE_EXHAUSTED, no reset given)", 0},
		{"ambiguous", "agy-cli", "Antigravity quota or rate limit reached: try again in 2m10s", 0},
		{"other", "other", "another bridge: Antigravity quota reached: " + strings.Replace(agyQuotaNotice, "1h18m40s", "2m10s", 1), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noRests()
			t.Cleanup(noRests)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			f := &fake{t: t, refuse: func([]byte) (int, string) {
				return http.StatusTooManyRequests, `{"error":{"type":"rate_limit_error","message":"` + tc.message + `"}}`
			}}
			up := httptest.NewServer(f)
			t.Cleanup(up.Close)
			p := provider.Provider{ID: tc.id, Name: tc.id, Key: "k", Models: []string{"gemini-4-hydrogen"}}
			p.Responses = up.URL + "/v1"
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			s := New()
			body := codexCompactOf(tc.id+"/gemini-4-hydrogen", "agy-thread")
			before := time.Now()
			for i := range compactFailsMost + 1 {
				rec := codexPostTo(s, body)
				if tc.wait == 0 && i == compactFailsMost {
					if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "failed 3 times in a row") {
						t.Fatalf("guard: HTTP %d %s", rec.Code, rec.Body)
					}
					return
				}
				if rec.Code != 429 {
					t.Fatalf("try %d: HTTP %d: %s", i+1, rec.Code, rec.Body)
				}
				var reply struct {
					Error struct {
						Type     string
						ResetsAt int64 `json:"resets_at"`
					}
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
					t.Fatal(err)
				}
				if tc.wait == 0 {
					if reply.Error.Type != "rate_limit_error" {
						t.Errorf("retyped transient refusal: %s", rec.Body)
					}
					continue
				}
				if rec.Header().Get("Retry-After") != "" || rec.Header().Get("Retry-After-Ms") != "" || rec.Header().Get("X-Should-Retry") != "false" {
					t.Errorf("try %d: retry headers %v", i+1, rec.Header())
				}
				if rec.Header().Get("X-Codex-Promo-Message") == "" || reply.Error.Type != "usage_limit_reached" || reply.Error.ResetsAt < before.Add(tc.wait-time.Second).Unix() || reply.Error.ResetsAt > time.Now().Add(tc.wait+time.Second).Unix() {
					t.Errorf("try %d: want usage_limit_reached with reset in %v: %s", i+1, tc.wait, rec.Body)
				}
			}
			if f.calls != 1 {
				t.Errorf("upstream calls = %d, want one", f.calls)
			}
		})
	}
}
