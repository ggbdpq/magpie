package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var codexSignInGoneRE = regexp.MustCompile(`(?i)sign-in has (expired|lapsed)|sign in again`)

func codexWorkspaceAuthBytes(email, savedWS, idWS, accessWS, plan, refresh string, exp, until time.Time) json.RawMessage {
	idAuth := map[string]any{"chatgpt_plan_type": plan, "chatgpt_user_id": "user-10037"}
	if idWS != "" {
		idAuth["chatgpt_account_id"] = idWS
	}
	if !until.IsZero() {
		idAuth["chatgpt_subscription_active_until"] = until.UTC().Format(time.RFC3339)
	}
	accessClaims := map[string]any{"exp": float64(exp.Unix())}
	if accessWS != "" {
		accessClaims["https://api.openai.com/auth"] = map[string]any{
			"chatgpt_account_id": accessWS, "chatgpt_plan_type": plan, "chatgpt_user_id": "user-10037",
		}
	}
	b, _ := json.MarshalIndent(map[string]any{
		"auth_mode": "chatgpt", "OPENAI_API_KEY": nil,
		"tokens": map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": email, "https://api.openai.com/auth": idAuth}),
			"access_token":  fakeJWT(accessClaims),
			"refresh_token": refresh,
			"account_id":    savedWS,
		},
		"last_refresh": time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	return b
}

func savedCodexRecord(t *testing.T, user string) savedLogin {
	t.Helper()
	for _, l := range readLogins() {
		if l.Agent == "codex" && l.User == user {
			return l
		}
	}
	t.Fatalf("saved codex login %q not found: %+v", user, readLogins())
	return savedLogin{}
}

func findListedCodex(t *testing.T, user string) Login {
	t.Helper()
	for _, l := range Logins("codex") {
		if l.User == user {
			return l
		}
	}
	t.Fatalf("listed codex login %q not found: %+v", user, Logins("codex"))
	return Login{}
}

// #10037 (dinghtQAQ): same email with two Team workspaces A and B. When an
// independent saved entry for B refreshes and OpenAI returns credentials
// claiming workspace A, magpie must refuse them without overwriting B's stored
// auth, mark B lapsed so the user knows to sign in again, and never serve or
// bill A's quota under B.
func TestCodexSavedRefreshWorkspaceMismatchRejected(t *testing.T) {
	home := signIn(t)
	t.Setenv("CODEX_HOME", "")
	resetLoginUsage(t)
	if err := ForgetLogin("codex", "me@example.com"); err != nil {
		t.Logf("forget: %v", err)
	}

	hour := time.Now().Add(time.Hour)
	expired := time.Now().Add(-time.Hour)
	authA := codexWorkspaceAuthBytes("team@example.com", "ws-team-a", "ws-team-a", "ws-team-a", "team", "r-team-a", hour, time.Time{})
	authB := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-b", "ws-team-b", "team", "r-team-b", expired, time.Time{})

	if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), authA, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeLogins(nameAlike([]savedLogin{
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", Auth: authA, Seen: time.Now().UTC().Truncate(time.Second)},
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", On: true, Auth: authB, Seen: time.Now().UTC().Truncate(time.Second)},
	})); err != nil {
		t.Fatal(err)
	}

	var userA, userB string
	for _, l := range Logins("codex") {
		switch _, ws := codexWho(savedCodexRecord(t, l.User).Auth); ws {
		case "ws-team-a":
			userA = l.User
		case "ws-team-b":
			userB = l.User
		}
	}
	if userA == "" || userB == "" || userA == userB {
		t.Fatalf("expected two distinct Team seats, got A=%q B=%q", userA, userB)
	}
	origB := savedCodexRecord(t, userB)

	var mu sync.Mutex
	var refreshed []string
	usageAsked := map[string]int{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token" {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			refreshed = append(refreshed, body["refresh_token"])
			mu.Unlock()
			// OpenAI returns workspace A's tokens for B's refresh request.
			json.NewEncoder(w).Encode(map[string]any{
				"access_token": fakeJWT(map[string]any{
					"exp": float64(time.Now().Add(time.Hour).Unix()),
					"https://api.openai.com/auth": map[string]any{
						"chatgpt_account_id": "ws-team-a", "chatgpt_plan_type": "team", "chatgpt_user_id": "user-10037",
					},
				}),
				"id_token": fakeJWT(map[string]any{
					"email": "team@example.com",
					"https://api.openai.com/auth": map[string]any{
						"chatgpt_account_id": "ws-team-a", "chatgpt_plan_type": "team", "chatgpt_user_id": "user-10037",
					},
				}),
				"refresh_token": "r-team-b-mismatched",
			})
			return
		}
		ws := codexTokenWorkspace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if h := r.Header.Get("chatgpt-account-id"); ws != "" && h != ws {
			t.Errorf("%s sent header workspace %q with token workspace %q", r.URL.Path, h, ws)
		}
		if r.URL.Path != "/backend-api/wham/usage" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		usageAsked[ws]++
		mu.Unlock()
		used := map[string]float64{"ws-team-a": 80, "ws-team-b": 15}[ws]
		json.NewEncoder(w).Encode(map[string]any{
			"plan_type": "team",
			"rate_limit": map[string]any{
				"secondary_window": map[string]any{"used_percent": used, "limit_window_seconds": 604800},
			},
		})
	}))
	defer fake.Close()
	oldTok, oldBase := codexTokenURL, CodexBase
	t.Cleanup(func() { codexTokenURL, CodexBase = oldTok, oldBase })
	codexTokenURL, CodexBase = fake.URL+"/oauth/token", fake.URL+"/backend-api/codex"
	ForgetAccounts()

	tok, acct, err := savedLoginToken(context.Background(), "codex", userB)
	if !errors.As(err, new(refreshRefused)) || tok != "" {
		t.Fatalf("savedLoginToken(B) = (%q, %q, %v); want empty token and refreshRefused", tok, acct, err)
	}
	if !codexSignInGoneRE.MatchString(err.Error()) {
		t.Errorf("error %q does not match SIGN_IN_GONE", err.Error())
	}
	afterB := savedCodexRecord(t, userB)
	if !bytes.Equal(afterB.Auth, origB.Auth) {
		t.Errorf("B's stored Auth was overwritten with mismatched refresh:\ngot:  %s\nwant: %s", afterB.Auth, origB.Auth)
	}
	if !afterB.Renewed.IsZero() {
		t.Errorf("B's Renewed was updated to %v on mismatched refresh", afterB.Renewed)
	}
	if afterB.Lapsed == "" || !codexSignInGoneRE.MatchString(afterB.Lapsed) {
		t.Errorf("B's Lapsed = %q, want SIGN_IN_GONE message", afterB.Lapsed)
	}

	u := LoginUsage(context.Background(), "codex")
	if u[userA].Error != "" || len(u[userA].Windows) == 0 || u[userA].Windows[0].Used != 80 {
		t.Errorf("A usage = %+v, want 80%%", u[userA])
	}
	if u[userB].Error == "" || !codexSignInGoneRE.MatchString(u[userB].Error) || len(u[userB].Windows) != 0 {
		t.Errorf("B usage = %+v, want SIGN_IN_GONE error and no windows", u[userB])
	}
	mu.Lock()
	gotRefreshes := len(refreshed)
	mu.Unlock()
	if gotRefreshes != 1 {
		t.Errorf("lapsed B sent %d refresh requests across savedLoginToken+LoginUsage, want 1", gotRefreshes)
	}

	// Re-signing in to B with valid B credentials clears the lapse and restores B.
	freshB, err := codexLogin(
		fakeJWT(map[string]any{"email": "team@example.com", "https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "ws-team-b", "chatgpt_plan_type": "team", "chatgpt_user_id": "user-10037",
		}}),
		fakeJWT(map[string]any{"exp": float64(hour.Unix()), "https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "ws-team-b", "chatgpt_plan_type": "team", "chatgpt_user_id": "user-10037",
		}}),
		"r-team-b-fresh", "ws-team-b",
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addLogin(freshB); err != nil {
		t.Fatal(err)
	}
	if l := findListedCodex(t, userB); l.Lapsed != "" {
		t.Errorf("after re-signing in to B, Lapsed = %q, want empty", l.Lapsed)
	}
	tok, acct, err = savedLoginToken(context.Background(), "codex", userB)
	if err != nil || acct != "ws-team-b" || codexTokenWorkspace(tok) != "ws-team-b" {
		t.Fatalf("after re-signing in to B, savedLoginToken = (%q, %q, %v)", codexTokenWorkspace(tok), acct, err)
	}
}

// #10037 (dinghtQAQ): an entry already on disk with saved account_id=B while
// its access_token and id_token claim chatgpt_account_id=A must be paused
// immediately without sending A's token as B or spending a refresh token.
func TestCodexSavedMismatchedEntryRejectedWithoutRefresh(t *testing.T) {
	for _, accessOnly := range []bool{false, true} {
		name := "saved"
		if accessOnly {
			name = "access_only"
		}
		t.Run(name, func(t *testing.T) {
			home := signIn(t)
			t.Setenv("CODEX_HOME", "")
			resetLoginUsage(t)
			if err := ForgetLogin("codex", "me@example.com"); err != nil {
				t.Logf("forget: %v", err)
			}

			hour := time.Now().Add(time.Hour)
			untilA := time.Now().Add(20 * 24 * time.Hour).UTC().Truncate(time.Second)
			authA := codexWorkspaceAuthBytes("team@example.com", "ws-team-a", "ws-team-a", "ws-team-a", "team", "r-team-a", hour, untilA)
			// Exact table from #10037: saved account_id=B, access & ID claims=A.
			authB := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-a", "ws-team-a", "team", "r-team-b", hour, untilA)

			if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), authA, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := writeLogins(nameAlike([]savedLogin{
				{Agent: "codex", User: "team@example.com · Team", Plan: "team", Auth: authA, Seen: time.Now().UTC().Truncate(time.Second)},
				{Agent: "codex", User: "team@example.com · Team", Plan: "team", On: true, AccessOnly: accessOnly, Auth: authB, Seen: time.Now().UTC().Truncate(time.Second)},
			})); err != nil {
				t.Fatal(err)
			}

			var userA, userB string
			for _, l := range Logins("codex") {
				switch _, ws := codexWho(savedCodexRecord(t, l.User).Auth); ws {
				case "ws-team-a":
					userA = l.User
				case "ws-team-b":
					userB = l.User
				}
			}
			if userA == "" || userB == "" || userA == userB {
				t.Fatalf("expected two distinct Team seats, got A=%q B=%q", userA, userB)
			}

			// Listed immediately as lapsed without borrowing A's plan Until.
			listedB := findListedCodex(t, userB)
			if listedB.Lapsed == "" || !codexSignInGoneRE.MatchString(listedB.Lapsed) {
				t.Errorf("Logins(B).Lapsed = %q, want SIGN_IN_GONE immediately", listedB.Lapsed)
			}
			if listedB.Until != nil {
				t.Errorf("Logins(B).Until = %v, want nil for mismatched entry", listedB.Until)
			}

			var mu sync.Mutex
			refreshes := 0
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/oauth/token" {
					mu.Lock()
					refreshes++
					mu.Unlock()
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				ws := codexTokenWorkspace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
				if h := r.Header.Get("chatgpt-account-id"); ws != "" && h != ws {
					t.Errorf("%s sent header workspace %q with token workspace %q", r.URL.Path, h, ws)
				}
				if r.URL.Path != "/backend-api/wham/usage" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{
					"plan_type": "team",
					"rate_limit": map[string]any{
						"secondary_window": map[string]any{"used_percent": 77, "limit_window_seconds": 604800},
					},
				})
			}))
			defer fake.Close()
			oldTok, oldBase := codexTokenURL, CodexBase
			t.Cleanup(func() { codexTokenURL, CodexBase = oldTok, oldBase })
			codexTokenURL, CodexBase = fake.URL+"/oauth/token", fake.URL+"/backend-api/codex"
			ForgetAccounts()

			origB := savedCodexRecord(t, userB)
			for _, force := range []bool{false, true} {
				tok, acct, err := renewSavedLogin(context.Background(), "codex", userB, force)
				if !errors.As(err, new(refreshRefused)) || tok != "" {
					t.Errorf("renewSavedLogin(B, force=%v) = (%q, %q, %v); want empty token and refreshRefused", force, tok, acct, err)
				}
			}
			mu.Lock()
			gotRefreshes := refreshes
			mu.Unlock()
			if gotRefreshes != 0 {
				t.Errorf("mismatched saved entry sent %d refresh requests, want 0", gotRefreshes)
			}
			afterB := savedCodexRecord(t, userB)
			if !bytes.Equal(afterB.Auth, origB.Auth) {
				t.Errorf("B's stored Auth changed")
			}
			if afterB.Lapsed == "" || !codexSignInGoneRE.MatchString(afterB.Lapsed) {
				t.Errorf("B's stored Lapsed = %q, want SIGN_IN_GONE", afterB.Lapsed)
			}

			u := LoginUsage(context.Background(), "codex")
			if u[userA].Error != "" || len(u[userA].Windows) == 0 || u[userA].Windows[0].Used != 77 {
				t.Errorf("A usage = %+v, want 77%%", u[userA])
			}
			if u[userB].Error == "" || !codexSignInGoneRE.MatchString(u[userB].Error) || len(u[userB].Windows) != 0 {
				t.Errorf("B usage = %+v, want SIGN_IN_GONE error and no windows", u[userB])
			}

			// SwitchLogin must not copy the mismatched entry into Codex's auth.json.
			codexBefore, _ := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
			if err := SwitchLogin("codex", userB); err == nil {
				t.Errorf("SwitchLogin(B) succeeded for a mismatched entry")
			}
			if codexAfter, _ := os.ReadFile(filepath.Join(home, ".codex", "auth.json")); !bytes.Equal(codexAfter, codexBefore) {
				t.Errorf("SwitchLogin(B) modified Codex's auth.json")
			}

			// ExportLogins must skip the mismatched entry rather than propagating it.
			expRes, err := ExportLogins("codex", ExportCLIProxy, []string{userB})
			if err == nil || len(expRes.Accounts) != 0 || len(expRes.Skipped) != 1 {
				t.Errorf("ExportLogins(B) = (%+v, %v), want skipped", expRes, err)
			}
		})
	}
}

// Positive & unknown-boundary cases: matching workspace tokens (including Codex
// app switches where id_token still names the original workspace) and tokens
// without a workspace claim must continue to work normally.
func TestCodexSavedWorkspaceValidAndUnknownAllowed(t *testing.T) {
	home := signIn(t)
	t.Setenv("CODEX_HOME", "")
	resetLoginUsage(t)
	if err := ForgetLogin("codex", "me@example.com"); err != nil {
		t.Logf("forget: %v", err)
	}

	hour := time.Now().Add(time.Hour)
	authA := codexWorkspaceAuthBytes("team@example.com", "ws-team-a", "ws-team-a", "ws-team-a", "team", "r-a", hour, time.Time{})
	// Switched workspace: saved account_id=B, access_token=B, legacy id_token=A.
	authSwitchedB := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-a", "ws-team-b", "team", "r-b", hour, time.Time{})
	// Personal account whose access token carries no workspace claim.
	authNoClaim := codexWorkspaceAuthBytes("solo@example.com", "ws-solo", "ws-solo", "", "plus", "r-solo", hour, time.Time{})

	if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), authA, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeLogins(nameAlike([]savedLogin{
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", Auth: authA, Seen: time.Now().UTC().Truncate(time.Second)},
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", On: true, Auth: authSwitchedB, Seen: time.Now().UTC().Truncate(time.Second)},
		{Agent: "codex", User: "solo@example.com", Plan: "plus", On: true, Auth: authNoClaim, Seen: time.Now().UTC().Truncate(time.Second)},
	})); err != nil {
		t.Fatal(err)
	}

	var userB string
	for _, l := range Logins("codex") {
		if _, ws := codexWho(savedCodexRecord(t, l.User).Auth); ws == "ws-team-b" {
			userB = l.User
		}
	}
	if userB == "" {
		t.Fatal("missing ws-team-b entry")
	}

	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["refresh_token"] {
		case "r-b":
			json.NewEncoder(w).Encode(map[string]any{
				"access_token": fakeJWT(map[string]any{
					"exp": float64(time.Now().Add(time.Hour).Unix()),
					"https://api.openai.com/auth": map[string]any{
						"chatgpt_account_id": "ws-team-b", "chatgpt_plan_type": "team",
					},
				}),
				"refresh_token": "r-b-2",
			})
		default:
			json.NewEncoder(w).Encode(map[string]any{
				"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())}),
				"refresh_token": body["refresh_token"] + "-2",
			})
		}
	}))
	defer fake.Close()
	oldTok := codexTokenURL
	t.Cleanup(func() { codexTokenURL = oldTok })
	codexTokenURL = fake.URL

	// Matching cached read and refresh for switched B.
	if l := findListedCodex(t, userB); l.Lapsed != "" {
		t.Fatalf("valid switched B was marked lapsed: %q", l.Lapsed)
	}
	if tok, acct, err := savedLoginToken(context.Background(), "codex", userB); err != nil || acct != "ws-team-b" || codexTokenWorkspace(tok) != "ws-team-b" {
		t.Fatalf("cached switched B = (%q, %q, %v)", codexTokenWorkspace(tok), acct, err)
	}
	if tok, acct, err := renewSavedLogin(context.Background(), "codex", userB, true); err != nil || acct != "ws-team-b" || codexTokenWorkspace(tok) != "ws-team-b" {
		t.Fatalf("refreshed switched B = (%q, %q, %v)", codexTokenWorkspace(tok), acct, err)
	}

	// Unknown access-token workspace claim must stay allowed on cached read and refresh.
	if l := findListedCodex(t, "solo@example.com"); l.Lapsed != "" {
		t.Fatalf("no-claim solo account was marked lapsed: %q", l.Lapsed)
	}
	if tok, acct, err := savedLoginToken(context.Background(), "codex", "solo@example.com"); err != nil || acct != "ws-solo" || tok == "" {
		t.Fatalf("cached solo = (%q, %q, %v)", tok, acct, err)
	}
	if tok, acct, err := renewSavedLogin(context.Background(), "codex", "solo@example.com", true); err != nil || acct != "ws-solo" || tok == "" {
		t.Fatalf("refreshed solo = (%q, %q, %v)", tok, acct, err)
	}
}

// Sibling path: Pi's auth.json must neither pull another workspace's access
// token back into magpie's saved record nor save/return another workspace's
// token when piRenew refreshes.
func TestCodexPiWorkspaceMismatchRejected(t *testing.T) {
	home := signIn(t)
	t.Setenv("CODEX_HOME", "")
	if err := ForgetLogin("codex", "me@example.com"); err != nil {
		t.Logf("forget: %v", err)
	}

	piPath := filepath.Join(home, ".pi", "agent", "auth.json")
	oldPi := PiAuthPath
	PiAuthPath = func() string { return piPath }
	t.Cleanup(func() { PiAuthPath = oldPi })
	if err := os.MkdirAll(filepath.Dir(piPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(piPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	hour := time.Now().Add(time.Hour)
	authA := codexWorkspaceAuthBytes("team@example.com", "ws-team-a", "ws-team-a", "ws-team-a", "team", "r-a", hour, time.Time{})
	authB := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-b", "ws-team-b", "team", "r-b", hour, time.Time{})
	if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), authA, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeLogins(nameAlike([]savedLogin{
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", Auth: authA, Seen: time.Now().UTC().Truncate(time.Second)},
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", On: true, Auth: authB, Seen: time.Now().UTC().Truncate(time.Second)},
	})); err != nil {
		t.Fatal(err)
	}
	var userB string
	for _, l := range Logins("codex") {
		if _, ws := codexWho(savedCodexRecord(t, l.User).Auth); ws == "ws-team-b" {
			userB = l.User
		}
	}
	if err := SetPiLogin(userB, true); err != nil {
		t.Fatal(err)
	}

	// Case 1: Pi's auth.json gets an access token for ws-team-a while keeping
	// the same refresh token and accountId=ws-team-b. piReadBack must not copy
	// ws-team-a's token into B's saved auth.
	expSoon := time.Now().Add(time.Hour)
	wrongAccess := fakeJWT(map[string]any{
		"exp": float64(expSoon.Unix()),
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "ws-team-a", "chatgpt_plan_type": "team", "chatgpt_user_id": "user-10037",
		},
	})
	m, err := readPiAuth(piPath)
	if err != nil {
		t.Fatal(err)
	}
	m[piProvider], _ = json.Marshal(map[string]any{
		"type": "oauth", "access": wrongAccess, "refresh": "r-b",
		"expires": expSoon.UnixMilli(), "accountId": "ws-team-b",
	})
	if err := writePiAuth(piPath, m); err != nil {
		t.Fatal(err)
	}
	rememberLogins(true)
	recB := savedCodexRecord(t, userB)
	var a codexAuth
	_ = json.Unmarshal(recB.Auth, &a)
	if codexTokenWorkspace(a.Tokens.AccessToken) != "ws-team-b" {
		t.Fatalf("piReadBack copied %q's access token into B", codexTokenWorkspace(a.Tokens.AccessToken))
	}
	if recB.Pi {
		t.Errorf("B stayed marked Pi after Pi switched to another workspace's token")
	}

	// Case 2: Re-enable Pi on valid B, then expire Pi's access token and have
	// OpenAI's refresh return ws-team-a's access token. piRenew must fail closed
	// without overwriting Pi's auth.json or magpie's saved record.
	if err := SetPiLogin(userB, true); err != nil {
		t.Fatal(err)
	}
	expNow := time.Now().Add(time.Minute)
	bAccessExpiring := fakeJWT(map[string]any{
		"exp": float64(expNow.Unix()),
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "ws-team-b", "chatgpt_plan_type": "team", "chatgpt_user_id": "user-10037",
		},
	})
	m, _ = readPiAuth(piPath)
	m[piProvider], _ = json.Marshal(map[string]any{
		"type": "oauth", "access": bAccessExpiring, "refresh": "r-b-pi",
		"expires": expNow.UnixMilli(), "accountId": "ws-team-b",
	})
	if err := writePiAuth(piPath, m); err != nil {
		t.Fatal(err)
	}
	piBefore, _ := os.ReadFile(piPath)
	magpieBefore := savedCodexRecord(t, userB).Auth

	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"access_token":  wrongAccess,
			"refresh_token": "r-b-pi-mismatched",
		})
	}))
	defer fake.Close()
	oldTok := codexTokenURL
	t.Cleanup(func() { codexTokenURL = oldTok })
	codexTokenURL = fake.URL

	tok, acct, err := savedLoginToken(context.Background(), "codex", userB)
	if !errors.As(err, new(refreshRefused)) || tok != "" {
		t.Fatalf("piRenew mismatched refresh = (%q, %q, %v); want empty token and refreshRefused", tok, acct, err)
	}
	if piAfter, _ := os.ReadFile(piPath); !bytes.Equal(piAfter, piBefore) {
		t.Errorf("Pi's auth.json was overwritten on mismatched refresh")
	}
	afterB := savedCodexRecord(t, userB)
	if !bytes.Equal(afterB.Auth, magpieBefore) {
		t.Errorf("magpie's saved B auth was overwritten on mismatched piRenew")
	}
	if afterB.Lapsed == "" || !codexSignInGoneRE.MatchString(afterB.Lapsed) {
		t.Errorf("after mismatched piRenew, B.Lapsed = %q, want SIGN_IN_GONE", afterB.Lapsed)
	}
}

// Sibling path: Codex's own auth.json (codexTokenRenewing / codexTokenAsKept)
// and rememberLogins/upsertLogin must not write or serve mismatched credentials
// or overwrite a healthy saved record with a mismatched live auth.json.
func TestCodexLiveStoreAndRememberWorkspaceMismatchRejected(t *testing.T) {
	home := signIn(t)
	t.Setenv("CODEX_HOME", "")
	if err := ForgetLogin("codex", "me@example.com"); err != nil {
		t.Logf("forget: %v", err)
	}

	dir := filepath.Join(home, ".codex")
	authPath := filepath.Join(dir, "auth.json")
	hour := time.Now().Add(time.Hour)
	expired := time.Now().Add(-time.Hour)

	// Part 1: codexTokenRenewing gets ws-team-a from refresh while auth.json is ws-team-b.
	liveExpiringB := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-b", "ws-team-b", "team", "r-live-b", expired, time.Time{})
	if err := os.WriteFile(authPath, liveExpiringB, 0o600); err != nil {
		t.Fatal(err)
	}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": fakeJWT(map[string]any{
				"exp": float64(hour.Unix()),
				"https://api.openai.com/auth": map[string]any{
					"chatgpt_account_id": "ws-team-a", "chatgpt_plan_type": "team",
				},
			}),
			"refresh_token": "r-live-b-mismatched",
		})
	}))
	defer fake.Close()
	oldTok := codexTokenURL
	t.Cleanup(func() { codexTokenURL = oldTok })
	codexTokenURL = fake.URL

	if tok, acct, err := codexToken(context.Background(), dir); !errors.As(err, new(refreshRefused)) || tok != "" {
		t.Fatalf("codexToken mismatched refresh = (%q, %q, %v); want empty token and refreshRefused", tok, acct, err)
	}
	if got, _ := os.ReadFile(authPath); !bytes.Equal(got, liveExpiringB) {
		t.Errorf("Codex auth.json was overwritten with mismatched refresh:\n%s", got)
	}

	// Part 2: auth.json on disk is already mismatched (account_id=B, access=A),
	// while logins.json holds a healthy B. codexTokenAsKept/codexToken must
	// refuse it, and rememberLogins must not overwrite healthy saved B.
	healthyB := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-b", "ws-team-b", "team", "r-good-b", hour, time.Time{})
	if err := writeLogins([]savedLogin{
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", Auth: healthyB, Seen: time.Now().UTC().Truncate(time.Second)},
	}); err != nil {
		t.Fatal(err)
	}
	mismatchedLive := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-a", "ws-team-a", "team", "r-bad-b", hour, time.Time{})
	if err := os.WriteFile(authPath, mismatchedLive, 0o600); err != nil {
		t.Fatal(err)
	}
	forgetCodexKeychain()

	if tok, acct, err := codexTokenAsKept(dir); !errors.As(err, new(refreshRefused)) || tok != "" {
		t.Errorf("codexTokenAsKept mismatched = (%q, %q, %v); want empty token and refreshRefused", tok, acct, err)
	}
	if tok, acct, err := codexToken(context.Background(), dir); !errors.As(err, new(refreshRefused)) || tok != "" {
		t.Errorf("codexToken mismatched = (%q, %q, %v); want empty token and refreshRefused", tok, acct, err)
	}

	rememberLogins(true)
	savedB := savedCodexRecord(t, "team@example.com · Team")
	var a codexAuth
	_ = json.Unmarshal(savedB.Auth, &a)
	if codexTokenWorkspace(a.Tokens.AccessToken) != "ws-team-b" || a.Tokens.RefreshToken != "r-good-b" {
		t.Errorf("rememberLogins overwrote healthy saved B with mismatched live auth: ws=%q rt=%q",
			codexTokenWorkspace(a.Tokens.AccessToken), a.Tokens.RefreshToken)
	}
}

// Sibling path: cross-device sign-in sync (ApplySignIns) and codexLogin must
// refuse mismatched workspace credentials rather than spreading or storing them.
func TestCodexSyncAndImportRejectWorkspaceMismatch(t *testing.T) {
	signIn(t)
	t.Setenv("CODEX_HOME", "")
	if err := ForgetLogin("codex", "me@example.com"); err != nil {
		t.Logf("forget: %v", err)
	}

	hour := time.Now().Add(time.Hour)
	oldTime := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	newTime := time.Now().UTC().Truncate(time.Second)

	healthyB := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-b", "ws-team-b", "team", "r-good-b", hour, time.Time{})
	var rawOld map[string]any
	_ = json.Unmarshal(healthyB, &rawOld)
	rawOld["last_refresh"] = oldTime.Format(time.RFC3339)
	healthyB, _ = json.MarshalIndent(rawOld, "", "  ")

	mismatchedB := codexWorkspaceAuthBytes("team@example.com", "ws-team-b", "ws-team-a", "ws-team-a", "team", "r-bad-b", hour, time.Time{})
	var rawNew map[string]any
	_ = json.Unmarshal(mismatchedB, &rawNew)
	rawNew["last_refresh"] = newTime.Format(time.RFC3339)
	mismatchedB, _ = json.MarshalIndent(rawNew, "", "  ")

	if err := writeLogins([]savedLogin{
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", On: true, Auth: healthyB, Seen: oldTime},
	}); err != nil {
		t.Fatal(err)
	}
	local, err := CollectSignIns()
	if err != nil {
		t.Fatal(err)
	}
	remote := &SignIns{Logins: []savedLogin{
		{Agent: "codex", User: "team@example.com · Team", Plan: "team", On: true, Auth: mismatchedB, Seen: newTime},
	}}
	_, plan, _ := MergeSignIns(local, remote, nil)
	res, err := ApplySignIns(plan)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 0 {
		t.Errorf("ApplySignIns updated local healthy B with remote mismatched B: %+v", res)
	}
	afterB := savedCodexRecord(t, "team@example.com · Team")
	var a codexAuth
	_ = json.Unmarshal(afterB.Auth, &a)
	if codexTokenWorkspace(a.Tokens.AccessToken) != "ws-team-b" || a.Tokens.RefreshToken != "r-good-b" {
		t.Errorf("local B after sync = ws %q rt %q, want ws-team-b / r-good-b",
			codexTokenWorkspace(a.Tokens.AccessToken), a.Tokens.RefreshToken)
	}

	// codexLogin must refuse constructing an entry whose access token names another workspace.
	idB := fakeJWT(map[string]any{"email": "team@example.com", "https://api.openai.com/auth": map[string]any{
		"chatgpt_account_id": "ws-team-b", "chatgpt_plan_type": "team",
	}})
	accA := fakeJWT(map[string]any{"exp": float64(hour.Unix()), "https://api.openai.com/auth": map[string]any{
		"chatgpt_account_id": "ws-team-a", "chatgpt_plan_type": "team",
	}})
	if _, err := codexLogin(idB, accA, "r-mismatch", "ws-team-b"); err == nil {
		t.Errorf("codexLogin accepted access_token for ws-team-a with workspace ws-team-b")
	}
}
