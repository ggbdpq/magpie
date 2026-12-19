package gateway

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// zalan159 (#10713): a reply called the client's read by its bare name. The
// model knows the tool from the caller's prompt and history, which name it
// by the caller's names, and wrote tool_use without the run's prefix:
// Claude Code's built-ins are off (--tools ""), so it answered "No such
// tool available: read" itself, and the model took that for a fact — the
// client was told no call, its tools silently gone, the turn ended in
// words. The reply's words since the bare call are held back, and once the
// turn's result is in, the run is told the tool's run name, which it calls,
// and the client is handed the call of its own read.
func TestClaudeBareToolCallReachesTheClient(t *testing.T) {
	h := newPrefixHarness(t)
	if err := os.WriteFile(filepath.Join(h.logs, "bare"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, body := h.ask(`"tools":`+prefixTools+`,`, `[`+rmsg("user", "read it. CALLTOOL")+`]`)
	id := regexp.MustCompile(`toolu_B\d+_\d+`).FindString(body)
	if id == "" || !strings.Contains(body, `"tool_use"`) || !strings.Contains(body, `"name":"read"`) {
		t.Fatalf("the reply called the client's read by its bare name and the client was told no call of it: %.800s", body)
	}
	if strings.Contains(body, "the read tool is not available") {
		t.Errorf("the client was told the bare call's rejection: %.800s", body)
	}
	// the client runs the tool it was handed, and the run takes its result
	call := `{"role":"assistant","content":[{"type":"tool_use","id":"` + id + `","name":"read","input":{}}]}`
	result := `{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + id + `","content":"package main"}]}`
	answer, _ := h.ask(`"tools":`+prefixTools+`,`, `[`+rmsg("user", "read it. CALLTOOL")+","+call+","+result+`]`)
	if !strings.HasSuffix(answer, " call answered") {
		t.Fatalf("the run didn't take the result of the call it made: %q", answer)
	}
}

// bareCallsAsk names each bare-called tool as its run has it, once each.
func TestClaudeBareCallsAskNamesTheRunsTools(t *testing.T) {
	ask := bareCallsAsk([]string{"run_job"})
	if !strings.Contains(ask, "run_job as mcp__tools__run_job") || !strings.Contains(ask, "Make the calls now.") {
		t.Errorf("the ask of one bare call: %q", ask)
	}
	ask = bareCallsAsk([]string{"run_job", "read"})
	if !strings.Contains(ask, "run_job as mcp__tools__run_job and read as mcp__tools__read") {
		t.Errorf("the ask of two bare calls: %q", ask)
	}
}
