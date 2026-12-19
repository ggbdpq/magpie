package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/settings"
)

// The record of the switches of agy's own sign-in magpie made
// (switchAgyLogin), so a call agy or the Antigravity app made on its own,
// read from its session files, can be named by the account it was made on
// (Q_in_Atl on X: under Only switch agy's sign-in their calls showed as a
// bare "Local session"). One JSON line a switch, appended:
//
//	{"at":"2026-11-30T08:01:02.5Z","from":"a@x.com","to":"b@x.com"}
//
// at is when the keyring was written, from the account it held (""
// for none) and to the one it holds since. A switch is refused while agy
// or the Antigravity app runs, or a turn is under way (switchAgyLogin), so
// no call straddles one: a call before at was made on from, one after on
// to, until the next switch. AgyOnHeld also notes a different sign-in
// it finds, from unknown, at the time it saw it, not before (#9536).
// Usage never reads the keyring.

// AgySwitch is one switch of agy's sign-in in the record.
type AgySwitch struct {
	At   time.Time `json:"at"`
	From string    `json:"from,omitempty"`
	To   string    `json:"to"`
	// afterGap: a line couldn't be read or the last sign-in is unknown
	afterGap bool
}

func agySwitchesPath() string { return filepath.Join(settings.Dir(), "agy-switches.jsonl") }

var agySwitchesMu sync.Mutex

// noteAgySwitch adds a switch to the record.
func noteAgySwitch(s AgySwitch) error {
	agySwitchesMu.Lock()
	defer agySwitchesMu.Unlock()
	return appendAgySwitch(s)
}

// lastAgyObservation gives Usage the last reading's start and account
// without asking the keyring or holding the poll lock over file I/O.
func lastAgyObservation() (time.Time, string) {
	h := &agyOnHeld
	h.Lock()
	defer h.Unlock()
	return h.start, h.on
}

// noteAgyObservation extends an existing record only. An empty From
// leaves the interval since the last switch unnamed: we don't know
// when agy changed hands. Don't put a slow reading over a newer switch.
func noteAgyObservation(start, at time.Time, on string) error {
	agySwitchesMu.Lock()
	defer agySwitchesMu.Unlock()
	sw, err := filememo.ReadNow("agy switches", agySwitchesPath(), parseAgySwitches)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || len(sw) == 0 {
		return err
	}
	if begun, who := lastAgyObservation(); begun != start || who != on {
		return nil // a newer reading or a switch overtook this one
	}
	last := sw[len(sw)-1]
	if !last.At.Before(start) || strings.EqualFold(last.To, on) {
		return nil
	}
	return appendAgySwitch(AgySwitch{At: at.UTC(), To: on})
}

// appendAgySwitch runs with agySwitchesMu held.
func appendAgySwitch(s AgySwitch) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	path := agySwitchesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	// after a line a crash cut short, this one starts on a line of its
	// own (the reader takes the cut one for a gap)
	fi, err := f.Stat()
	if err == nil && fi.Size() > 0 {
		last := make([]byte, 1)
		if _, err = f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
			b = append([]byte{'\n'}, b...)
		}
	}
	if err == nil {
		_, err = f.Write(append(b, '\n'))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	filememo.Look(path)
	return err
}

// parseAgySwitches reads the record's lines, by time. A line that isn't
// a switch (one a crash cut short) is a gap: the account agy was on from
// the switch before it to the one after is unknown.
func parseAgySwitches(b []byte) ([]AgySwitch, error) {
	var out []AgySwitch
	gap := false
	for line := range bytes.SplitSeq(b, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var s AgySwitch
		if err := json.Unmarshal(line, &s); err != nil || s.At.IsZero() || s.To == "" {
			gap = true
			continue
		}
		s.afterGap, gap = gap, false
		out = append(out, s)
	}
	if gap { // after the last switch
		out = append(out, AgySwitch{At: time.Unix(1<<40, 0), afterGap: true})
	}
	slices.SortStableFunc(out, func(a, b AgySwitch) int { return a.At.Compare(b.At) })
	return out, nil
}

// AgySwitches is the record of the switches magpie made of agy's own
// sign-in, oldest first: none when it never made one. A record that can't
// be read is an error, not "none".
func AgySwitches() ([]AgySwitch, error) {
	sw, err := filememo.Read("agy switches", agySwitchesPath(), parseAgySwitches)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || len(sw) == 0 {
		return sw, err
	}
	// While the latest look couldn't name the account or the note
	// couldn't be written, don't keep naming the open end by the old
	// account. Leave the file and its memo alone.
	start, on := lastAgyObservation()
	last := sw[len(sw)-1]
	if start.After(last.At) && !strings.EqualFold(last.To, on) {
		sw = append(slices.Clip(sw), AgySwitch{At: start, afterGap: true})
	}
	return sw, nil
}

// AgySignedInAt is the account agy's own sign-in held at t, by the
// record: the account the last switch at or before t went to. "" when no
// switch was made before t, or when the next switch found agy on another
// account than the one this switch left it on (someone signed agy in
// themselves between the two, at a time the record doesn't know).
func AgySignedInAt(switches []AgySwitch, t time.Time) string {
	i, _ := slices.BinarySearchFunc(switches, t, func(s AgySwitch, t time.Time) int {
		if s.At.After(t) {
			return 1
		}
		return -1
	})
	// i is the first switch after t
	if i == 0 {
		return ""
	}
	s := switches[i-1]
	if i < len(switches) && (switches[i].afterGap || !strings.EqualFold(switches[i].From, s.To)) {
		return ""
	}
	return s.To
}
