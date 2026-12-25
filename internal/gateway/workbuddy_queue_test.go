package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// #11492: the report has the message, not the numeric code. Only an
// account of WorkBuddy with this exact 429 should stop the request.
func TestWorkBuddyQueueScope(t *testing.T) {
	fresh(t)
	wb := provider.Provider{ID: "workbuddy", Name: "WorkBuddy", Account: &provider.Account{Agent: "workbuddy", User: "u1"}}
	c := candidate{p: wb, model: "fake-1", rest: "workbuddy#u1"}
	for _, said := range []string{
		`{"msg":"queue.waiting.title"}`,
		`{"error":{"message":"WorkBuddy: queue.waiting.title"}}`,
		`{"code":6020,"msg":"queue.waiting.\u0074itle"}`,
	} {
		if retryableOn(wb, 429, []byte(said)) {
			t.Errorf("WorkBuddy's shared queue is retried: %s", said)
		}
		if got := failureOf(c, 429, []byte(said)); got == failRate || got == failQuota {
			t.Errorf("queue counted against the account: %s", got)
		}
	}
	s := New()
	if r := s.restAfter(c, 429, nil, []byte("WorkBuddy: queue.waiting.title")); r.By != "off" {
		t.Errorf("strict account rested for the queue: %+v", r)
	}
	for _, said := range []string{
		`{"code":6020,"msg":"too many requests"}`,
		`{"error":{"message":"queue.waiting.title later"}}`,
		`{"error":{"message":"quota exceeded"},"request":{"message":"queue.waiting.title"}}`,
	} {
		if !retryableOn(wb, 429, []byte(said)) {
			t.Errorf("an ordinary 429 no longer retries: %s", said)
		}
	}
	b := []byte(`{"msg":"queue.waiting.title"}`)
	if !retryableOn(provider.Provider{ID: "workbuddy", Key: "fake"}, 429, b) || !retryableOn(wb, 503, b) {
		t.Error("the same words outside WorkBuddy's 429 also stopped the route")
	}
}

// A second account must not be asked about the first one's place in
// the same queue. Any extra request gets a sentinel 400 to stop the test.
func TestWorkBuddyQueueStopsHere(t *testing.T) {
	var asked atomic.Int32
	movedFake(t, "workbuddy", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		if asked.Add(1) > 1 {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"unexpected extra request"}}`)
			return
		}
		w.Header().Set("Retry-After", "23")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"msg":"queue.waiting.title"}`)
	}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.APIKey(ctx, "workbuddy", 0, nil, "k2", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetRouting("workbuddy", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	s := New()
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"workbuddy/fake-1","messages":[{"role":"user","content":"hi"}]}`))
	s.Handler().ServeHTTP(w, req)
	route := lastRoute(s)
	if n := asked.Load(); n != 1 || w.Code != 429 || w.Header().Get("Retry-After") != "23" || !strings.Contains(w.Body.String(), "queue.waiting.title") {
		t.Errorf("shared queue: %d requests, status %d, Retry-After %q: %s", n, w.Code, w.Header().Get("Retry-After"), w.Body.String())
	}
	if len(route.Order) != 2 {
		t.Fatalf("want a choice of two accounts, got %+v", route.Order)
	}
	if len(route.Tries) != 1 || route.Tries[0].Fail != failOther || route.Tries[0].Again != 0 || route.Tries[0].Rest != nil {
		t.Errorf("queue retried or rested: %+v", route.Tries)
	}
	if len(RestsUnder("workbuddy")) != 0 || len(LimitNoticesUnder("workbuddy")) != 0 {
		t.Error("the queue left an account rest or notice")
	}
}
