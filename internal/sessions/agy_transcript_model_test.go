package sessions

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// agyPbConv is a conversation whose steps agy 1.5.19 kept in a .pb file:
// its conversations/<id>.db has nothing to read (no steps, no
// gen_metadata rows), while its transcript's PLANNER_RESPONSE lines name
// the model that served them.
const agyPbConv = "3d50d1af-8f7e-4a06-9df2-1a2b3c4d5e6f"

// agyPbTranscript is that conversation's transcript, one "model" field on
// the model's step, as agy 1.5.19 writes it (the reporter's #8084: the
// value is the served model's id, "gemini-4-hydrogen-xhigh" here).
const agyPbTranscript = `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-28T07:24:44Z","content":"<USER_REQUEST>\nhi\n</USER_REQUEST>"}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-28T07:24:50Z","model":"gemini-4-hydrogen-xhigh","input_tokens":11519,"cache_read_tokens":500,"output_tokens":781,"content":"Done."}
`

// putAgyPbTranscript writes the transcript into agy's data folder under a
// sandbox HOME, and gives that folder.
func putAgyPbTranscript(t *testing.T) string {
	t.Helper()
	claude, _ := setup(t)
	dir := filepath.Join(filepath.Dir(claude), "home", ".gemini", "antigravity-cli")
	logs := filepath.Join(dir, "brain", agyPbConv, ".system_generated", "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, "transcript_full.jsonl"), []byte(agyPbTranscript), 0o644); err != nil {
		t.Fatal(err)
	}
	Reset()
	return dir
}

// putAgyPbEmptyDB writes the conversation's database with its tables and
// no rows, as a conversation agy kept in a .pb file leaves it.
func putAgyPbEmptyDB(t *testing.T, dir string) {
	t.Helper()
	conv := filepath.Join(dir, "conversations")
	if err := os.MkdirAll(conv, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(conv, agyPbConv+".db")+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(antigravitySchema); err != nil {
		t.Fatal(err)
	}
	Reset()
}

// #8084: a conversation whose database has no model for its steps — a .pb
// conversation's tables are empty — had its tokens counted under "agy"
// (the "—" of the Usage page, priced at nothing) and its calls listed
// with no model, though the transcript's own lines name the model that
// served them. The database is asked first; what it doesn't name, the
// transcript does.
func TestAgyTranscriptNamesTheModel(t *testing.T) {
	inZone(t, 0)
	putAgyPbTranscript(t)
	got := agyCallsNow()
	if len(got) != 1 {
		t.Fatalf("want 1 call, got %d: %+v", len(got), got)
	}
	if got[0].Model != "gemini-4-hydrogen-xhigh" {
		t.Fatalf("the call names model %q, want the transcript's gemini-4-hydrogen-xhigh; the Usage page lists it under — with no price", got[0].Model)
	}
	s := find(t, List(0), "agy", agyPbConv)
	if m := model(s, "gemini-4-hydrogen-xhigh"); m.Tokens != (Tokens{Input: 11519, CacheRead: 500, Output: 781}) {
		t.Fatalf("tokens under the transcript's model: %+v (all of %+v)", m, s.Models)
	}
	if m := model(s, "agy"); !m.Tokens.zero() {
		t.Fatalf("tokens still counted under agy: %+v", s.Models)
	}
}

// The same, with the database there and its tables empty — the state a
// .pb conversation keeps: nothing the database says may overwrite what
// the transcript says.
func TestAgyEmptyDBKeepsTheTranscriptsModel(t *testing.T) {
	inZone(t, 0)
	dir := putAgyPbTranscript(t)
	putAgyPbEmptyDB(t, dir)
	got := agyCallsNow()
	if len(got) != 1 || got[0].Model != "gemini-4-hydrogen-xhigh" {
		t.Fatalf("calls with the database empty: %+v", got)
	}
	s := find(t, List(0), "agy", agyPbConv)
	if m := model(s, "gemini-4-hydrogen-xhigh"); m.Tokens != (Tokens{Input: 11519, CacheRead: 500, Output: 781}) {
		t.Fatalf("tokens with the database empty: %+v (all of %+v)", m, s.Models)
	}
	if m := model(s, "agy"); !m.Tokens.zero() {
		t.Fatalf("tokens still counted under agy with the database empty: %+v", s.Models)
	}
}
