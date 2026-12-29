package pii

import (
	"encoding/binary"
	"os"
	"reflect"
	"runtime"
	"testing"
)

// The stand-in sees what pf-serve gets, both on a CPU pick and when
// Vulkan cannot load. Each Windows processor core has one record; not
// every core need have SMT (#11815).
func TestServeWindowsCPUThreads(t *testing.T) {
	wasArch := osArch
	t.Cleanup(func() { osArch = wasArch })
	osArch = "windows-amd64"
	cores := func(n, smt int) []byte {
		b := make([]byte, n*48)
		for i := range n {
			rec := b[i*48:]
			binary.LittleEndian.PutUint32(rec[4:], 48)
			mask := uint64(1)
			if i < smt {
				rec[8] = 1 // LTP_PC_SMT
				mask = 3
			}
			rec[30] = 1 // one group mask
			binary.LittleEndian.PutUint64(rec[32:], mask<<(2*(i%32)))
			rec[40] = byte(i / 32)
		}
		return b
	}
	all := cores(16, 16)
	for _, c := range []struct {
		name    string
		records []byte
		user    string // "-" means unset
		mode    string
		want    []string
	}{
		{"SMT", all, "-", "", []string{`threads CPU "16"`}},
		{"mixed cores across groups after Vulkan", cores(40, 32), "-", "novulkan", []string{`threads Vulkan1 "40"`, `threads CPU "40"`}},
		{"in-process fallback", all, "-", "nogpu", []string{`threads CPU "16"`}},
		{"GPU stays picked", all, "-", "ok", []string{`threads Vulkan1 "16"`}},
		{"user", all, "6", "", []string{`threads CPU "6"`}},
		{"empty", all, "", "", []string{`threads CPU ""`}},
		{"zero", all, "0", "", []string{`threads CPU "0"`}},
		{"no SMT", cores(16, 0), "-", "", nil},
		{"no topology", nil, "-", "", nil},
		{"short last record", all[:len(all)-1], "-", "", nil},
		{"zero size", make([]byte, 48), "-", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			was := windowsCoreRecords
			t.Cleanup(func() { windowsCoreRecords = was })
			windowsCoreRecords = func() []byte { return c.records }
			key := "PF_NTHREADS"
			if runtime.GOOS == "windows" {
				key = "Pf_NThreads" // environment names are case-insensitive
			}
			t.Setenv(key, c.user)
			if c.user == "-" {
				if err := os.Unsetenv("PF_NTHREADS"); err != nil {
					t.Fatal(err)
				}
			}
			mode := c.mode
			if mode == "" {
				mode = "ok"
				pickDevice(t, CPU)
			} else {
				pickDevice(t, "Vulkan1")
			}
			log := fakeInstall(t, mode, true)
			if _, err := Find([]string{"hi Alice"}); err != nil {
				t.Fatal(err)
			}
			if c.mode == "nogpu" {
				if starts := fakeLines(t, log, "start"); !reflect.DeepEqual(starts, []string{"start pf-serve-vulkan CPU"}) {
					t.Fatalf("starts = %q, want CPU in Vulkan's process", starts)
				}
			}
			if got := fakeLines(t, log, "threads"); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("PF_NTHREADS in pf-serve: got %q, want %q", got, c.want)
			}
		})
	}
}
