package sessions

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// sessionFolder keeps the first folder as before, unless a Codex page
// records a move. A page's repeated session_meta cannot undo a later move.
type sessionFolder struct {
	cwd string
	at  time.Time
}

func (d sessionFolder) with(s *state) sessionFolder {
	if at := s.more().CodexCwdAt; s.Cwd != "" && (d.cwd == "" || at.After(d.at)) {
		return sessionFolder{s.Cwd, at}
	}
	return d
}

// A fork can hold settings copied from its parent's rollout.
func codexFolderChange(id, thread, cwd string) bool {
	return strings.TrimSpace(cwd) != "" && (thread == "" || strings.EqualFold(thread, id))
}

// CodexThreadCwd is the folder Codex thread id runs in, or "" when it
// can't be read. The MCP hub asks for it when Codex names the thread
// in a tool call but gives no roots or workspaces.
func CodexThreadCwd(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	var newest file
	for _, f := range codexFiles() {
		if f.cold || !strings.EqualFold(f.key, "codex:"+id) {
			continue
		}
		if newest.path == "" || f.mod.After(newest.mod) {
			newest = f
		}
	}
	if newest.path == "" {
		return ""
	}
	return codexRootOf(newest.path, id)
}

// The hub reads only the named rollout, not the sessions or calls index.
// Keep one successful read across calls, with no lock across file I/O.
var lastCodexRoot atomic.Pointer[codexRootRead]

type codexRootRead struct {
	path, cwd string
	info      os.FileInfo
}

func codexRootOf(path, id string) string {
	start := codexDiscoveryNow()
	before, err := codexDiscoveryStat(path)
	if err != nil {
		return ""
	}
	if prev := lastCodexRoot.Load(); prev != nil && prev.path == path && sameCodexSnapshot(prev.info, before) {
		return prev.cwd
	}
	f, err := openLines(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 64<<10), maxLine)
	lines.Split(func(b []byte, eof bool) (int, []byte, error) {
		if eof && len(b) != 0 && b[len(b)-1] != '\n' {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return bufio.ScanLines(b, eof)
	})
	var meta cxLine
	if !lines.Scan() || json.Unmarshal(lines.Bytes(), &meta) != nil || meta.Type != "session_meta" || !strings.EqualFold(meta.Payload.ID, id) {
		return ""
	}
	cwd, moved := meta.Payload.Cwd, false
	for lines.Scan() {
		b := lines.Bytes()
		if !bytes.Contains(b, cxSettings) && !(moved && bytes.Contains(b, cxTurn)) {
			continue
		}
		var l cxLine
		if json.Unmarshal(b, &l) != nil {
			return ""
		}
		p := &l.Payload
		switch {
		case l.Type == "event_msg" && p.Type == "thread_settings_applied":
			if p.ThreadID != "" && codexFolderChange(id, p.ThreadID, p.Settings.Cwd) {
				cwd, moved = p.Settings.Cwd, true
			}
		case moved && l.Type == "turn_context" && codexFolderChange(id, p.ThreadID, p.Cwd):
			cwd = p.Cwd
		}
	}
	after, err := codexDiscoveryStat(path)
	if lines.Err() != nil || err != nil || !sameCodexSnapshot(before, after) {
		return ""
	}
	if settledCodexStamp(before, start) {
		lastCodexRoot.Store(&codexRootRead{path, cwd, before})
	}
	return cwd
}
