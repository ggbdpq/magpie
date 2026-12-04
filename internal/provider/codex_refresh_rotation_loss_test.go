package provider

// A refresh whose answer is slow past the wait it used to get (30 s) is
// still waited for, and the rotated tokens land in the store: OpenAI
// rotates the refresh token as it answers, and an answer dropped at the
// deadline left magpie holding the spent one, which the next refresh is
// refused for (refresh_token_reused) — the sign-in dead, with nothing in
// the log to tell the loss from a revocation (#8498). The consumed
// refresh token is never left as the live one.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexRefreshAnswerSlowPastThirtySecondsStillLands(t *testing.T) {
	home := signIn(t)
	// the sign-in's access token has run out, so the token is refreshed
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": "me@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct-1"}}),
			"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(-time.Hour).Unix())}),
			"refresh_token": "r-1",
			"account_id":    "acct-1",
		},
	})
	// the answer is late past the 30 s the refresh used to wait: OpenAI
	// has long rotated the refresh token by then
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(31 * time.Second)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())}),
			"refresh_token": "r-2",
			"id_token":      fakeJWT(map[string]any{"email": "me@example.com"}),
		})
	}))
	defer fake.Close()
	defer CodexTokenURLForTest(fake.URL)()

	tok, _, rerr := codexTokenRenewing(context.Background(), filepath.Join(home, ".codex"), "")
	b, err := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
	if err != nil {
		t.Fatalf("the refreshed sign-in could not be read back: %v", err)
	}
	var a codexAuth
	if json.Unmarshal(b, &a) != nil {
		t.Fatalf("the refreshed sign-in did not parse: %s", b)
	}
	if rerr != nil || a.Tokens.RefreshToken != "r-2" || tok != a.Tokens.AccessToken {
		t.Fatalf("the refresh's answer, slow past the 30 s it used to wait, was dropped: %v; the consumed refresh token r-1 was left as the live one (%q), the rotated r-2 never landed", rerr, a.Tokens.RefreshToken)
	}
}
