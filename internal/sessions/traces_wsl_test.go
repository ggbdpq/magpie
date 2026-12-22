package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// #4038: the trace follower listed host stores only, so a session magpie
// served in a WSL distro had no trace to group its Langfuse spans under,
// though Sessions and Usage read the distro's stores. The distro's stores
// are discovered as this computer's are, each file once, an omp subagent's
// artifacts no more than the host roots trace them, a stopped distro's
// files not at all (opening one would start it), and nothing when no agent
// is allowed.
func TestTraceDiscoveryIncludesWSLDistroStores(t *testing.T) {
	home, running := wslDistro(t)
	up := true
	WSLRunning = func(d string) bool { return d == "Ubuntu" && up }
	t.Cleanup(func() { WSLRunning = nil })

	// this computer's own omp session, the same structure as the distro's
	own, _ := os.UserHomeDir()
	ownOmp := filepath.Join(own, ".omp", "agent", "sessions", "--own-omp--", "2026-09-28T08-00-00-000Z_ownfile.jsonl")
	os.MkdirAll(filepath.Dir(ownOmp), 0o700)
	if err := os.WriteFile(ownOmp, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	paths := func() []string {
		t.Helper()
		var out []string
		for _, f := range traceLineFiles() {
			out = append(out, f.path)
		}
		return out
	}
	count := func(ss []string, s string) int {
		n := 0
		for _, p := range ss {
			if p == s {
				n++
			}
		}
		return n
	}
	got := paths()
	if !slices.Contains(got, ownOmp) {
		t.Fatal("the host root's own omp session isn't discovered")
	}
	distro := map[string]string{
		"claude": filepath.Join(home, ".claude", "projects", "-work-app", "11111111-2222-3333-4444-555555555555.jsonl"),
		"codex":  filepath.Join(home, ".codex", "sessions", "2026", "09", "20", "rollout-2026-09-20T15-48-28-01a0bdc9-b5fd-7e63-9658-68bc8dce5ecd.jsonl"),
		"pi":     filepath.Join(home, ".pi", "agent", "sessions", "--work-pi--", "2026-09-24T08-00-00-000Z_0199aaaa-1111-7222-8333-444455556666.jsonl"),
		"omp":    filepath.Join(home, ".omp", "agent", "sessions", "--work-omp--", "2026-09-28T08-00-00-000Z_019a0000-0000-7000-8000-00000000000a.jsonl"),
	}
	for agent, path := range distro {
		if n := count(got, path); n != 1 {
			t.Errorf("the distro's %s store listed %d times", agent, n)
		}
	}
	// Claude Code's child transcripts are discovered beside their parent's,
	// as this computer's are
	if !slices.Contains(got, filepath.Join(home, ".claude", "projects", "-work-app", "11111111-2222-3333-4444-555555555555", "subagents", "agent-a1.jsonl")) {
		t.Error("the distro's Claude child transcript isn't discovered")
	}
	// an omp subagent's artifacts are the host roots' to trace, not the
	// distro's listing's
	for _, artifact := range []string{
		filepath.Join(home, ".omp", "agent", "sessions", "--work-omp--", "2026-09-28T08-00-00-000Z_019a0000-0000-7000-8000-00000000000a", "0-Explore.jsonl"),
		filepath.Join(home, ".omp", "agent", "sessions", "--work-omp--", "2026-09-28T08-00-00-000Z_019a0000-0000-7000-8000-00000000000a", "__advisor.jsonl"),
	} {
		if slices.Contains(got, artifact) {
			t.Errorf("an omp subagent's artifact discovered: %s", artifact)
		}
	}

	// a stopped distro's files are not listed: opening one would start it
	// (up=false is what wslFilesAs sees at once; *running only reaches the
	// next listing, which the 30s cache will not recompute here)
	up = false
	*running = false
	got = paths()
	if !slices.Contains(got, ownOmp) {
		t.Fatal("the host root went with the distro")
	}
	for agent, path := range distro {
		if slices.Contains(got, path) {
			t.Errorf("a stopped distro's %s store listed", agent)
		}
	}

	// no agent allowed, nothing listed
	readsAllInTests = false
	forgetSettled()
	t.Cleanup(func() { readsAllInTests = true; forgetSettled(); Reset() })
	if f := traceLineFiles(); len(f) != 0 {
		t.Fatalf("nothing allowed, yet %d files listed", len(f))
	}
}

// The follower reads a distro's session as it reads this computer's: the
// interaction's spans carry the log header's session, one trace per
// session, and none of the two shares a trace.
func TestTraceReaderPollsWSLDistroSession(t *testing.T) {
	home, _ := wslDistro(t)
	own, _ := os.UserHomeDir()
	now := time.Now().UTC()
	writeOmpLog(t, filepath.Join(own, ".omp", "agent", "sessions", "--own-omp--", "2026-12-22T00-00-00-000Z_ownfile.jsonl"), "ownsession", now)
	writeOmpLog(t, filepath.Join(home, ".omp", "agent", "sessions", "--wsl-omp--", "2026-12-22T00-00-00-000Z_wslfile.jsonl"), "wslsession", now)

	r := NewTraceReader(now.Add(-time.Second))
	spans := r.Poll(false)
	bySession := map[string][]TraceSpan{}
	for _, s := range spans {
		bySession[s.Session] = append(bySession[s.Session], s)
	}
	if len(bySession) != 2 {
		t.Fatalf("two sessions polled, got %+v", bySession)
	}
	root := map[string]TraceSpan{}
	for _, id := range []string{"ownsession", "wslsession"} {
		sp := bySession[id]
		if len(sp) != 3 {
			t.Fatalf("%s: %+v", id, sp)
		}
		start, model, final := sp[0], sp[1], sp[2]
		if !start.Pending || start.Kind != "span" || start.Turn != "u1" {
			t.Fatalf("%s start root: %+v", id, start)
		}
		if model.Kind != "generation" || model.Parent != start.ID || model.Model != "claude-opus-5-5" || model.Tokens.Input != 10 || model.Tokens.Output != 5 {
			t.Fatalf("%s generation: %+v", id, model)
		}
		if final.Pending || final.ID != start.ID || final.End.IsZero() || final.Input != "" {
			t.Fatalf("%s final root: %+v", id, final)
		}
		root[id] = start
	}
	if root["ownsession"].ID == root["wslsession"].ID {
		t.Fatal("the two sessions share a trace")
	}
	if spans := r.Poll(false); len(spans) != 0 {
		t.Fatalf("repolled: %+v", spans)
	}
}

// writeOmpLog writes an omp session's log of the shape the reporter's
// omp 18.12.6 keeps: a header, a user message, the model's reply and its
// timing-final entry.
func writeOmpLog(t *testing.T, path, id string, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	lines := []map[string]any{
		{"type": "session", "version": 3, "id": id, "timestamp": at, "cwd": "/work/omp"},
		{"type": "message", "id": "u1", "parentId": nil, "timestamp": at,
			"message": map[string]any{"role": "user", "content": "hello", "timestamp": at.UnixMilli()}},
		{"type": "message", "id": "a1", "parentId": "u1", "timestamp": at.Add(time.Second),
			"message": map[string]any{"role": "assistant", "content": "ok", "provider": "anthropic", "model": "claude-opus-5-5",
				"usage":      map[string]int{"input": 10, "output": 5, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 15},
				"stopReason": "stop", "timestamp": at.Add(time.Second).UnixMilli()}},
		{"type": "custom", "id": "t1", "parentId": "a1", "timestamp": at.Add(2 * time.Second), "customType": "timing-final",
			"data": map[string]any{"endAt": at.Add(2 * time.Second).UnixMilli(), "totalMs": 2000}},
	}
	var b []byte
	for _, l := range lines {
		j, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		b = append(append(b, j...), '\n')
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
