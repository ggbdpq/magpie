package davsync

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// pushPlugins adds what is installed now that the list lacks: a plugin
// installed after the sync read its list would go out missing otherwise,
// and the computers applying it would take it away as one removed there
// (#6545). One stuck (a removal being spread that failed here) isn't sent
// back in.
func TestPushPluginsAddsWhatIsInstalledNow(t *testing.T) {
	const x, y, z = "@magpie-community/opencode-x-auth", "@magpie-community/opencode-y-auth", "@magpie-community/opencode-z-auth"
	setPlugins(t, x, z)
	list := []plugin.Entry{{Spec: y}}
	b := backup.Bundle{Plugins: &list}
	pushPlugins(&b, []string{plugin.Name(x)})
	var names []string
	for _, e := range *b.Plugins {
		names = append(names, plugin.Name(e.Spec))
	}
	if !slices.Equal(names, []string{plugin.Name(y), plugin.Name(z)}) {
		t.Fatalf("pushPlugins left %v, want y kept and z added, x (stuck) out", names)
	}
}

// pushPlugins carries no list when plugins.json can't be read now: what is
// installed is unknown, never none — an empty list would take every plugin
// away where it is applied (#6545). The computers applying a bundle with no
// list are told nothing, and keep theirs.
func TestPushPluginsCarriesNoListItDidntRead(t *testing.T) {
	const x = "@magpie-community/opencode-x-auth"
	setPlugins(t, x)
	if err := os.WriteFile(filepath.Join(settings.Dir(), "plugins.json"), []byte(`{"plugins"`), 0o600); err != nil {
		t.Fatal(err)
	}
	list := []plugin.Entry{{Spec: x}}
	b := backup.Bundle{Plugins: &list}
	pushPlugins(&b, nil)
	if b.Plugins != nil {
		t.Fatalf("pushPlugins carried the list %+v though plugins.json couldn't be read: want no list", *b.Plugins)
	}
}
