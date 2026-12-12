package provider

// A model Copilot's /models offers an account that the account still can't
// call. A Copilot Student plan (#371, #256) is listed models it is answered
// 400 "The requested model is not supported." (code model_not_supported)
// for, policy "enabled" or not: of the seven its list had enabled, gpt-4.1
// alone was served. Neither its policy nor anything else in the list tells
// them apart, so Copilot's answer does: a model refused so is left out of
// the account's models for a while, an agent's pick of it too, and Auto,
// whose pick it was, picks another and the request is sent again.

import (
	"context"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/lazyre"
)

// copilotRefusedFor is how long a refused model stays left out: a plan
// changed (a Student account upgraded) is seen again within it.
const copilotRefusedFor = 6 * time.Hour

var (
	copilotRefusedMu sync.Mutex
	copilotRefusedAt = map[string]map[string]time.Time{} // by GitHub token: model → when refused
)

// copilotNotServed is how Copilot says the account may not call the model —
// not that it is asked on the wrong endpoint ("not accessible via the
// /chat/completions endpoint", unsupported_api_for_model), which the
// gateway takes to another of the model's endpoints.
var copilotNotServed = lazyre.New(`(?i)"model_not_supported"|requested model is not supported`)

// copilotSessionGone is Copilot saying the request's Copilot-Session-Token
// doesn't hold its model ("Requested model not available for session"),
// which it says once the session is read (copilotAPIHeaders).
var copilotSessionGone = lazyre.New(`(?i)not available for session`)

// copilotRefused notes a refusal of model for the account, and says whether
// the request is worth sending again: when Auto picked the model, as Auto
// then picks another.
func copilotRefused(ctx context.Context, app copilotApp, model string, status int, body []byte) bool {
	a, ok := ctx.Value(copilotAutoKey{}).(copilotAutoSession)
	if status == 400 && copilotSessionGone.Match(body) && ok && a.Model == model && a.Token != "" {
		// Auto's session isn't taken for its pick any more: it is let
		// go, and the request sent with one asked anew
		copilotAutoMu.Lock()
		if cur, held := copilotAutoSessions[app.Token]; held && cur.Token == a.Token {
			delete(copilotAutoSessions, app.Token)
		}
		copilotAutoMu.Unlock()
		return true
	}
	if status != 400 || !copilotNotServed.Match(body) {
		return false
	}
	// Auto's: the request the gateway resolved for it, or a model test
	// asking for "auto" itself
	auto := ok && a.Model == model || model == CopilotAuto
	if auto && (model == CopilotAuto || copilotRefuses(app.Token, model)) {
		// sent as the pick asked for in its stead (copilotAutoSign)
		copilotAutoMu.Lock()
		cur, ok := copilotAutoSessions[app.Token]
		copilotAutoMu.Unlock()
		if !ok {
			return false
		}
		model = cur.Model
	}
	if model == "" || model == CopilotAuto {
		return false
	}
	if auto {
		pickRefused(ctx, model, APIError(body, "400"))
	}
	copilotRefusedMu.Lock()
	if copilotRefusedAt[app.Token] == nil {
		copilotRefusedAt[app.Token] = map[string]time.Time{}
	}
	// wall time alone, the monotonic reading stripped: Go's monotonic
	// clock pauses while the machine sleeps, and a refusal kept against
	// it lasted a laptop's night long past copilotRefusedFor (#9852)
	copilotRefusedAt[app.Token][model] = time.Now().Round(0)
	copilotRefusedMu.Unlock()
	if !auto {
		return false
	}
	// Auto's session, or the model standing in for it, is asked anew
	copilotAutoMu.Lock()
	if cur, ok := copilotAutoSessions[app.Token]; ok && cur.Model == model {
		delete(copilotAutoSessions, app.Token)
	}
	copilotAutoMu.Unlock()
	return true
}

// copilotRefuses reports whether the account was refused model lately.
// at is wall time alone (copilotRefused), so Since reads the wall clock:
// the hours a sleep pauses the monotonic clock count against it too.
func copilotRefuses(token, model string) bool {
	copilotRefusedMu.Lock()
	defer copilotRefusedMu.Unlock()
	at, ok := copilotRefusedAt[token][model]
	return ok && time.Since(at) < copilotRefusedFor
}

// copilotRefusedForget lets go every refusal of the account, and says
// whether it had one. The user's own fetch of the models calls it (Fetch
// models again, Refresh, magpie sync): the list just fetched is what the
// account is served now, so a refusal of a while ago says nothing — a
// model the plan still lacks is noted again on the request Copilot
// refuses it in. A listing magpie begins itself (the hourly one,
// copilot_pool.go) is not the user's, and lets a Student plan's refusals
// stand across it (#371, #9852).
func copilotRefusedForget(token string) bool {
	copilotRefusedMu.Lock()
	defer copilotRefusedMu.Unlock()
	_, had := copilotRefusedAt[token]
	delete(copilotRefusedAt, token)
	return had
}

// copilotServed lets a refusal of model for the account go: the backend
// answered the model, so what the refusal named doesn't hold — a
// transient model_not_supported is seen right by the model's next
// success (#9852). Says whether it had one.
func copilotServed(token, model string) bool {
	copilotRefusedMu.Lock()
	defer copilotRefusedMu.Unlock()
	m := copilotRefusedAt[token]
	if m == nil {
		return false
	}
	_, had := m[model]
	delete(m, model)
	if len(m) == 0 {
		delete(copilotRefusedAt, token)
	}
	return had
}
