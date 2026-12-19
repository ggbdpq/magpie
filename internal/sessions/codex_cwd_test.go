package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Codex says no roots, so the MCP hub asks the folder of the thread a
// call names: its rollout's session_meta cwd, of the thread named and no
// other, nothing for one with no rollout.
func TestCodexThreadCwd(t *testing.T) {
	d := setupCalls(t)
	day := filepath.Join(d.codex, "sessions", "2026", "10", "30")
	const id = "019a1111-2222-7333-8444-555566667777"
	writeLines(t, filepath.Join(day, "rollout-2026-10-30T09-00-00-"+id+".jsonl"),
		`{"timestamp":"`+stamp(0)+`","type":"session_meta","payload":{"id":"`+id+`","cwd":"/work/proj"}}`)
	writeLines(t, filepath.Join(day, "rollout-2026-10-30T09-05-00-019a9999-2222-7333-8444-555566667777.jsonl"),
		`{"timestamp":"`+stamp(0)+`","type":"session_meta","payload":{"id":"019a9999-2222-7333-8444-555566667777","cwd":"/work/other"}}`)
	Reset()
	if got := CodexThreadCwd(id); got != "/work/proj" {
		t.Errorf("CodexThreadCwd = %q, want /work/proj", got)
	}
	for _, none := range []string{"", "019a0000-2222-7333-8444-555566667777"} {
		if got := CodexThreadCwd(none); got != "" {
			t.Errorf("CodexThreadCwd(%q) = %q, want none", none, got)
		}
	}
}

// Resuming a thread into another project appends settings, not a turn.
// The directory is current for the session, but not for calls made before
// the move. A page can still open with the original session_meta (#9828).
func TestCodexThreadSettings(t *testing.T) {
	for _, kind := range []string{"append", "paginated"} {
		t.Run(kind, func(t *testing.T) {
			d := setupCalls(t)
			const id = "019a1111-2222-7333-8444-555566667777"
			base := filepath.Join(d.codex, "sessions", "rollout-2026-09-20T10-00-00-"+id)
			path := base + ".jsonl"
			meta := `{"timestamp":"` + stamp(0) + `","type":"session_meta","payload":{"id":"` + id + `","cwd":"/work/it","history_mode":"paginated"}}`
			use := cxUse(100, 0, 0, 25, 0)
			lines := append([]string{meta}, cxTurnLines(1, "t1", "gpt-6-astra", "low")...)
			writeLines(t, path, append(lines, tokenCountLine(2, use, use), cxDoneLine(3, "t1", 1000, 50))...)
			if kind == "paginated" {
				pack(t, path, false)
				path = base + "_019a1111-2222-7333-8444-555566668888.jsonl"
				writeLines(t, path, meta)
			}
			before := codexOf(t, List(0))
			if before.Cwd != "/work/it" || !before.Last.Equal(callT0.Add(3*time.Second)) {
				t.Fatalf("before move: %q %v", before.Cwd, before.Last)
			}
			settings := `{"timestamp":"` + stamp(70) + `","ordinal":305,"type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"` + id + `","thread_settings":{"model":"gpt-6.1-sol","cwd":"/work/new"}}}`
			appendText(t, path, settings+"\n"+swap(settings, `"cwd":"/work/new"`, `"cwd":""`)+"\n")
			for _, phase := range []string{"grown", "reloaded"} {
				if phase == "reloaded" {
					Reset()
				}
				if got := CodexThreadCwd(id); got != "/work/new" {
					t.Errorf("%s: hub folder = %q, want /work/new", phase, got)
				}
				s := codexOf(t, List(0))
				if s.Cwd != "/work/new" || !s.Last.Equal(before.Last) || s.Tokens != before.Tokens {
					t.Errorf("%s: after move: %q %v %+v, want /work/new %v %+v", phase, s.Cwd, s.Last, s.Tokens, before.Last, before.Tokens)
				}
				stats := StatsAt(0, callT0.Add(time.Hour))
				if len(stats.Sessions) != 1 || stats.Sessions[0].Cwd != "/work/new" || stats.Sessions[0].Active != 3 || !stats.Sessions[0].Last.Equal(before.Last) {
					t.Errorf("%s: want three active seconds in /work/new ending at %v, got %+v", phase, before.Last, stats.Sessions)
				}
				if len(stats.Days) != 1 || len(stats.Days[0].Usage) != 1 || stats.Days[0].Usage[0].Cwd != "/work/new" {
					t.Errorf("%s: want usage in /work/new, got %+v", phase, stats.Days)
				}
			}
			// A new turn without its own cwd inherits the move. An explicit
			// turn directory still wins for that turn.
			next := cxTurnLines(80, "t2", "gpt-6.1-sol", "low")
			next[1] = swap(next[1], `"cwd":"/work/it",`, "")
			next = append(next, tokenCountLine(81, cxUse(200, 0, 0, 50, 0), use))
			next = append(next, cxTurnLines(90, "t3", "gpt-6-astra", "low")...)
			next = append(next, tokenCountLine(91, cxUse(300, 0, 0, 75, 0), use))
			appendText(t, path, strings.Join(next, "\n")+"\n")
			if s := codexOf(t, List(0)); s.Cwd != "/work/it" || !s.Last.Equal(callT0.Add(91*time.Second)) {
				t.Errorf("after real turns: %q %v", s.Cwd, s.Last)
			}
			if got := CodexThreadCwd(id); got != "/work/it" {
				t.Errorf("root after real turn: %q", got)
			}
			if c := Calls(time.Time{}); len(c) != 3 || c[0].Cwd != "/work/it" || c[1].Cwd != "/work/new" || c[2].Cwd != "/work/it" {
				t.Errorf("want call folders /work/it, /work/new, /work/it: %+v", c)
			}
		})
	}
}

func TestCodexThreadSettingsDoNotTakeListSlot(t *testing.T) {
	d := setupCalls(t)
	dir := filepath.Join(d.codex, "sessions")
	for _, id := range []string{"old", "active"} {
		path := filepath.Join(dir, "rollout-2026-09-20T10-00-00-"+id+".jsonl")
		lines := []string{`{"timestamp":"` + stamp(0) + `","type":"session_meta","payload":{"id":"` + id + `","cwd":"/old"}}`, `{"timestamp":"` + stamp(1) + `","type":"event_msg","payload":{"type":"user_message","message":"hello"}}`}
		mtime := callT0.Add(20 * time.Second)
		if id == "old" {
			lines = append(lines, `{"timestamp":"`+stamp(90)+`","type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"model":"gpt-6-astra"}}}`)
			mtime = callT0.Add(90 * time.Second)
		} else {
			lines = append(lines, cxDoneLine(20, "t", 100, 10))
		}
		writeLines(t, path, lines...)
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	if s := codexOf(t, List(1)); s.ID != "active" {
		t.Errorf("List(1) = %s, want active", s.ID)
	}
}

// A second move needn't wait for a turn. The response revising a call of
// the completed turn keeps that turn's folder even when it arrives late.
func TestCodexThreadSettingsLateRecord(t *testing.T) {
	d := setupCalls(t)
	use := cxUse(100, 0, 0, 25, 0)
	lines := append([]string{`{"timestamp":"` + stamp(0) + `","type":"session_meta","payload":{"id":"here","cwd":"/work/it"}}`}, cxTurnLines(1, "t1", "gpt-6-astra", "low")...)
	move := `{"timestamp":"` + stamp(8) + `","type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"here","thread_settings":{"cwd":"/new"}}}`
	lines = append(lines, tokenCountLine(2, use, use), cxDoneLine(5, "t1", 1000, 50),
		move, swap(move, "/new", "/latest"), swap(move, "here", "parent"),
		cxRecordLine(2, "late", use, use), cxRecordLine(4, "another", cxUse(200, 0, 0, 50, 0), use))
	path := codexIdentityRollout(t, d.codex, "here", lines...)
	z := pack(t, path, false)
	if got := CodexThreadCwd("here"); got != "/latest" {
		t.Errorf("packed thread folder = %q, want /latest", got)
	}
	if got := Calls(time.Time{}); len(got) != 2 || got[0].Cwd != "/work/it" || got[1].Cwd != "/work/it" || got[1].ResponseID != "late" {
		t.Errorf("late response moved the earlier call: %+v", got)
	}
	// A bad replacement must not return a previous cached root.
	if err := os.WriteFile(z, []byte("not a frame"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := CodexThreadCwd("here"); got != "" {
		t.Errorf("unreadable rollout gave root %q", got)
	}
}

func TestCodexThreadSettingsNeedConsent(t *testing.T) {
	d := consentHome(t)
	codexIdentityRollout(t, d.codex, "private", `{"timestamp":"`+stamp(0)+`","type":"session_meta","payload":{"id":"private","cwd":"/private"}}`)
	if got := CodexThreadCwd("private"); got != "" {
		t.Errorf("root without consent: %q", got)
	}
}

func TestCodexThreadSettingsHubChecksIdentityAndWholeRead(t *testing.T) {
	d := setupCalls(t)
	const id = "here"
	header := `{"timestamp":"` + stamp(0) + `","type":"session_meta","payload":{"id":"here","cwd":"/start"}}`
	move := `{"timestamp":"` + stamp(8) + `","type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"here","thread_settings":{"cwd":"/other"}}}`
	path := codexIdentityRollout(t, d.codex, id, header, swap(move, "here", "not-here"), swap(move, "event_msg", "response_item"))
	if got := CodexThreadCwd(id); got != "/start" {
		t.Errorf("another thread or item changed the root to %q", got)
	}
	appendText(t, path, move)
	if got := CodexThreadCwd(id); got != "" {
		t.Errorf("unfinished rollout gave root %q", got)
	}
	appendText(t, path, "\n")
	if got := CodexThreadCwd(id); got != "/other" {
		t.Errorf("complete move gave root %q", got)
	}
	writeLines(t, path, swap(header, "here", "other"), move)
	if got := CodexThreadCwd(id); got != "" {
		t.Errorf("wrong header gave root %q", got)
	}
}
