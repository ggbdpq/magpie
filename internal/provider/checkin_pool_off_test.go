package provider

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

// Stopping an account for a while (provider pool --for, the GUI's off
// until: SetLoginOffFor) takes it out of routing, and its daily check-in
// went on being skipped with it (#9817): the stop ends by itself
// (KeepTimedOffWoken), so the days it is out cost it its check-ins. The
// check-in reaches a stopped-for-a-while account again, and still leaves
// alone one off with no time (the user's own, bob) and one the user left
// out of the daily check-in (#1902, carl), and the loop still asks nothing
// of a provider switched off (as it was).
func TestTimedOffStillCheckedIn(t *testing.T) {
	bun := testenv.Bun(t)
	t.Setenv("MAGPIE_BUN", bun)
	// the fake plugin declares its check-in hook only with FAKE_CHECKIN
	// set, or its listing says checkin: false; the vendor's answer is
	// stubbed below, so the hook itself never runs
	t.Setenv("FAKE_CHECKIN", filepath.Join(t.TempDir(), "fake-checkins"))
	claudeHome(t)
	t.Cleanup(plugin.Settle)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	var keys = map[string]string{}
	for _, who := range []string{"ann", "bob", "carl"} {
		key, err := plugin.Import(ctx, "fakeco", map[string]any{
			"type": "oauth", "refresh": who, "access": "a", "expires": 9e15, "accountId": who,
		})
		if err != nil {
			t.Fatal(err)
		}
		keys[who] = key
	}
	var pp plugin.Provider
	for _, x := range plugin.Cached() {
		if x.ID == "fakeco" {
			pp = x
		}
	}
	if pp.ID == "" || len(pp.Accounts) != 3 {
		t.Fatalf("fakeco's accounts: %+v", pp)
	}

	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC) // 10:00 Beijing
	holdOffClock(t, &now)

	// the pool stops ann for a day: off as any account is, with the time
	// it is used again kept with it; the user turns bob off for good: no
	// time kept
	until := now.Add(24 * time.Hour)
	if err := SetLoginOffFor("plugin:fakeco", "ann", until); err != nil {
		t.Fatal(err)
	}
	if err := SetLoginOn("plugin:fakeco", "bob", false); err != nil {
		t.Fatal(err)
	}
	if s := savedOf(t, "plugin:fakeco", "ann"); s.On || s.OffUntil != until.UTC().Format(time.RFC3339) {
		t.Fatalf("stopped for a while: %+v", s)
	}
	if s := savedOf(t, "plugin:fakeco", "bob"); s.On || s.OffUntil != "" {
		t.Fatalf("off by hand: %+v", s)
	}

	// carl the user leaves out of the daily check-in (#1902)
	if err := settings.EditCheckinOff(func(off []string) []string {
		return append(off, pluginCheckinKey("fakeco", keys["carl"]))
	}); err != nil {
		t.Fatal(err)
	}

	// the vendor's answer is not what this asks: it answers claimed at once
	asked := map[string]int{}
	old := pluginAccountCheckin
	pluginAccountCheckin = func(_ context.Context, _ string, account string) (plugin.Checkin, error) {
		asked[account]++
		return plugin.Checkin{Outcome: "claimed", Credit: 1}, nil
	}
	t.Cleanup(func() { pluginAccountCheckin = old })

	var p pluginCheckinProvider
	for _, x := range pluginCheckinProviders() {
		if x.ID == "fakeco" {
			p = x
		}
	}
	if p.ID == "" || len(p.accounts) != 3 {
		t.Fatalf("fakeco among the check-ins: %+v", p)
	}
	c := p.checkiner(func() time.Time { return now })

	// a provider switched off: the loop leaves it, ann's stop
	// notwithstanding (as it was)
	if err := Save(Provider{ID: PluginID("fakeco"), Off: true}); err != nil {
		t.Fatal(err)
	}
	if rs := c.checkinNow(ctx, false); len(rs) != 0 {
		t.Fatalf("a provider switched off: the loop asked %+v", rs)
	}

	// the provider on again: the loop checks ann in, stopped for a while
	// and all, and none of bob (off for good) or carl (#1902)
	if err := Save(Provider{ID: PluginID("fakeco"), Off: false}); err != nil {
		t.Fatal(err)
	}
	rs := c.checkinNow(ctx, false)
	if len(rs) != 1 || rs[0].User != "ann" || rs[0].Outcome != CheckinClaimed {
		t.Fatalf("the loop's check-in: %+v, want ann's asked and claimed", rs)
	}
	if asked[keys["ann"]] == 0 || asked[keys["bob"]] != 0 || asked[keys["carl"]] != 0 {
		t.Fatalf("asked %+v, want ann only", asked)
	}

	// a press says ann's kept check-in, and none of the other two
	for _, r := range c.checkinNow(ctx, true) {
		if r.User != "ann" {
			t.Fatalf("the press asked %+v, want ann only", rs)
		}
	}
}
