package gateway

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #9482: lookups of different IDs can all return the same answer.
// They aren't repetitions of one call, however close the IDs are.
func TestToolLoopDifferentIDs(t *testing.T) {
	v := &countingVendor{}
	gw := toolLoopOn(t, v)
	lookup := func(i int) (string, string) {
		return fmt.Sprintf(`{"order_id":%d}`, int64(1<<60)+int64(i)+1), "not found"
	}
	for _, n := range []int{toolLoopRepeats, toolLoopStops} {
		body := strings.ReplaceAll(toolTurns(provider.Anthropic, n, lookup, true), `"Bash"`, `"lookup"`)
		want := v.asked.Load() + 1
		reply := askAgent(t, gw+"/v1/messages", body)
		if v.asked.Load() != want || !strings.Contains(reply, "read it") {
			t.Errorf("%d different IDs: wanted another lookup at the vendor, got %s", n, reply)
			continue
		}
		sent := *v.last.Load()
		if strings.Contains(sent, fmt.Sprintf(toolLoopNudge, toolLoopRepeats)) {
			t.Errorf("%d different IDs: model told it was repeating a lookup", n)
		}
	}
}

func TestToolLoopNumbers(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{`{"id":9007199254740992}`, `{"id":9007199254740993}`, false},
		{`{"n":[{"id":-9007199254740992}]}`, `{"n":[{"id":-9007199254740993}]}`, false},
		{`{"n":0.10000000000000001}`, `{"n":0.1}`, false},
		{`{"n":"1"}`, `{"n":1}`, false},
		{`{"n":1e1000000000}`, `{"n":1e1000000001}`, false},
		{`{"n":1}`, `{"n":1} 2`, false},
		{`{"n":1,"v":[1.0,0.1]}`, `{"v":[1e0,1e-1],"n":1.00}`, true},
		{`{"n":-9007199254740993}`, `{"n":-9.007199254740993e15}`, true},
	} {
		if got := steadyArgs([]byte(c.a)) == steadyArgs([]byte(c.b)); got != c.same {
			t.Errorf("same arguments for %s and %s: %t, want %t", c.a, c.b, got, c.same)
		}
	}
}
