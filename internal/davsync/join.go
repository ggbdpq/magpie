package davsync

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// The providers part changed on both sides is joined item by item, not
// taken whole from the side whose providers.json was written last (Luxzinw
// on X). Two computers on one Remote magpie each fetch its list every 10
// minutes, and a fetch that moves a gone pick aside writes providers.json
// by itself: that computer then looked edited last, and its sync put its
// older picks over the ones the user had just made on the other. Joined
// against the server's file as the last sync left it (base):
//
//   - a provider goes by the user's edits (provider.Provider.Edited, which
//     magpie's own writes keep): one edited on one side only is that
//     side's, one edited on both the one edited last, and one neither
//     side edited the server's if it changed there (a list fetched there
//     too), else this computer's;
//   - a routing group, search API, saved proxy or plugin changed on one
//     side only is that side's, removed included; one changed on both is
//     joined field by field against the base, so a member added there and
//     a rate limit set here stand together (#8769): a field one side left
//     as the base has is the other side's, a field both changed goes by
//     the part's time, as the whole item did; what doesn't read as the
//     same shape on all three sides still goes by it whole;
//   - the orders are joined the same way, whole, and the icons are both
//     sides'.
//
// Only a provider whose edit lost to a newer one says the part was
// replaced, on the side that lost it.

// joined is the providers part of local and remote joined: mix holds it,
// in local's other parts. fromThere is that something of remote's is in
// it, lostHere that an edit made here gave way to one made there, and
// lostThere the other way.
type joined struct {
	mix                 backup.Bundle
	fromThere           bool
	lostHere, lostThere bool
}

// joinProviders joins the providers part of local and remote, changed on
// both sides since base. hereAt is when it was changed here and thereAt
// there, for what has no edit time of its own. own is the fields kept on
// this computer, left out of what is compared.
func joinProviders(base, local, remote backup.Bundle, own map[string]bool, hereAt, thereAt time.Time) joined {
	j := joined{mix: local}
	newer := hereAt.After(thereAt)

	// providers: by the user's edits
	same := func(a, b provider.Provider) bool { return sameJSON(comparedProvider(a, own), comparedProvider(b, own)) }
	edited := func(b, x *provider.Provider) bool {
		if b == nil || x == nil {
			return (b == nil) != (x == nil)
		}
		// A local-only model pick advances Edited without changing
		// anything shared. It must not win over a remote rename.
		return !b.Edited.Equal(x.Edited) && !same(*b, *x)
	}
	j.mix.Providers = joinItems(base.Providers, local.Providers, remote.Providers, func(p provider.Provider) string { return p.ID },
		func(b, l, r *provider.Provider) (*provider.Provider, bool) {
			eh, et := edited(b, l), edited(b, r)
			switch {
			case eh && !et:
				return l, false
			case et && !eh:
				return r, true
			case eh && et:
				if l != nil && r != nil && same(*l, *r) {
					return l, false
				}
				ht, tt := hereAt, thereAt
				if l != nil {
					ht = l.Edited
				}
				if r != nil {
					tt = r.Edited
				}
				if ht.After(tt) {
					j.lostThere = true
					return l, false
				}
				j.lostHere = true
				return r, true
			}
			// edited on neither side: magpie's own changes, the server's
			// first
			if differs(b, r, same) {
				return r, true
			}
			return l, false
		}, &j.fromThere)

	// the rest: by what changed on each side
	j.mix.Groups = joinChanged(syncedGroups(base.Groups), syncedGroups(local.Groups), syncedGroups(remote.Groups), func(g provider.Group) string { return g.ID }, newer, &j)
	j.mix.Searches = joinPtr(base.Searches, local.Searches, remote.Searches, func(a provider.SearchAPI) string { return a.Vendor }, newer, &j)
	j.mix.Proxies = joinPtr(base.Proxies, local.Proxies, remote.Proxies, func(p settings.NamedProxy) string { return p.ID }, newer, &j)
	j.mix.Plugins = joinPtr(base.Plugins, local.Plugins, remote.Plugins, func(e plugin.Entry) string { return plugin.Name(e.Spec) }, newer, &j)
	j.mix.Order = joinWhole(base.Order, local.Order, remote.Order, newer, &j)
	j.mix.GroupOrder = joinWhole(base.GroupOrder, local.GroupOrder, remote.GroupOrder, newer, &j)
	j.mix.AutoGroups = joinAutoGroups(base.AutoGroups, local.AutoGroups, remote.AutoGroups, newer, &j)

	// icons: both sides', this computer's on a name both have
	icons := maps.Clone(remote.Icons)
	for name, data := range local.Icons {
		if icons == nil {
			icons = map[string][]byte{}
		}
		icons[name] = data
	}
	if len(icons) > len(local.Icons) {
		j.fromThere = true
	}
	j.mix.Icons = icons
	return j
}

// comparedProvider is p as a sync compares it: this computer's own fields
// and its edit time left out (syncedProviders).
func comparedProvider(p provider.Provider, own map[string]bool) provider.Provider {
	if own[settingsOwn] {
		p = provider.WithoutSettings(p)
	}
	return syncedProviders([]provider.Provider{p})[0]
}

// joinItems joins l and r, lists of items by id, against b. pick says
// which of an item's copies stays (nil: none, it was removed) and whether
// that is r's; fromThere is set when an item is taken from r that differs
// from l's. The items go in r's order, l's that r lacks after the one
// before them.
func joinItems[T any](b, l, r []T, id func(T) string, pick func(b, l, r *T) (*T, bool), fromThere *bool) []T {
	index := func(xs []T) map[string]*T {
		m := make(map[string]*T, len(xs))
		for i := range xs {
			m[id(xs[i])] = &xs[i]
		}
		return m
	}
	bs, ls, rs := index(b), index(l), index(r)
	ids := make([]string, 0, len(r)+len(l))
	for _, x := range r {
		ids = append(ids, id(x))
	}
	at := 0
	for _, x := range l {
		k := id(x)
		if i := slices.Index(ids, k); i >= 0 {
			at = i + 1
			continue
		}
		ids = slices.Insert(ids, at, k)
		at++
	}
	out := []T{}
	for _, k := range ids {
		got, theirs := pick(bs[k], ls[k], rs[k])
		if theirs && !sameOrBothNil(got, ls[k]) {
			*fromThere = true
		}
		if got != nil {
			out = append(out, *got)
		}
	}
	if len(out) == 0 && l == nil && r == nil {
		return nil // as neither side has it
	}
	return out
}

// joinChanged is joinItems for items with no edit time: one changed on one
// side only is that side's, one changed on both joined field by field
// (merged), and whole by the part's time where the fields don't read.
func joinChanged[T any](b, l, r []T, id func(T) string, newer bool, j *joined) []T {
	same := func(x, y T) bool { return sameJSON(x, y) }
	return joinItems(b, l, r, id, func(bp, lp, rp *T) (*T, bool) {
		lc, rc := differs(bp, lp, same), differs(bp, rp, same)
		switch {
		case !rc:
			return lp, false
		case !lc:
			return rp, true
		case !differs(lp, rp, same):
			return lp, false
		}
		if m, ok := merged(bp, lp, rp, newer); ok {
			return &m, true
		}
		if newer {
			return lp, false
		}
		return rp, true
	}, &j.fromThere)
}

// merged joins an item changed on both sides field by field, against the
// base: a field one side left as the base has is the other side's, a
// field both changed the newer side's, one neither changed as it is
// (#8769: a member added there and a rate limit set here stand together).
// It says false when the item isn't there on all three sides or its
// fields don't read as the same shape, and the caller keeps the whole
// item by the part's time then: a merge that can't read its fields says
// nothing, it never empties one.
func merged[T any](b, l, r *T, newer bool) (out T, ok bool) {
	if b == nil || l == nil || r == nil {
		return out, false
	}
	m, ok := mergedJSON(*b, *l, *r, newer)
	if !ok {
		return out, false
	}
	data, err := json.Marshal(m)
	if err != nil {
		return out, false
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, false
	}
	return out, true
}

// mergedJSON is mergedVal over the three items' JSON, numbers kept as
// they were written. False when one of the three doesn't read as JSON.
func mergedJSON(b, l, r any, newer bool) (any, bool) {
	read := func(x any) (any, bool) {
		data, err := json.Marshal(x)
		if err != nil {
			return nil, false
		}
		var v any
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			return nil, false
		}
		return v, true
	}
	bv, bok := read(b)
	lv, lok := read(l)
	rv, rok := read(r)
	if !bok || !lok || !rok {
		return nil, false
	}
	return mergedVal(bv, lv, rv, newer), true
}

// mergedVal is the three values joined: a value one side left as the base
// has is the other side's, a value both changed the newer side's, a value
// neither changed as it is. An object joins field by field, a list or a
// word, a number or a true/false changes whole.
func mergedVal(b, l, r any, newer bool) any {
	switch {
	case sameVal(l, r):
		return l
	case sameVal(l, b):
		return r
	case sameVal(r, b):
		return l
	}
	bo, bObj := b.(map[string]any)
	lo, lObj := l.(map[string]any)
	ro, rObj := r.(map[string]any)
	if !bObj || !lObj || !rObj {
		if newer {
			return l
		}
		return r
	}
	keys := make(map[string]bool, len(bo)+len(lo)+len(ro))
	for k := range bo {
		keys[k] = true
	}
	for k := range lo {
		keys[k] = true
	}
	for k := range ro {
		keys[k] = true
	}
	out := make(map[string]any, len(keys))
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		bv := bo[k]
		lv, inL := lo[k]
		rv, inR := ro[k]
		switch {
		case inL && inR:
			out[k] = mergedVal(bv, lv, rv, newer)
		case inL:
			if _, was := bo[k]; !was || !sameVal(lv, bv) && newer {
				out[k] = lv // added here, or changed here and both changed
			}
			// was there and the server's copy dropped it, unchanged here:
			// it stays dropped
		case inR:
			if _, was := bo[k]; !was || !sameVal(rv, bv) && !newer {
				out[k] = rv // added there, or changed there and both changed
			}
		}
	}
	return out
}

// sameVal is whether two read values are the same.
func sameVal(a, b any) bool {
	return reflect.DeepEqual(a, b)
}

// joinPtr is joinChanged for a list that may be missing (nil).
func joinPtr[T any](b, l, r *[]T, id func(T) string, newer bool, j *joined) *[]T {
	if l == nil && r == nil {
		return nil
	}
	var bs, ls, rs []T
	if b != nil {
		bs = *b
	}
	if l != nil {
		ls = *l
	}
	if r != nil {
		rs = *r
	}
	out := joinChanged(bs, ls, rs, id, newer, j)
	return &out
}

// joinWhole joins an order: the side that changed it, or the newer side's
// when both did.
func joinWhole(b, l, r []string, newer bool, j *joined) []string {
	switch {
	case slices.Equal(b, r), slices.Equal(l, r):
		return l
	case slices.Equal(b, l), !newer:
		j.fromThere = true
		return r
	}
	return l
}

// joinAutoGroups is joinWhole for the choices about found groups. None
// on a side is a magpie before them, which says nothing: the other
// side's stand. Both changed, they join field by field (merged), the
// newer side's whole when the fields don't read.
func joinAutoGroups(b, l, r *provider.AutoGroupChoices, newer bool, j *joined) *provider.AutoGroupChoices {
	switch {
	case r == nil:
		return l
	case l == nil:
		j.fromThere = true
		return r
	case sameJSON(*l, *r) || b != nil && sameJSON(*b, *r):
		return l
	case b != nil && sameJSON(*b, *l):
		j.fromThere = true
		return r
	}
	if m, ok := merged(b, l, r, newer); ok {
		if !sameJSON(m, *l) {
			j.fromThere = true
		}
		return &m
	}
	if !newer {
		j.fromThere = true
		return r
	}
	return l
}

// differs is whether x is changed from b: there on one side only, or
// there on both and not the same.
func differs[T any](b, x *T, same func(T, T) bool) bool {
	if b == nil || x == nil {
		return (b == nil) != (x == nil)
	}
	return !same(*b, *x)
}

func sameOrBothNil[T any](x, y *T) bool {
	return !differs(x, y, func(a, b T) bool { return sameJSON(a, b) })
}

// sameJSON is whether a and b marshal the same.
func sameJSON(a, b any) bool {
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && bytes.Equal(x, y)
}

// lastSeen is the server's file as the last sync left it: what a part
// changed on both sides is joined against. False when it isn't kept, or
// isn't the file the state's hashes are of (a blind write went over it).
func lastSeen(c Config, st *state, prev map[string]bool) (backup.Bundle, bool) {
	data := cached(st.Sum)
	if data == nil || st.Remote == nil {
		return backup.Bundle{}, false
	}
	b, err := backup.Open(data, c.Passphrase)
	if err != nil || hashesOwn(b, prev)["providers"] != st.Remote["providers"] {
		return backup.Bundle{}, false
	}
	return b, true
}

// withProvidersOf is b with from's providers part, keys marker included:
// what a join brings in here.
func withProvidersOf(b, from backup.Bundle) backup.Bundle {
	b.Providers, b.Icons, b.Groups, b.Searches = from.Providers, from.Icons, from.Groups, from.Searches
	b.Order, b.GroupOrder, b.Plugins, b.Proxies = from.Order, from.GroupOrder, from.Plugins, from.Proxies
	b.AutoGroups = from.AutoGroups
	b.ProvidersKeys, b.Keys = from.ProvidersKeys, b.Keys || providersKeys(from)
	return b
}
