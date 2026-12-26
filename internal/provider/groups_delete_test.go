package provider

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// Several groups are removed at once (lc on Discord: they could only be
// removed one at a time): the user's go, the found ones are kept removed,
// a group held by another being removed with it goes after that one, and
// the whole is refused, with none removed, when one isn't there or a group
// left holds one.
func TestDeleteGroups(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, id := range []string{"a", "b"} {
		if err := Save(Provider{ID: id, Name: id, Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"x", "y", "z"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []Group{
		{Name: "Inner", Members: []string{"a/x", "b/y"}},
		{Name: "Outer", Members: []string{"group/inner", "a/z"}},
		{Name: "Keep", Members: []string{"group/auto-z", "b/x"}},
	} {
		if err := SaveGroup(g); err != nil {
			t.Fatal(err)
		}
	}
	shown := func() (out []string) {
		for _, g := range Groups() {
			if !g.Hidden {
				out = append(out, g.ID)
			}
		}
		slices.Sort(out)
		return out
	}
	all := []string{"auto-x", "auto-y", "auto-z", "inner", "keep", "outer"}
	if got := shown(); !slices.Equal(got, all) {
		t.Fatalf("before: %v", got)
	}

	for _, tc := range []struct {
		ids []string
		err string
	}{
		{[]string{"auto-x", "nothing"}, `no group "nothing"`},
		{[]string{"auto-x", "inner"}, "inner is in Outer"},
		{[]string{"auto-z", "auto-y"}, "auto-z is in Keep"},
	} {
		if err := DeleteGroups(tc.ids); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%v: %v, want …%s", tc.ids, err, tc.err)
		}
		if got := shown(); !slices.Equal(got, all) {
			t.Fatalf("%v refused, yet %v are left", tc.ids, got)
		}
	}

	// inner first, though Outer holds it: Outer goes with it
	if err := DeleteGroups([]string{"inner", "auto-x", "outer", "auto-y", "inner"}); err != nil {
		t.Fatal(err)
	}
	if got := shown(); !slices.Equal(got, []string{"auto-z", "keep"}) {
		t.Fatalf("after: %v", got)
	}
	if got := RemovedGroups(); !slices.Equal(got, []string{"auto-x", "auto-y"}) {
		t.Fatalf("removed found groups: %v", got)
	}
}

// Removing every group magpie found says the user wants none: a model a
// provider serves later brings no new one (xwang_sh on X), and found groups
// on again brings the removed ones back. Removing only some leaves them on.
func TestDeletingEveryFoundGroupKeepsThemOff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	add := func(id string, models ...string) {
		t.Helper()
		if err := Save(Provider{ID: id, Name: id, Key: "k", Chat: "http://127.0.0.1:1/v1", Models: models}); err != nil {
			t.Fatal(err)
		}
	}
	shown := func() (out []string) {
		for _, g := range Groups() {
			if !g.Hidden {
				out = append(out, g.ID)
			}
		}
		slices.Sort(out)
		return out
	}
	add("a", "x", "y")
	add("b", "x", "y")
	if err := DeleteGroups([]string{"auto-x"}); err != nil {
		t.Fatal(err)
	}
	if !AutoGroupsOn() || !slices.Equal(shown(), []string{"auto-y"}) {
		t.Fatalf("some removed: on %v, shown %v", AutoGroupsOn(), shown())
	}
	if err := DeleteGroups([]string{"auto-y"}); err != nil {
		t.Fatal(err)
	}
	add("a", "x", "y", "z")
	add("b", "x", "y", "z")
	if AutoGroupsOn() || len(shown()) != 0 {
		t.Fatalf("all removed, then a new model: on %v, shown %v", AutoGroupsOn(), shown())
	}
	if err := SetAutoGroups(true); err != nil {
		t.Fatal(err)
	}
	if got := shown(); !slices.Equal(got, []string{"auto-z"}) {
		t.Fatalf("on again: %v (the removed stay removed)", got)
	}
}

// A job picked in settings.json isn't an agent field Reseat can move.
// Refuse the whole batch, including groups ahead of the one picked.
func TestDeleteGroupJobModels(t *testing.T) {
	t.Run("picks", func(t *testing.T) {
		listedHome(t)
		if err := relist(t, "other", "Luna"); err != nil {
			t.Fatal(err)
		}
		s := settings.Load()
		const ref = "group/other"
		s.Vision, s.Translate, s.GroupDraft = ref, ref, ref
		s.CodexTitles, s.CodexDescriptions, s.CodexPredictions, s.CodexSuggestions = ref, ref, ref, ref
		if err := settings.Save(s); err != nil {
			t.Fatal(err)
		}
		err := DeleteGroup("other")
		for _, key := range []string{ref, "vision", "translate", "groupDraft", "codexTitles", "codexDescriptions", "codexPredictions", "codexSuggestions"} {
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("delete a group picked for jobs: %v, want %s", err, key)
			}
		}
		// Only the listed name holds it now. A model of the same name
		// and the agent's compaction field don't hold the first group.
		s.Vision, s.Translate, s.GroupDraft = "relay/glm-5.3-flash", "off", ""
		s.CodexTitles, s.CodexDescriptions, s.CodexPredictions, s.CodexSuggestions = "group/Luna", "", "", ""
		s.CodexCompactModel = "group/glm-5.3-flash"
		if err := settings.Save(s); err != nil {
			t.Fatal(err)
		}
		if err := DeleteGroups([]string{"glm-5.3-flash", "other"}); err == nil || !strings.Contains(err.Error(), "codexTitles") {
			t.Fatalf("batch with a listed pick: %v", err)
		}
		listedGroup(t, "glm-5.3-flash")
		listedGroup(t, "other")
		if got := settings.Load().CodexTitles; got != "group/Luna" {
			t.Fatalf("pick changed to %q", got)
		}
		if err := DeleteGroup("glm-5.3-flash"); err != nil {
			t.Fatal(err)
		}
		s.CodexTitles = "off"
		if err := settings.Save(s); err != nil {
			t.Fatal(err)
		}
		if err := DeleteGroup("other"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("found", func(t *testing.T) {
		autoRefHome(t)
		s := settings.Load()
		const ref = "auto/x"
		s.ImageGen, s.VideoGen, s.SpeechToText, s.TextToSpeech = ref, ref, ref, ref
		s.CodexImages, s.CodexAutoReview, s.RedactRouteTo = ref, ref, ref
		if err := settings.Save(s); err != nil {
			t.Fatal(err)
		}
		err := DeleteGroups([]string{"auto-claude-opus-5-5", "auto-x"})
		for _, key := range []string{"auto-x", "imageGen", "videoGen", "speechToText", "textToSpeech", "codexImages", "codexAutoReview", "redactRouteTo"} {
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("hide a found group picked for jobs: %v, want %s", err, key)
			}
		}
		if !AutoGroupsOn() || len(RemovedGroups()) != 0 {
			t.Fatal("refused batch hid found groups")
		}
	})
	t.Run("unreadable settings", func(t *testing.T) {
		autoRefHome(t)
		if err := os.WriteFile(settings.Path(), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := DeleteGroup("auto-x"); err == nil || len(RemovedGroups()) != 0 {
			t.Fatalf("removed with unreadable settings: %v", err)
		}
	})
}
