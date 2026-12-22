package usage

import "testing"

// rowSourceKey is requestDiskBinary as of the last change that meant to
// re-key requests-v1.bin. A byte changed in a rowSource file, or a new
// call cache version, gives the file a new name, and every user's next
// start reads every call shard again: on a long history ~14 s of CPU and
// ~2.6 GB of allocations. e8e3a3eb2 (11-27), a610e77382 (12-06) and
// 570cf7fa7c (12-08) each did it for a small saving, and none of their
// bodies said so. Media calls priced by what they made (tmr11235 on X,
// 12-13) moved it on purpose: the sums that skipped a call of no tokens
// are in these files. A page counting its sums' speeds in place (12-20)
// moved it too: the sums are built in request_page.go. Antigravity's
// gemini-4-helium read as gemini-helium (b5b504706a, 12-21) moved it in
// served.go without saying so; v0.1.6994 shipped that key, so it stays.
// agy's level read as the call's effort (huipeng on Discord, 12-22) moved
// it on purpose: agy's call parse version went to 4, so its calls cached
// with the level in their model are read again. A record's 12-hour cache
// writes (12-23, #9784: OpenAI's Responses TTL split, billed apart) moved
// it on purpose: the split rides every record's packed row, so shards are
// read again once to carry it.
const rowSourceKey = "source f40d24c2b00b6606a16722028bdcf4815f2f5097337a61f4037dd5c4308c60e4"

// When this is red, the change touched a file in rowSource's go:embed.
// Move the change out of it if it can live elsewhere (log_index.go and
// probes.go are logSource, a cheap re-read). If it can't, say in the
// commit body that every user's call shards are read again on upgrade,
// and set rowSourceKey to the key this prints.
func TestRowSourceKeyMovesOnPurpose(t *testing.T) {
	if got := requestDiskBinary(); got != rowSourceKey {
		t.Fatalf("requests-v1.bin is keyed anew, so every user reads every call shard again on upgrade.\n"+
			"Keep the change out of rowSource's files, or say so in the commit body and set rowSourceKey = %q", got)
	}
}
