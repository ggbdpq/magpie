package davsync

import (
	"bytes"
	"encoding/json"
	"maps"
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
//     side only is that side's, removed included; one changed on both
//     goes by the part's time, as the whole part did;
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
// side only is that side's, one changed on both this computer's when
// newer, else the server's.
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
		case newer:
			return lp, false
		}
		return rp, true
	}, &j.fromThere)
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
// side's stand.
func joinAutoGroups(b, l, r *provider.AutoGroupChoices, newer bool, j *joined) *provider.AutoGroupChoices {
	switch {
	case r == nil:
		return l
	case l == nil:
		j.fromThere = true
		return r
	case sameJSON(*l, *r) || b != nil && sameJSON(*b, *r):
		return l
	case b != nil && sameJSON(*b, *l), !newer:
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
func lastSeen(c Config, st *state, prev map[string]bool, parts ...string) (backup.Bundle, bool) {
	data := cached(st.Sum)
	if data == nil || st.Remote == nil {
		return backup.Bundle{}, false
	}
	b, err := backup.Open(data, c.Passphrase)
	if err != nil {
		return backup.Bundle{}, false
	}
	h := hashesOwn(b, prev)
	for _, p := range parts {
		if h[p] != st.Remote[p] {
			return backup.Bundle{}, false
		}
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

// withSettingsOf is b with from's settings part, keys marker included:
// what a join brings in here.
func withSettingsOf(b, from backup.Bundle) backup.Bundle {
	b.Settings, b.GatewayKeys, b.AccountGroups = from.Settings, from.GatewayKeys, from.AccountGroups
	b.SettingsKeys = from.SettingsKeys
	b.Keys = b.Keys || from.Keys || (from.SettingsKeys != nil && *from.SettingsKeys)
	return b
}

// settingsCredentials are the settings.json keys a bundle sent without its
// keys never carries (backup.Collect strips them): a side that sent none
// cannot have changed them, so its missing ones are no deletion and no
// value there — the keyed side's stand, as take keeps the server's for
// such an upload. A keyed side's absent one is a clearing, and goes to
// the others as one.
var settingsCredentials = map[string]bool{
	"lanKey": true, "lanKeyId": true, "githubToken": true, "barkKey": true,
	"telegramToken": true, "telegramChat": true, "discordWebhook": true,
	"pushoverToken": true, "pushoverUser": true,
	"dingtalkWebhook": true, "dingtalkSecret": true,
}

// joinSettings joins the settings part changed on both sides key by key
// against the server's file as the last sync left it (base), as providers
// are joined item by item (#8844): a key one side alone changed is that
// side's, one both changed the newer side's, and one neither changed
// stands. Absence counts as a change only against a base that had the
// key: a false default is left out of settings.json, so a machine that
// never turned a switch on does not delete one turned on elsewhere, while
// its explicit return to the default still goes to the others as the
// deletion it is. The named key store and the account groups are not keys
// of their own: the newer side's go whole, as they always did. When a
// side holds no settings of its own, or its keys can't be read as them,
// the settings go whole to the newer side, as without a base.
func joinSettings(base, local, remote backup.Bundle, newer bool) joined {
	j := joined{mix: local}
	lk := local.Keys || (local.SettingsKeys != nil && *local.SettingsKeys)
	rk := remote.Keys || (remote.SettingsKeys != nil && *remote.SettingsKeys)
	// the named key store and the account groups go whole with the part's
	// newer side
	if newer {
		j.mix.GatewayKeys, j.mix.AccountGroups = local.GatewayKeys, local.AccountGroups
	} else {
		if !sameJSON(local.GatewayKeys, remote.GatewayKeys) || !sameJSON(local.AccountGroups, remote.AccountGroups) {
			j.fromThere = true
		}
		j.mix.GatewayKeys, j.mix.AccountGroups = remote.GatewayKeys, remote.AccountGroups
	}
	whole := func() {
		if !newer {
			if remote.Settings != nil && !sameJSON(local.Settings, remote.Settings) {
				j.fromThere = true
			}
			j.mix.Settings = remote.Settings
		}
	}
	if local.Settings == nil || remote.Settings == nil {
		whole()
		return j
	}
	bm := map[string]json.RawMessage{}
	if base.Settings != nil {
		bm, _ = settingsKeys(*base.Settings)
	}
	lm, lok := settingsKeys(*local.Settings)
	rm, rok := settingsKeys(*remote.Settings)
	if !lok || !rok {
		whole()
		return j
	}
	// the collector's headers are credentials of the endpoint they were
	// sent with: a side sent without keys is read without them, its
	// endpoint alone
	nb, nl, nr := bm, lm, rm
	if !lk || !rk {
		nb, nl, nr = otelWithoutHeaders(bm), otelWithoutHeaders(lm), otelWithoutHeaders(rm)
	}
	out := make(map[string]json.RawMessage, len(lm)+len(rm))
	seen := map[string]bool{}
	for _, m := range []map[string]json.RawMessage{bm, lm, rm} {
		for k := range m {
			seen[k] = true
		}
	}
	for k := range seen {
		lv, lhas := lm[k] // absent: no value and no say
		rv, rhas := rm[k]
		var lc, rc bool
		switch {
		case k == "otel" && (!lk || !rk):
			lc, rc = settingsKeyChanged(nb, nl, k), settingsKeyChanged(nb, nr, k)
		case settingsCredentials[k]:
			// a side sent without its keys cannot have changed its
			// credentials: its missing ones are no deletion there
			lc, rc = lk && settingsKeyChanged(bm, lm, k), rk && settingsKeyChanged(bm, rm, k)
		default:
			lc, rc = settingsKeyChanged(bm, lm, k), settingsKeyChanged(bm, rm, k)
		}
		fromThere := false
		switch {
		case lc && rc && lhas == rhas && (!lhas || bytes.Equal(lv, rv)):
			if lhas { // both changed to the same: take it once
				out[k] = lv
			}
		case lc && rc && newer:
			if lhas {
				out[k] = lv
			}
			j.lostThere = true
		case lc && rc:
			if rhas {
				out[k] = rv
			}
			j.lostHere = true
			fromThere = true
		case rc:
			if rhas {
				out[k] = rv
			}
			fromThere = true
		case settingsCredentials[k] && !lk && rk:
			// this side sent no credentials: the other side's stand
			if rhas {
				out[k] = rv
			}
			fromThere = true
		default:
			if lhas {
				out[k] = lv
			}
		}
		if fromThere && (lhas != rhas || lhas && !bytes.Equal(lv, rv)) {
			j.fromThere = true
		}
	}
	data, err := json.Marshal(out)
	if err == nil {
		var s settings.Settings
		if err = json.Unmarshal(data, &s); err == nil {
			j.mix.Settings = &s
			return j
		}
	}
	// the joined keys don't read back as settings: the newer side's go
	// whole, as without a base
	whole()
	return j
}

// settingsKeys is s as its JSON keys: what joining the settings part key
// by key compares. False when they can't be had.
func settingsKeys(s settings.Settings) (map[string]json.RawMessage, bool) {
	data, err := json.Marshal(s)
	if err != nil {
		return nil, false
	}
	m := map[string]json.RawMessage{}
	if json.Unmarshal(data, &m) != nil {
		return nil, false
	}
	return m, true
}

// settingsKeyChanged is whether m's value of a settings.json key differs
// from the base's, absence counted: a key gone is a change when the base
// had it, never on its own.
func settingsKeyChanged(bm, m map[string]json.RawMessage, k string) bool {
	bv, bok := bm[k]
	mv, mok := m[k]
	if bok != mok {
		return true
	}
	return bok && !bytes.Equal(bv, mv)
}

// otelWithoutHeaders is m with the collector's headers taken out of its
// otel key, its fields read as keys to compare by: what a bundle sent
// without its keys says of the collector, its endpoint alone — the
// headers' key goes with the server it was sent to (take's).
func otelWithoutHeaders(m map[string]json.RawMessage) map[string]json.RawMessage {
	v, ok := m["otel"]
	if !ok {
		return m
	}
	var o map[string]json.RawMessage
	if json.Unmarshal(v, &o) != nil {
		return m
	}
	delete(o, "headers")
	w, err := json.Marshal(o)
	if err != nil {
		return m
	}
	out := maps.Clone(m)
	out["otel"] = w
	return out
}
