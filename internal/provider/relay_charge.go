package provider

// A relay's own charge for each call (#8454 on X): a relay built on
// new-api bills per call in layers magpie cannot rebuild from one rate —
// a per-model ratio, cache ratios and a group ratio, and a key in its
// auto group is routed per call to a group of its own. The relay deducts
// what the call cost from the key's balance and tells it to the key
// itself: GET /api/log/token with the key lists the key's calls with
// their quota, each named by the request id the reply's
// X-Oneapi-Request-Id carried, and GET /api/status tells how many quota
// units a dollar is (quota_per_unit). A provider set to RelayCharge
// prices each call at its own quota over that, in place of the official
// price times one rate.
//
// The read is never on a request's path: KeepRelayChargesRead asks each
// relay in the background every few minutes, and pricing looks the last
// reading up. A call not read yet, or one whose relay read failed with
// nothing read before, is unmatched and prices as it did before — the
// official price's estimate, never 0 — and the read's error is kept for
// the editor to say why.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// relayLogQuery is new-api's query for the key's own calls with their
// charge (TokenAuthReadOnly: asked with the key, no access token),
// relayStatusQuery its query for the quota unit (data.quota_per_unit).
const (
	relayLogQuery    = "/api/log/token"
	relayStatusQuery = "/api/status"
)

// relayChargeTick is how often the loop reads every relay set to
// RelayCharge: the charge of a call made since the last read is told at
// this one's.
const relayChargeTick = 5 * time.Minute

// relayChargeReadTimeout is how long one query may take.
const relayChargeReadTimeout = 20 * time.Second

// relayLogCap is how much of a log reply is read: a thousand entries have
// come back under a megabyte.
const relayLogCap = 8 << 20

// readsRelayCharges says p's calls are priced at what its relay deducted:
// a provider of API keys set to RelayCharge.
func readsRelayCharges(p Provider) bool {
	return p.RelayCharge && p.Account == nil && !p.Off && !p.Hidden
}

// relayChargeOrigin is where p's relay is asked: the origin its balance is
// read at when it has one — the panel the log is served by — else of the
// first base it names. "" for a host never asked (this computer, a
// vendor's own).
func relayChargeOrigin(p Provider) string {
	if u, _ := BalanceQuery(p); u != "" {
		if pu, err := url.Parse(strings.TrimSpace(u)); err == nil && pu.Host != "" && !notProbed(pu.Hostname()) {
			return pu.Scheme + "://" + strings.ToLower(pu.Host)
		}
	}
	if origins := probeOrigins(p); len(origins) > 0 {
		return origins[0]
	}
	return ""
}

// relayCharges is what the relays said, kept for pricing to look up. units
// is each provider's quota per USD; m is each call's charge in quota
// units, by provider id, key id in lower case and request id; errs is what
// went wrong at a provider's (or one of its keys') last read, with the key
// masked. digest names the lot, for caches of costs to be built again when
// a read changes it.
var relayCharges = struct {
	sync.Mutex
	units  map[string]float64
	m      map[relayChargeKey]float64
	errs   map[string]string
	path   string
	digest string
}{}

// relayChargeKey is one call's place in the store.
type relayChargeKey struct{ provider, key, request string }

// relayChargesPath is the file the store is kept in, beside providers.json.
func relayChargesPath() string { return filepath.Join(filepath.Dir(Path()), "relay-charges.json") }

// relayChargesStored is the store as it is written and read back.
type relayChargesStored struct {
	Units   map[string]float64                       `json:"units,omitempty"`
	Charges map[string]map[string]map[string]float64 `json:"charges,omitempty"`
	Errs    map[string]string                        `json:"errs,omitempty"`
}

// relayChargesLocked is the store, read from the file the first time (and
// again for another config folder); a file that can't be read or doesn't
// parse is nothing read yet. The caller holds relayCharges.
func relayChargesLocked() {
	if relayCharges.units != nil && relayCharges.path == relayChargesPath() {
		return
	}
	relayCharges.units, relayCharges.m, relayCharges.errs = map[string]float64{}, map[relayChargeKey]float64{}, map[string]string{}
	relayCharges.path = relayChargesPath()
	if b, err := os.ReadFile(relayCharges.path); err == nil {
		var saved relayChargesStored
		if json.Unmarshal(b, &saved) == nil {
			for id, unit := range saved.Units {
				if unit > 0 {
					relayCharges.units[id] = unit
				}
			}
			for id, keys := range saved.Charges {
				for k, calls := range keys {
					for rid, quota := range calls {
						if rid != "" && quota >= 0 {
							relayCharges.m[relayChargeKey{id, k, rid}] = quota
						}
					}
				}
			}
			for k, e := range saved.Errs {
				relayCharges.errs[k] = e
			}
		}
	}
	relayCharges.digest = relayChargesDigestLocked()
}

// saveRelayChargesLocked writes the store and names it anew. The caller
// holds relayCharges.
func saveRelayChargesLocked() {
	saved := relayChargesStored{Units: relayCharges.units, Errs: relayCharges.errs, Charges: map[string]map[string]map[string]float64{}}
	for k, quota := range relayCharges.m {
		keys := saved.Charges[k.provider]
		if keys == nil {
			keys = map[string]map[string]float64{}
			saved.Charges[k.provider] = keys
		}
		calls := keys[k.key]
		if calls == nil {
			calls = map[string]float64{}
			keys[k.key] = calls
		}
		calls[k.request] = quota
	}
	b, err := json.Marshal(saved)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(relayChargesPath()), 0o700)
	_ = writeFileAtomic(relayChargesPath(), b)
	relayCharges.digest = relayChargesDigestLocked()
}

// relayChargesDigestLocked names what the store says, for caches of priced
// views to be built again when a read changes it. The caller holds
// relayCharges.
func relayChargesDigestLocked() string {
	if len(relayCharges.m) == 0 && len(relayCharges.errs) == 0 {
		return ""
	}
	ks := make([]string, 0, len(relayCharges.m)+len(relayCharges.units)+len(relayCharges.errs))
	for k, quota := range relayCharges.m {
		ks = append(ks, k.provider+" "+k.key+" "+k.request+"="+strconv.FormatFloat(quota, 'g', -1, 64))
	}
	for id, unit := range relayCharges.units {
		ks = append(ks, id+" unit="+strconv.FormatFloat(unit, 'g', -1, 64))
	}
	for k, e := range relayCharges.errs {
		ks = append(ks, k+" err="+e)
	}
	slices.Sort(ks)
	sum := sha256.Sum256([]byte(strings.Join(ks, ";")))
	return "|charges:" + hex.EncodeToString(sum[:8])
}

// ChargesKey is what the relay charges read so far are named by, for a
// cache of costs to be built again when one changes: a read that found
// nothing new leaves it as it was.
func ChargesKey() string {
	relayCharges.Lock()
	defer relayCharges.Unlock()
	relayChargesLocked()
	return relayCharges.digest
}

// RelayChargeCost is what the relay deducted for the call providerID's key
// keyID sent and its reply named requestID, in USD, and whether it is
// known. Unknown — nothing read yet, the unit not told, the call not in
// the key's last thousand — prices as it did before.
func RelayChargeCost(providerID, keyID, requestID string) (float64, bool) {
	if !relayChargeAny.Load() || providerID == "" || keyID == "" || requestID == "" {
		return 0, false
	}
	relayCharges.Lock()
	defer relayCharges.Unlock()
	relayChargesLocked()
	unit := relayCharges.units[providerID]
	if unit <= 0 {
		return 0, false
	}
	quota, ok := relayCharges.m[relayChargeKey{providerID, strings.ToLower(keyID), requestID}]
	if !ok {
		return 0, false
	}
	return quota / unit, true
}

// ChargeErr is what went wrong at the last read of the charges providerID
// asks its keys for — one key's read by its id, the provider's (the unit,
// the panel itself) by "" — "" when the last read said nothing.
func ChargeErr(providerID, keyID string) string {
	relayCharges.Lock()
	defer relayCharges.Unlock()
	relayChargesLocked()
	return relayCharges.errs[chargeErrKey(providerID, keyID)]
}

// chargeErrKey is errs' key for a provider's, or one key's, read.
func chargeErrKey(providerID, keyID string) string {
	if keyID == "" {
		return providerID
	}
	return providerID + " " + strings.ToLower(keyID)
}

// relayChargeAny says a provider is set to RelayCharge, so pricing looks
// charges up: off, a page's every row is spared the look.
var relayChargeAny atomic.Bool

// RelayChargesAsked says a provider is set to RelayCharge: pricing asks
// RelayChargeCost for each call's charge. Off, it asks nothing.
func RelayChargesAsked() bool { return relayChargeAny.Load() }

// refreshRelayChargeGate sets relayChargeAny by what is saved now.
func refreshRelayChargeGate() {
	relayChargeAny.Store(slices.ContainsFunc(All(), readsRelayCharges))
}

// relayLogEntry is the part of a log entry read: the call it names and what
// the relay charged for it, in quota units.
type relayLogEntry struct {
	RequestID string  `json:"request_id"`
	Quota     float64 `json:"quota"`
}

// relayLogReply is the part of new-api's reply read.
type relayLogReply struct {
	Data []relayLogEntry `json:"data"`
}

// parseRelayLog is the key's calls in a reply of the log query; an error
// for anything else.
func parseRelayLog(b []byte) ([]relayLogEntry, error) {
	var r relayLogReply
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("not a new-api log reply: %w", err)
	}
	if r.Data == nil {
		return nil, errors.New("the reply has no log")
	}
	var out []relayLogEntry
	for _, e := range r.Data {
		if e.RequestID == "" || math.IsNaN(e.Quota) || math.IsInf(e.Quota, 0) || e.Quota < 0 {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// relayStatusReply is the part of new-api's status reply read.
type relayStatusReply struct {
	Data struct {
		QuotaPerUnit float64 `json:"quota_per_unit"`
	} `json:"data"`
}

// parseRelayUnit is the quota unit in a reply of the status query; an
// error for anything else.
func parseRelayUnit(b []byte) (float64, error) {
	var r relayStatusReply
	if err := json.Unmarshal(b, &r); err != nil {
		return 0, fmt.Errorf("not a new-api status reply: %w", err)
	}
	if r.Data.QuotaPerUnit <= 0 || math.IsNaN(r.Data.QuotaPerUnit) || math.IsInf(r.Data.QuotaPerUnit, 0) {
		return 0, errors.New("the reply has no quota unit")
	}
	return r.Data.QuotaPerUnit, nil
}

// askRelayLog asks origin's log query with the key: the key's calls,
// newest first.
func askRelayLog(ctx context.Context, p Provider, origin string) ([]relayLogEntry, error) {
	b, err := askRelay(ctx, p, origin, relayLogQuery, relayLogCap)
	if err != nil {
		return nil, err
	}
	return parseRelayLog(b)
}

// askRelayUnit asks origin's status query for the quota unit.
func askRelayUnit(ctx context.Context, p Provider, origin string) (float64, error) {
	b, err := askRelay(ctx, p, origin, relayStatusQuery, 64<<10)
	if err != nil {
		return 0, err
	}
	return parseRelayUnit(b)
}

// askRelay asks origin's query with p's key, as a chat request carries it.
func askRelay(ctx context.Context, p Provider, origin, query string, capBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(p.Via(ctx), relayChargeReadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+query, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range AuthHeaders(p, Chat) {
		req.Header.Set(k, v)
	}
	for k, v := range p.SentHeaders(ctx) {
		req.Header.Set(k, withBalanceKey(v, p.Key, false))
	}
	req.Header.Set("Accept", "application/json")
	res, err := Keyed(http.DefaultClient).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, capBytes))
	if res.StatusCode >= 300 {
		return nil, errors.New(res.Status)
	}
	return b, nil
}

// readRelayCharges reads every relay set to RelayCharge, one key after
// another, and keeps what each answered. A failed read keeps what was read
// before, and what went wrong is kept for the editor to say why.
func readRelayCharges(ctx context.Context) {
	for _, p := range All() {
		if !readsRelayCharges(p) {
			continue
		}
		origin := relayChargeOrigin(p)
		if origin == "" {
			continue
		}
		keys := []string{p.Key}
		for _, k := range p.Keys {
			if !k.Off && k.Key != "" && k.Key != p.Key {
				keys = append(keys, k.Key)
			}
		}
		unit, unitErr := askRelayUnit(ctx, p, origin)
		for _, k := range keys {
			if k == "" {
				continue
			}
			if ctx.Err() != nil {
				return
			}
			entries, err := askRelayLog(ctx, p.withKey(k), origin)
			relayCharges.Lock()
			relayChargesLocked()
			ek := chargeErrKey(p.ID, keyID(k))
			switch {
			case unitErr != nil:
				relayCharges.errs[p.ID] = maskKey(p.Key, unitErr.Error())
			case err != nil:
				relayCharges.errs[ek] = maskKey(k, err.Error())
			default:
				delete(relayCharges.errs, ek)
				delete(relayCharges.errs, p.ID)
			}
			if err == nil {
				if unitErr == nil {
					relayCharges.units[p.ID] = unit
				}
				for _, e := range entries {
					relayCharges.m[relayChargeKey{p.ID, strings.ToLower(keyID(k)), e.RequestID}] = e.Quota
				}
			}
			saveRelayChargesLocked()
			relayCharges.Unlock()
		}
	}
	refreshRelayChargeGate()
}

// maskKey keeps the key out of what a read said of itself.
func maskKey(key, s string) string {
	return strings.ReplaceAll(s, key, Mask(key))
}

// withKey is p asking as the key k.
func (p Provider) withKey(k string) Provider {
	q := p
	q.Key = k
	return q
}

// KeepRelayChargesRead reads the charges of every relay set to RelayCharge
// when the magpie serving the gateway starts and again every few minutes,
// until ctx ends. A read asked for sooner (ReadRelayChargesSoon) comes at
// once.
func KeepRelayChargesRead(ctx context.Context) {
	refreshRelayChargeGate()
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-relayChargesPoke:
		}
		readRelayCharges(ctx)
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
		t.Reset(relayChargeTick)
	}
}

// relayChargesPoke wakes KeepRelayChargesRead before its next tick.
var relayChargesPoke = make(chan struct{}, 1)

// ReadRelayChargesSoon has the relays read now, not at the loop's next
// tick: RelayCharge just turned on, or a page asking for the charges it
// prices at.
func ReadRelayChargesSoon() {
	select {
	case relayChargesPoke <- struct{}{}:
	default:
	}
}

// SetRelayChargeForTest installs a charge as if read — err, when not "",
// as the read's saying why — for tests of the pages that price by it. The
// restore empties the store again.
func SetRelayChargeForTest(providerID, keyID, requestID string, quota, perUnit float64, err string) func() {
	relayCharges.Lock()
	defer relayCharges.Unlock()
	relayCharges.units, relayCharges.m, relayCharges.errs = map[string]float64{}, map[relayChargeKey]float64{}, map[string]string{}
	relayCharges.path = relayChargesPath()
	relayCharges.units[providerID] = perUnit
	relayCharges.m[relayChargeKey{providerID, strings.ToLower(keyID), requestID}] = quota
	if err != "" {
		relayCharges.errs[providerID] = err
	}
	relayCharges.digest = relayChargesDigestLocked()
	relayChargeAny.Store(true)
	return func() {
		relayCharges.Lock()
		defer relayCharges.Unlock()
		relayCharges.units, relayCharges.m, relayCharges.errs = map[string]float64{}, map[relayChargeKey]float64{}, map[string]string{}
		relayCharges.path = ""
		relayCharges.digest = ""
		relayChargeAny.Store(false)
	}
}
