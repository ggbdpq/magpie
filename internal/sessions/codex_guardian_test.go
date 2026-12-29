package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two Guardian reviews in one session (#11786). B's paginated history
// starts with A's record and a nonzero token_count before its own task.
func TestCodexGuardianHistory(t *testing.T) {
	fixture := func(id string) []string {
		b, err := os.ReadFile(filepath.Join("testdata", "codex-guardian-"+id+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
	old, next := fixture("a"), fixture("b")
	a := Tokens{Input: 200, CacheRead: 800, Output: 10}
	both := Tokens{Input: 500, CacheRead: 1700, Output: 22}
	check := func(t *testing.T, lines []string, split int, prior []string, extra bool) {
		t.Helper()
		dir := filepath.Join(setupCalls(t).codex, "sessions", "2026", "09", "20")
		if prior != nil {
			writeLines(t, filepath.Join(dir, "rollout-2026-09-20T10-00-00-925286d7-bb43-415c-af07-abc264bff20a.jsonl"), prior...)
		}
		path := filepath.Join(dir, "rollout-2026-09-20T10-01-20-712f8be1-9435-4796-b73b-cf8778d14be3.jsonl")
		writeLines(t, path, lines[:split]...)
		if split < len(lines) {
			Calls(time.Time{})
			List(0)
			Reset()
			appendText(t, path, strings.Join(lines[split:], "\n")+"\n")
		}
		want, n := both, 2
		if extra {
			want.add(a)
			n++
		}
		for range 2 {
			calls := Calls(time.Time{})
			var spent, listed Tokens
			for _, c := range calls {
				spent.add(c.Tokens)
			}
			for _, s := range List(0) {
				listed.add(s.Tokens)
			}
			if len(calls) != n || spent != want || listed != want {
				t.Fatalf("%d calls, spent %+v, summary %+v; want %d calls %+v", len(calls), spent, listed, n, want)
			}
			Reset()
		}
	}
	for _, split := range []int{1, 2, 4, 5, 8, len(next)} {
		t.Run(fmt.Sprintf("split=%d", split), func(t *testing.T) { check(t, next, split, old, false) })
	}
	for _, kind := range []string{
		"missing", "malformed prior", "other response", "other turn", "outside history", "task started",
		"other source", "other total", "same thread", "other session", "no ordinal", "incomplete usage",
		"same usage later", "new response same counters", "delta only", "zero last", "fallback decode",
	} {
		t.Run(kind, func(t *testing.T) {
			lines := append([]string(nil), next...)
			prior := append([]string(nil), old...)
			extra := true
			switch kind {
			case "missing":
				prior = nil
				extra = false
			case "malformed prior":
				prior[3] = "{"
			case "other response":
				prior[3] = swap(prior[3], "resp_a", "resp_another")
			case "other turn":
				lines[3] = swap(lines[3], "48ac5e32", "00000000")
			case "outside history":
				lines[4] = swap(lines[4], `"ordinal":4`, `"ordinal":5`)
			case "task started":
				lines[2] = old[1]
			case "other source":
				lines[0] = swap(lines[0], "guardian_review", "regular")
			case "other total":
				lines[1] = swap(lines[1], `"input_tokens":4000`, `"input_tokens":4500`)
			case "same thread":
				lines[1] = swap(lines[1], "925286d7-bb43-415c-af07-abc264bff20a", "712f8be1-9435-4796-b73b-cf8778d14be3")
			case "other session":
				lines[1] = swap(lines[1], "9db8f7b0", "00000000")
			case "no ordinal":
				lines[4] = swap(lines[4], `,"ordinal":4`, "")
			case "incomplete usage":
				lines[1] = swap(lines[1], `"reasoning_output_tokens":0,`, "")
			case "same usage later":
				lines = append(lines, tokenCountLine(84, cxUse(6200, 4700, 0, 62, 0), cxUse(1000, 800, 0, 10, 0)))
			case "new response same counters":
				// The first call after task_started has its own response ID.
				own := swap(lines[7], "resp_b", "resp_c")
				own = swap(own, cxUse(1200, 900, 0, 12, 0), cxUse(1000, 800, 0, 10, 0))
				own = swap(own, cxUse(5200, 3900, 0, 52, 0), cxUse(4000, 3000, 0, 40, 0))
				lines = append(lines[:7:7], own, lines[4], lines[7], lines[8])
			case "delta only":
				lines = append(lines[:7], tokenCountLine(82, cxUse(5200, 3900, 0, 52, 0), "null"))
				extra = false
			case "zero last":
				lines[4] = swap(lines[4], cxUse(1000, 800, 0, 10, 0), cxUse(0, 0, 0, 0, 0))
				extra = false
			case "fallback decode":
				// Keep the type marker but put it beyond the 1 KiB fast path.
				lines[1] = swap(lines[1], `,"type"`, ","+strings.Repeat(" ", 1024)+`"type"`)
				lines[4] = swap(lines[4], `"total_token_usage":{`, `"total_token_usage": {`)
				extra = false
			}
			check(t, lines, len(lines), prior, extra)
		})
	}
}
