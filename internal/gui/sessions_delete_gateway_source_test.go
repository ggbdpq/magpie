package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// A gateway recording whose session id is also a native session's id of the
// same agent (sessions on other computers may number theirs the same,
// #7982) is deletable on its own: the delete names the ids that are gateway
// recordings, and one so named never takes the native session's files.
// Without the marker the delete is the native session's, as before.
func TestSessionsDeleteGatewayRecordingLeavesTheNativeSession(t *testing.T) {
	h := sandboxHome(t)
	sessions.Reset()
	t.Cleanup(sessions.Reset)
	if err := sessions.SetGatewayRecording(true, false); err != nil {
		t.Fatal(err)
	}
	const id = "7f3c1a2b-4d5e-4f60-8a71-9b0c2d3e4f5a"
	then := time.Now().Add(-2 * time.Hour)
	// the native session of the same agent and id, its file on this computer
	claude := filepath.Join(h, "claude-config")
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	dir := filepath.Join(claude, "projects", "-work-app")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"parentUuid":null,"isSidechain":false,"type":"user","message":{"role":"user","content":"keep me"},"uuid":"u1","timestamp":"2026-11-29T10:00:01.000Z","cwd":"/work/app","sessionId":"` + id + `"}`,
	}
	native := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(native, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// written a while ago, so delete doesn't take it for one still running
	if err := os.Chtimes(native, then, then); err != nil {
		t.Fatal(err)
	}
	// what magpie recorded of a session seen through the gateway, same agent, same id
	usage.Append(usage.Record{Time: then, Agent: "claude", Session: id, Provider: "deepseek", Model: "deepseek-flash", Input: 40, Output: 9, Status: 200})
	if err := sessions.SaveGatewayTurn(sessions.GatewayTurn{Agent: "claude", Session: id, Time: then, Model: "deepseek-flash", Status: 200,
		Input:  []sessions.Part{{Role: "user", Kind: "text", Text: "fix the build"}},
		Output: []sessions.Part{{Role: "assistant", Kind: "text", Text: "done"}}}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	sessionManageRoutes(mux, folderOnly{})
	type row struct {
		ID      string `json:"id"`
		Gateway bool   `json:"gateway"`
	}
	type manage struct {
		Sessions []row `json:"sessions"`
		Trash    []struct {
			Key     string `json:"key"`
			ID      string `json:"id"`
			Gateway bool   `json:"gateway"`
		} `json:"trash"`
	}
	call := func(method, path, body string, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	var del struct {
		Deleted []string `json:"deleted"`
		Refused []struct {
			ID    string `json:"id"`
			Error string `json:"error"`
		} `json:"refused"`
	}
	// the page says this id is a gateway recording: only the recording goes
	call("POST", "/api/sessions/delete", `{"agent":"claude","ids":["`+id+`"],"gateway":["`+id+`"]}`, &del)
	if len(del.Deleted) != 1 || del.Deleted[0] != id || len(del.Refused) != 0 {
		t.Fatalf("the delete named a gateway recording: %+v", del)
	}
	if _, err := os.Stat(native); err != nil {
		t.Fatalf("the native session of the same id went with it: %v", err)
	}
	if tr, _ := sessions.GatewayTranscript("claude", id); len(tr.Parts) != 0 {
		t.Fatalf("the recording is still readable: %+v", tr.Parts)
	}
	var m manage
	call("GET", "/api/sessions/manage?agent=claude", "", &m)
	// the native session is still listed, no gateway row any more
	if len(m.Sessions) != 1 || m.Sessions[0].ID != id || m.Sessions[0].Gateway {
		t.Fatalf("the native session after the delete: %+v", m.Sessions)
	}
	if len(m.Trash) != 1 || !m.Trash[0].Gateway || m.Trash[0].ID != id {
		t.Fatalf("trash: %+v", m.Trash)
	}
	// back, then the old way: a delete that names no source is the native
	// session's, and its file is what goes
	call("POST", "/api/sessions/restore", `{"key":"`+m.Trash[0].Key+`"}`, &map[string]string{})
	call("POST", "/api/sessions/delete", `{"agent":"claude","ids":["`+id+`"]}`, &del)
	if len(del.Deleted) != 1 || del.Deleted[0] != id {
		t.Fatalf("the delete without the marker: %+v", del)
	}
	if _, err := os.Stat(native); !os.IsNotExist(err) {
		t.Fatalf("the native session survived a delete that named no source: %v", err)
	}
}
