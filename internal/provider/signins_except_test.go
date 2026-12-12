package provider

import (
	"encoding/json"
	"testing"
)

// A subscription left out of sync is left out under each of its ids: its
// own accounts, its plugin's sign-ins (claude-plugin) and its Codex
// record; With puts what Except took back, without writing over s's own.
func TestSignInsExcept(t *testing.T) {
	s := &SignIns{
		Logins: []savedLogin{{Agent: "claude", User: "c@x.com"}, {Agent: "gemini", User: "g@x.com"}},
		Plugins: map[string]json.RawMessage{
			"claude-plugin#c@x.com": json.RawMessage(`1`),
			"kiro":                  json.RawMessage(`2`),
			"zed":                   json.RawMessage(`3`),
		},
		Codex: "codex|me@x.com|org",
	}
	if k, h := s.Except(nil); k != s || h != nil {
		t.Fatal("nothing left out isn't s as it is")
	}
	if k, h := s.Except([]string{" "}); k != s || h != nil {
		t.Fatal("a blank id left something out")
	}
	for _, ids := range [][]string{{"claude", "kiro-plugin", "codex"}, {"claude-plugin", "kiro", "codex"}} {
		kept, held := s.Except(ids)
		if len(kept.Logins) != 1 || kept.Logins[0].Agent != "gemini" || kept.Codex != "" || len(kept.Plugins) != 1 || kept.Plugins["zed"] == nil {
			t.Fatalf("%v kept %+v", ids, kept)
		}
		if len(held.Logins) != 1 || held.Logins[0].Agent != "claude" || held.Codex != s.Codex || len(held.Plugins) != 2 || held.Plugins["kiro"] == nil || held.Plugins["claude-plugin#c@x.com"] == nil {
			t.Fatalf("%v held %+v", ids, held)
		}
		back := kept.With(held)
		if len(back.Logins) != 2 || len(back.Plugins) != 3 || back.Codex != s.Codex {
			t.Fatalf("%v put back %+v", ids, back)
		}
	}
	if _, h := s.Except([]string{"grok"}); h != nil {
		t.Fatalf("a subscription with no sign-ins here held %+v", h)
	}
	// s's own plugin sign-in and Codex record stay over held's
	mine := &SignIns{Plugins: map[string]json.RawMessage{"kiro": json.RawMessage(`9`)}, Codex: "codex|b@x.com|o"}
	out := mine.With(&SignIns{Plugins: map[string]json.RawMessage{"kiro": json.RawMessage(`2`)}, Codex: "codex|a@x.com|o"})
	if string(out.Plugins["kiro"]) != "9" || out.Codex != mine.Codex {
		t.Fatalf("held wrote over s's own: %+v", out)
	}
	if string(mine.Plugins["kiro"]) != "9" || len(mine.Plugins) != 1 {
		t.Fatal("With changed s")
	}
}

// The stay and local lists split by subscription like the sign-ins they
// name: an entry naming a held-out provider goes to held, the rest stay
// with what was kept, and With puts back what s lacks (#9862). A snapshot
// split this way keeps saying which providers are signed in where;
// Moved, an export's move keyed by its plugin-auth.json key, rides the
// same way by its key's provider.
func TestSignInsExceptStayLocalMoved(t *testing.T) {
	s := &SignIns{
		Logins: []savedLogin{{Agent: "claude", User: "c@x.com"}},
		Plugins: map[string]json.RawMessage{
			"kiro": json.RawMessage(`2`),
		},
		Stay:  map[string]string{"minimax-code": "MiniMax Code", "claude-plugin": "Claude"},
		Local: map[string]string{"codearts": "CodeArts"},
		Moved: map[string]json.RawMessage{"zed": json.RawMessage(`3`), "claude-plugin#c@x.com": json.RawMessage(`4`)},
	}
	kept, held := s.Except([]string{"claude"})
	if kept.Stay["minimax-code"] != "MiniMax Code" || kept.Local["codearts"] != "CodeArts" || kept.Moved["zed"] == nil {
		t.Fatalf("the lists naming no held-out provider were taken from what was kept (#9862): stay=%v local=%v moved=%v", kept.Stay, kept.Local, kept.Moved)
	}
	if held.Stay["claude-plugin"] != "Claude" || held.Moved["claude-plugin#c@x.com"] == nil {
		t.Fatalf("held lost the lists naming its own sign-ins (#9862): stay=%v moved=%v", held.Stay, held.Moved)
	}
	if held.Stay["minimax-code"] != "" || held.Local["codearts"] != "" || held.Moved["zed"] != nil {
		t.Fatalf("held took the lists of providers it doesn't hold: stay=%v local=%v moved=%v", held.Stay, held.Local, held.Moved)
	}
	back := kept.With(held)
	if back.Stay["minimax-code"] != "MiniMax Code" || back.Stay["claude-plugin"] != "Claude" || back.Local["codearts"] != "CodeArts" || back.Moved["zed"] == nil || back.Moved["claude-plugin#c@x.com"] == nil {
		t.Fatalf("With lost the lists (#9862): stay=%v local=%v moved=%v", back.Stay, back.Local, back.Moved)
	}
	if len(back.Logins) != 1 || back.Plugins["kiro"] == nil {
		t.Fatalf("With lost the carried sign-ins: %+v", back)
	}
	// s's own entries stay over held's, as a plugin's sign-in does
	mine := &SignIns{Stay: map[string]string{"minimax-code": "named here"}}
	out := mine.With(&SignIns{Stay: map[string]string{"minimax-code": "MiniMax Code", "qoder": "Qoder"}})
	if out.Stay["minimax-code"] != "named here" || out.Stay["qoder"] != "Qoder" {
		t.Fatalf("held wrote over s's own list: %v", out.Stay)
	}
	if len(mine.Stay) != 1 {
		t.Fatal("With changed s's list")
	}
	// a held with nothing in it is nil, lists included
	k, h := (&SignIns{Stay: map[string]string{"a": "A"}}).Except([]string{"b"})
	if h != nil && (h.Stay != nil || h.Local != nil || h.Moved != nil) {
		t.Fatalf("a held with nothing in it kept a list: %+v", h)
	}
	if k.Stay["a"] != "A" {
		t.Fatalf("kept lost its own list: %v", k.Stay)
	}
}
