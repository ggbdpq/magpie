package davsync

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/provider"
)

// A group changed on both sides is joined field by field against the
// server's file as the last sync left it (#8769): a member added there
// and a rate limit set here stand together, a field both changed goes by
// the part's time, and a field one side cleared stays cleared. Groups
// changed on different sides still stand apart.
func TestJoinProvidersGroups(t *testing.T) {
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)

	dp := func(members []string, firstToken int, sink bool) provider.Group {
		return provider.Group{ID: "dp", Name: "DP", Members: members, FirstToken: firstToken, Sink: sink}
	}
	old := dp([]string{"a/m1", "b/m2"}, 30, true)

	for _, c := range []struct {
		name          string
		b, l, r       provider.Group
		newer         bool
		want          provider.Group
		wantFromThere bool
	}{
		{"member there, limit here", old, dp([]string{"a/m1", "b/m2"}, 60, true), dp([]string{"a/m1", "b/m2", "c/m3"}, 30, true), true, dp([]string{"a/m1", "b/m2", "c/m3"}, 60, true), true},
		{"member here, limit there", old, dp([]string{"a/m1", "b/m2", "c/m3"}, 30, true), dp([]string{"a/m1", "b/m2"}, 60, true), false, dp([]string{"a/m1", "b/m2", "c/m3"}, 60, true), true},
		{"limit both, here newer", old, dp([]string{"a/m1", "b/m2"}, 60, true), dp([]string{"a/m1", "b/m2"}, 90, true), true, dp([]string{"a/m1", "b/m2"}, 60, true), false},
		{"limit both, there newer", old, dp([]string{"a/m1", "b/m2"}, 60, true), dp([]string{"a/m1", "b/m2"}, 90, true), false, dp([]string{"a/m1", "b/m2"}, 90, true), true},
		{"sink cleared here, there as it was", old, dp([]string{"a/m1", "b/m2"}, 30, false), old, false, dp([]string{"a/m1", "b/m2"}, 30, false), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			hereAt, thereAt := at, at
			if c.newer {
				hereAt = later
			} else {
				thereAt = later
			}
			j := joinProviders(
				backup.Bundle{Groups: []provider.Group{c.b}},
				backup.Bundle{Groups: []provider.Group{c.l}},
				backup.Bundle{Groups: []provider.Group{c.r}},
				map[string]bool{}, hereAt, thereAt,
			)
			if !sameJSON(j.mix.Groups, []provider.Group{c.want}) {
				t.Fatalf("groups: got %v, want %v", j.mix.Groups, []provider.Group{c.want})
			}
			if j.fromThere != c.wantFromThere {
				t.Fatalf("fromThere: got %v, want %v", j.fromThere, c.wantFromThere)
			}
		})
	}
}

// Groups changed on different sides stand together, as the per-item join
// kept them before the field join (#8769): the field join doesn't reach
// past its own group.
func TestJoinProvidersDifferentGroups(t *testing.T) {
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	b := []provider.Group{
		{ID: "dp", Members: []string{"a/m1"}},
		{ID: "sp", Members: []string{"x/y"}},
	}
	l := []provider.Group{
		{ID: "dp", Members: []string{"a/m1"}, FirstToken: 60},
		{ID: "sp", Members: []string{"x/y"}},
	}
	r := []provider.Group{
		{ID: "dp", Members: []string{"a/m1"}},
		{ID: "sp", Members: []string{"x/y", "w/z"}},
	}
	want := []provider.Group{
		{ID: "dp", Members: []string{"a/m1"}, FirstToken: 60},
		{ID: "sp", Members: []string{"x/y", "w/z"}},
	}
	j := joinProviders(backup.Bundle{Groups: b}, backup.Bundle{Groups: l}, backup.Bundle{Groups: r}, map[string]bool{}, at.Add(time.Hour), at)
	if !sameJSON(j.mix.Groups, want) {
		t.Fatalf("groups: got %v, want %v", j.mix.Groups, want)
	}
	if !j.fromThere {
		t.Fatal("fromThere: got false, want true (the server's group comes in)")
	}
}

// Choices about found groups changed on both sides are joined field by
// field too (#8769): turning them off here and keeping one out there
// stand together; a choice both changed goes by the part's time.
func TestJoinAutoGroupsBothChanged(t *testing.T) {
	none := &provider.AutoGroupChoices{}
	off := &provider.AutoGroupChoices{Off: true}
	skip := &provider.AutoGroupChoices{Skip: []string{"slow"}}
	offSkip := &provider.AutoGroupChoices{Off: true, Skip: []string{"slow"}}

	var j joined
	got := joinAutoGroups(none, off, skip, true, &j)
	if !sameJSON(*got, *offSkip) {
		t.Fatalf("here off, there skip: got %+v, want %+v", *got, *offSkip)
	}
	j = joined{}
	got = joinAutoGroups(none, skip, off, false, &j)
	if !sameJSON(*got, *offSkip) || !j.fromThere {
		t.Fatalf("here skip, there off: got %+v fromThere=%v, want %+v true", *got, j.fromThere, *offSkip)
	}
	j = joined{}
	got = joinAutoGroups(none,
		&provider.AutoGroupChoices{Off: true, Skip: []string{"a"}},
		&provider.AutoGroupChoices{Off: true, Skip: []string{"b"}}, true, &j)
	if got.Off != true || len(got.Skip) != 1 || got.Skip[0] != "a" {
		t.Fatalf("skip both: got %+v, want off with skip a", *got)
	}
}
