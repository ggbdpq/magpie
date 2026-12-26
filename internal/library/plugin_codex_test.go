package library

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A plugin with only Codex's manifest (#7255) is imported like a Claude Code
// one: its skills and servers by the manifest's paths, and the hooks it names
// are Codex's own, given to Codex alone, as written.
func TestPluginCodexManifest(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	src := filepath.Join(t.TempDir(), "cx")
	write(t, filepath.Join(src, ".codex-plugin/plugin.json"), `{"name":"cx-kit","version":"0.3.0","description":"For Codex","skills":"./skills/","mcpServers":"./.mcp.json","hooks":"./codex-hooks.json"}`)
	write(t, filepath.Join(src, "skills/tdd/SKILL.md"), "---\nname: tdd\ndescription: Test first\n---\nWrite the test first.\n")
	write(t, filepath.Join(src, ".mcp.json"), `{"mcpServers":{"cx-db":{"command":"db"}}}`)
	write(t, filepath.Join(src, "codex-hooks.json"), `{"hooks":{
	  "PermissionRequest":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo ask"}]}],
	  "Stop":[{"hooks":[{"type":"command","command":"echo done"}]}],
	  "Nonsense":[{"hooks":[{"type":"command","command":"echo no"}]}]}}`)

	p, err := ProbePlugins(src)
	if err != nil || len(p.Candidates) != 1 {
		t.Fatalf("probe: %v %+v", err, p)
	}
	c := p.Candidates[0]
	if c.Name != "cx-kit" || c.Skills != 1 || c.MCP != 1 || c.Hooks != 2 || len(c.Left) != 1 {
		t.Fatalf("candidate: %+v", c)
	}
	ok(t)(InstallPlugins(src, nil, []string{"claude", "codex"}))
	codex := read(t, filepath.Join(h, ".codex/hooks.json"))
	for _, want := range []string{"PermissionRequest", "echo ask", "Stop", "echo done"} {
		if !strings.Contains(codex, want) {
			t.Errorf("codex hooks lack %q:\n%s", want, codex)
		}
	}
	if s := read(t, filepath.Join(h, ".claude/settings.json")); strings.Contains(s, "echo ask") || strings.Contains(s, "echo done") {
		t.Errorf("claude was given Codex's hooks:\n%s", s)
	}
	if !strings.Contains(read(t, filepath.Join(h, ".codex/config.toml")), "cx-db") {
		t.Errorf("codex lacks the server")
	}
	ok(t)(RemovePlugin("cx-kit"))
	if s := read(t, filepath.Join(h, ".codex/hooks.json")); strings.Contains(s, "echo ask") {
		t.Errorf("hooks stay after remove:\n%s", s)
	}
}

// nowledgeCodex is Nowledge Mem's Codex plugin as its repository has it
// (nowledge-co/community 0da5326, nowledge-mem-codex-plugin): its manifest,
// .mcp.json and hooks/hooks.json as they are, and a stand-in for the
// script its context hooks run, which prints the plugin's two folders
// from the environment Codex gives a plugin's hook.
func nowledgeCodex(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "nowledge-mem-codex-plugin")
	for _, f := range []string{".codex-plugin/plugin.json", ".mcp.json", "hooks/hooks.json"} {
		b, err := os.ReadFile(filepath.Join("testdata", "nowledge-codex", filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(src, filepath.FromSlash(f)), string(b))
	}
	write(t, filepath.Join(src, "hooks/nmem-context.py"), "import os\nprint(os.environ['PLUGIN_ROOT'] + '|' + os.environ['PLUGIN_DATA'])\n")
	write(t, filepath.Join(src, "skills/read-working-memory/SKILL.md"), "---\nname: read-working-memory\ndescription: Read it\n---\nRead it.\n")
	return src
}

// codexHookCommands are the commands of Codex's hooks.json, by event.
func codexHookCommands(t *testing.T, h string) map[string][]string {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(h, ".codex/hooks.json"))), &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for ev, gs := range doc.Hooks {
		for _, g := range gs {
			for _, x := range g.Hooks {
				out[ev] = append(out[ev], x.Command)
			}
		}
	}
	return out
}

// Nowledge Mem's Codex plugin (@x_czyt on X) works in Codex as the
// library gives it: each of its 8 hooks once, as Codex's own, run with
// the PLUGIN_ROOT and PLUGIN_DATA Codex sets for a plugin's hook, and
// its server with the APP header that tells Nowledge Mem it is Codex.
func TestPluginCodexNowledgeMem(t *testing.T) {
	defer func(o string) { cmdOS = o }(cmdOS)
	cmdOS = "linux"
	// before the sandbox's PATH
	py, _ := exec.LookPath("python3")
	sh, _ := exec.LookPath("sh")
	h := sandbox(t)
	pluginAgents(t, h)
	src := nowledgeCodex(t)

	p, err := ProbePlugins(src)
	if err != nil || len(p.Candidates) != 1 {
		t.Fatalf("probe: %v %+v", err, p)
	}
	if c := p.Candidates[0]; c.Name != "nowledge-mem" || c.Hooks != 8 || c.MCP != 1 || len(c.Left) != 0 {
		t.Fatalf("candidate: %+v", c)
	}
	ok(t)(InstallPlugins(src, nil, []string{"claude", "codex"}))

	got := codexHookCommands(t, h)
	n := 0
	for ev, cmds := range got {
		n += len(cmds)
		if ev == "UserPromptSubmit" && len(cmds) != 2 || ev == "Stop" && len(cmds) != 2 {
			t.Errorf("%s: %d hooks, want 2", ev, len(cmds))
		}
	}
	if n != 8 {
		t.Errorf("codex has %d hooks, want the plugin's 8: %v", n, got)
	}
	if s := read(t, filepath.Join(h, ".claude/settings.json")); strings.Contains(s, "nmem") {
		t.Errorf("claude was given Codex's hooks:\n%s", s)
	}
	root, data := pluginDir("nowledge-mem"), pluginData("nowledge-mem")
	for _, c := range got["SessionStart"] {
		if !strings.HasPrefix(c, "export PLUGIN_ROOT='"+root+"' PLUGIN_DATA='"+data+"' CLAUDE_PLUGIN_ROOT=") {
			t.Errorf("session start doesn't set the plugin's folders: %s", c)
		}
	}

	cfg := read(t, filepath.Join(h, ".codex/config.toml"))
	if !strings.Contains(cfg, "127.0.0.1:14242/mcp") || !strings.Contains(cfg, `APP = "Codex"`) {
		t.Errorf("codex's server lacks its url or APP header:\n%s", cfg)
	}

	// the hook as Codex runs it ($SHELL -lc), with its real python
	if runtime.GOOS == "windows" {
		return
	}
	if py == "" || sh == "" {
		t.Log("no python3 or sh here: the hook isn't run")
		return
	}
	run := exec.Command(sh, "-c", got["SessionStart"][0])
	run.Env = append(os.Environ(), "PATH="+filepath.Dir(py)+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := run.CombinedOutput()
	if s := strings.TrimSpace(string(out)); err != nil || s != root+"|"+data {
		t.Errorf("session start printed %q (%v), want %q", s, err, root+"|"+data)
	}
}

// On Windows Codex runs commandWindows in the session's PowerShell.
func TestPluginCodexHookWindows(t *testing.T) {
	defer func(o string) { cmdOS = o }(cmdOS)
	cmdOS = "windows"
	sandbox(t)
	pl, err := readPlugin(nowledgeCodex(t), "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var start *Hook
	for _, x := range pl.hooks {
		if x.Event == "codex:SessionStart" {
			start = x
		}
	}
	if start == nil || !strings.HasPrefix(start.Command, "py -3 -c ") {
		t.Fatalf("session start isn't its commandWindows: %+v", start)
	}
	start.Bundle = pl.name // as installed
	sp := codexHookSpec("")
	if c := sp.command(sp.entry(start, "SessionStart")); !strings.HasPrefix(c, "$env:PLUGIN_ROOT=") || !strings.HasSuffix(c, start.Command) {
		t.Errorf("PowerShell didn't get commandWindows with its environment: %s", c)
	}
	// a hook of the user's own is as they wrote it
	if e := string(codexHookSpec("").entry(&Hook{Name: "x", Event: "codex:Stop", Command: "run"}, "Stop")); strings.Contains(e, "PLUGIN_ROOT") {
		t.Errorf("the user's own hook: %s", e)
	}
}

// A Codex manifest's hook reads the folders in the command and again in
// its child process (#11539). Neither comes from a user's hooks.json.
func TestPluginCodexWindowsFolders(t *testing.T) {
	defer func(o string) { cmdOS = o }(cmdOS)
	cmdOS = "windows"
	ps, _ := exec.LookPath("pwsh")
	if ps == "" {
		ps, _ = exec.LookPath("powershell")
	}
	node, _ := exec.LookPath("node")
	h := sandbox(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, "O'Neil’s $kit"))
	pluginAgents(t, h)
	src := t.TempDir()
	write(t, filepath.Join(src, ".codex-plugin/plugin.json"), `{"name":"kit","hooks":"./.codex-plugin/hooks.json"}`)
	write(t, filepath.Join(src, ".codex-plugin/hooks.json"), `{"hooks":{"SessionStart":[{"hooks":[{"type":"command",
		"command":"node \"${PLUGIN_ROOT}/hook.mjs\" \"$PLUGIN_ROOT\" \"${PLUGIN_DATA}\" \"$PLUGIN_DATA\""}]}]}}`)
	write(t, filepath.Join(src, "hook.mjs"), `const e = process.env;
console.log([...process.argv.slice(2), e.PLUGIN_ROOT, e.PLUGIN_DATA, e.CLAUDE_PLUGIN_ROOT, e.CLAUDE_PLUGIN_DATA].join('|'))`)
	ok(t)(InstallPlugins(src, nil, []string{"codex"}))
	got := codexHookCommands(t, h)["SessionStart"]
	if len(got) != 1 {
		t.Fatalf("session start: %v", got)
	}
	root, data := pluginDir("kit"), pluginData("kit")
	q := strings.NewReplacer("'", "''", "’", "’’").Replace
	want := "$env:PLUGIN_ROOT=$PLUGIN_ROOT='" + q(root) + "'; $env:PLUGIN_DATA=$PLUGIN_DATA='" + q(data) + "'; " +
		"$env:CLAUDE_PLUGIN_ROOT=$PLUGIN_ROOT; $env:CLAUDE_PLUGIN_DATA=$PLUGIN_DATA; " +
		`node "${PLUGIN_ROOT}/hook.mjs" "$PLUGIN_ROOT" "${PLUGIN_DATA}" "$PLUGIN_DATA"`
	if got[0] != want || pluginFolderIn(got[0]) != "kit" {
		t.Errorf("PowerShell needs both the variables and the child environment:\n got %s\nwant %s", got[0], want)
	}
	if ps == "" || node == "" {
		t.Log("no PowerShell or Node here: the hook isn't run")
		return
	}
	run := exec.Command(ps, "-NoProfile", "-Command", got[0])
	run.Env = append(os.Environ(), "PATH="+filepath.Dir(node)+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := run.CombinedOutput()
	want = strings.Join([]string{root, data, data, root, data, root, data}, "|")
	if s := strings.TrimSpace(string(out)); err != nil || s != want {
		t.Errorf("session start printed %q (%v), want %q", s, err, want)
	}
}

// Nowledge Mem's Codex docs name its repository (codex plugin marketplace
// add nowledge-co/community), whose Claude Code marketplace lists its
// Claude Code plugin by the same name: Codex's marketplace is read too,
// and its plugin offered beside it.
func TestPluginCodexMarketplace(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	repo := t.TempDir()
	write(t, filepath.Join(repo, ".claude-plugin/marketplace.json"), `{"name":"nowledge-community","plugins":[{"name":"nowledge-mem","source":"./nowledge-mem-claude-code-plugin"}]}`)
	write(t, filepath.Join(repo, "nowledge-mem-claude-code-plugin/.claude-plugin/plugin.json"), `{"name":"nowledge-mem"}`)
	write(t, filepath.Join(repo, "nowledge-mem-claude-code-plugin/skills/x/SKILL.md"), "---\nname: x\ndescription: x\n---\nx\n")
	write(t, filepath.Join(repo, ".agents/plugins/marketplace.json"), `{"name":"nowledge-community","interface":{"displayName":"Nowledge Community"},"plugins":[
	  {"name":"nowledge-mem","source":{"source":"local","path":"./nowledge-mem-codex-plugin"},"policy":{"installation":"AVAILABLE","authentication":"ON_INSTALL"},"category":"Productivity"},
	  {"name":"hidden","source":{"source":"local","path":"./hidden"},"policy":{"installation":"NOT_AVAILABLE"}}]}`)
	cx := nowledgeCodex(t)
	if err := os.Rename(cx, filepath.Join(repo, "nowledge-mem-codex-plugin")); err != nil {
		t.Fatal(err)
	}

	p, err := ProbePlugins(repo)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range p.Candidates {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "nowledge-mem,nowledge-mem-codex" || p.Candidates[1].Hooks != 8 {
		t.Fatalf("candidates: %+v", p.Candidates)
	}
	ok(t)(InstallPlugins(repo, []string{"nowledge-mem-codex"}, []string{"codex"}))
	if got := codexHookCommands(t, h); len(got["SessionStart"]) != 1 {
		t.Errorf("codex hooks: %v", got)
	}

	// a repository with Codex's marketplace alone, given by its file
	solo := t.TempDir()
	write(t, filepath.Join(solo, ".agents/plugins/marketplace.json"), `{"name":"m","plugins":[{"name":"nowledge-mem","source":{"source":"local","path":"./p"}}]}`)
	if err := os.Rename(nowledgeCodex(t), filepath.Join(solo, "p")); err != nil {
		t.Fatal(err)
	}
	p, err = ProbePlugins(filepath.Join(solo, ".agents/plugins/marketplace.json"))
	if err != nil || len(p.Candidates) != 1 || p.Candidates[0].Name != "nowledge-mem" || p.Marketplace != "m" {
		t.Fatalf("solo: %v %+v", err, p)
	}
}
