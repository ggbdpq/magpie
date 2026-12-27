package library

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// keptPluginFolder is where the folder a plugin had before one imported
// over it was put, under the backups; "" when none was.
func keptPluginFolder(t *testing.T, name string) string {
	t.Helper()
	kept, _ := filepath.Glob(filepath.Join(BackupDir(), "*", "plugins", name))
	if len(kept) != 1 {
		return ""
	}
	return kept[0]
}

// A plugin imported again over the one in the library takes the old
// folder's place whole (#7986). What the version before had that no part
// of the library keeps — its monitors, a script — is in the backups first,
// so it is still there once where it came from is gone.
func TestPluginReplacementKeepsTheFolderBefore(t *testing.T) {
	for _, update := range []bool{false, true} {
		t.Run(map[bool]string{false: "import", true: "update"}[update], func(t *testing.T) {
			sandbox(t)
			src := filepath.Join(t.TempDir(), "kit")
			write(t, filepath.Join(src, ".claude-plugin/plugin.json"), `{"name":"project-kit","version":"1"}`)
			skill(t, filepath.Join(src, "skills", "kept"), "kept", "Old instructions")
			write(t, filepath.Join(src, "monitors/monitors.json"), `{"watch":"the old version's watch"}`)
			ok(t)(InstallPlugins(src, nil, []string{}))
			root := pluginDir("project-kit")
			there(t, filepath.Join(root, "monitors/monitors.json"))

			replacement := filepath.Join(t.TempDir(), "replacement")
			if update {
				replacement = src
			}
			write(t, filepath.Join(replacement, ".claude-plugin/plugin.json"), `{"name":"project-kit","version":"2"}`)
			skill(t, filepath.Join(replacement, "skills", "kept"), "kept", "New instructions")
			if update {
				ok(t)(UpdatePlugin("project-kit"))
			} else {
				ok(t)(InstallPlugins(replacement, nil, []string{}))
			}
			if got := read(t, filepath.Join(root, ".claude-plugin/plugin.json")); !strings.Contains(got, `"version":"2"`) {
				t.Errorf("the library's folder after the %s: %s", map[bool]string{false: "import", true: "update"}[update], got)
			}
			kept := keptPluginFolder(t, "project-kit")
			if kept == "" {
				t.Fatalf("the folder the plugin had before was deleted, not kept: none under %s", BackupDir())
			}
			if got := read(t, filepath.Join(kept, "monitors/monitors.json")); got != `{"watch":"the old version's watch"}` {
				t.Errorf("the monitors it had before, in %s: %q", kept, got)
			}
			if got := read(t, filepath.Join(kept, "skills/kept/SKILL.md")); !strings.Contains(got, "Old instructions") {
				t.Errorf("the skill it had before, in %s: %q", kept, got)
			}
		})
	}
}

// The folder a plugin has in the library may be one magpie can't read (an
// install that didn't finish, permissions changed since). Imported over,
// it is never lost nor written over: magpie can't tell what is in it.
// Either the import stops and the folder stays as it was, or the folder
// is put with the backups as it is. (The code before #7986's fix stopped
// on it too: a folder that can be read is the one it deleted.)
func TestPluginReplacementNeverLosesAFolderItCantRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder's permissions are what keep it from being read")
	}
	sandbox(t)
	src := filepath.Join(t.TempDir(), "kit")
	write(t, filepath.Join(src, ".claude-plugin/plugin.json"), `{"name":"project-kit","version":"1"}`)
	skill(t, filepath.Join(src, "skills", "kept"), "kept", "Old instructions")
	ok(t)(InstallPlugins(src, nil, []string{}))
	root := pluginDir("project-kit")
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o700) })
	write(t, filepath.Join(src, ".claude-plugin/plugin.json"), `{"name":"project-kit","version":"2"}`)
	_, err := InstallPlugins(src, nil, []string{})
	kept := keptPluginFolder(t, "project-kit")
	if (err == nil) != (kept != "") {
		t.Fatalf("import over a folder that can't be read: err=%v, kept in %q", err, kept)
	}
	where := root
	if kept != "" {
		where = kept
		if err := os.Chmod(kept, 0o700); err != nil {
			t.Fatal(err)
		}
		if got := read(t, filepath.Join(root, ".claude-plugin/plugin.json")); !strings.Contains(got, `"version":"2"`) {
			t.Errorf("the library's folder after the import: %s", got)
		}
	} else if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(where, ".claude-plugin/plugin.json")); !strings.Contains(got, `"version":"1"`) {
		t.Errorf("the folder that can't be read, in %s: %s", where, got)
	}
	if got := read(t, filepath.Join(where, "skills/kept/SKILL.md")); !strings.Contains(got, "Old instructions") {
		t.Errorf("what the folder that can't be read had, in %s: %q", where, got)
	}
}

// The folder a plugin has in the library goes to the backups before the
// new one takes its place. When it can't be put there, the import stops:
// the folder stays as it was, with what it had.
func TestPluginReplacementStopsWhenTheFolderBeforeCantBeKept(t *testing.T) {
	sandbox(t)
	src := filepath.Join(t.TempDir(), "kit")
	write(t, filepath.Join(src, ".claude-plugin/plugin.json"), `{"name":"project-kit","version":"1"}`)
	skill(t, filepath.Join(src, "skills", "kept"), "kept", "Old instructions")
	write(t, filepath.Join(src, "monitors/monitors.json"), `{"watch":"the old version's watch"}`)
	ok(t)(InstallPlugins(src, nil, []string{}))
	root := pluginDir("project-kit")
	write(t, BackupDir(), "not a folder")

	replacement := filepath.Join(t.TempDir(), "replacement")
	write(t, filepath.Join(replacement, ".claude-plugin/plugin.json"), `{"name":"project-kit","version":"2"}`)
	skill(t, filepath.Join(replacement, "skills", "kept"), "kept", "New instructions")
	if _, err := InstallPlugins(replacement, nil, []string{}); err == nil {
		t.Fatal("the import went on though the folder it replaces couldn't be kept")
	}
	if got := read(t, filepath.Join(root, ".claude-plugin/plugin.json")); !strings.Contains(got, `"version":"1"`) {
		t.Errorf("the folder was written over though it couldn't be kept: %s", got)
	}
	there(t, filepath.Join(root, "monitors/monitors.json"))
	gone(t, root+".new")
	if b := loadT(t).plugin("project-kit"); b == nil || b.Version != "1" {
		t.Errorf("the library's record of the plugin after the stopped import: %+v", b)
	}
}
