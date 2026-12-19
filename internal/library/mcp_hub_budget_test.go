package library

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
)

// One backend wedged inside magpie — its backend lock never given back —
// held the hub's tools/list past every budget: theHub.Tools waited on its
// WaitGroup without a look at the caller's deadline, so tools/list never
// returned at all and, hubMCPCall listing before it routes, every tools/call
// on the hub hung with it; Codex's MCP startup (50s) failed, and restarting
// magpie was the only way out (#10430). The caller's deadline is the limit:
// what the healthy servers listed by then is the answer, the wedged one's
// goroutine left to its own end.
func TestHubToolsReturnsWithinTheBudget(t *testing.T) {
	hubSandbox(t)
	var seen http.Header
	srv := httptest.NewServer(mcpHandler(t, false, &seen))
	t.Cleanup(srv.Close)
	ok(t)(SaveServer("", Server{Name: "healthy", Transport: "http", URL: srv.URL, Agents: []string{"codex"}}))
	ok(t)(SaveServer("", Server{Name: "wedged", Transport: "http", URL: "https://example.invalid/mcp", Agents: []string{"codex"}}))
	ok(t)(SetMCPHub(true))

	// a session that has been up a while: the healthy server's list is in
	// hand (the hub lists again for every ask), the wedged one wedged
	// some time in between
	warm := theHub{}.Tools(context.Background(), "codex")
	if len(warm) == 0 {
		t.Fatal("the warm-up listed nothing: the healthy server's mock isn't answering")
	}

	// the wedged state: its backend lock held for good, as a backend
	// wedged inside the process leaves behind
	b := backendOf(&Server{Name: "wedged", Transport: "http", URL: "https://example.invalid/mcp", Agents: []string{"codex"}})
	b.mu.Lock()
	t.Cleanup(b.mu.Unlock)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	done := make(chan []gateway.HubTool, 1)
	go func() {
		done <- theHub{}.Tools(ctx, "codex")
	}()
	select {
	case got := <-done:
		if len(got) == 0 {
			t.Fatal("the hub listed nothing within the budget: the healthy server's tools were given up too")
		}
		for _, tool := range got {
			if tool.Server != "healthy" {
				t.Fatalf("the wedged server's tools came back: %v", hubNames(got))
			}
		}
		if len(got) == 0 || got[0].Server != "healthy" {
			t.Fatalf("the healthy server's tools are not in %v", hubNames(got))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tools/list never returned past the caller's budget (500ms): still waiting after 5s")
	}
}
