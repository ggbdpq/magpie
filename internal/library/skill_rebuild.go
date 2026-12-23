package library

// A folder skill's entry in the library's own folder is a link to the
// folder it came from (skills.go). One whose entry went missing —
// library.json still lists the skill, the folder it came from is there,
// and every link the sync wrote to it dangles while sync says ✓ (WardLu,
// #6697: hand-over with ~/.agents/skills an alias of the library's own
// folder took such entries away) — is rebuilt from source.dir at each
// sync, before the agents' and the router's links are written, so they
// lead to the entry again. An entry that is there in any shape is not
// written over, and a source that can't be read is unknown, not gone.

import (
	"errors"
	"io/fs"
	"log"
	"os"
)

// rebuildMissingFolderEntries re-creates the library's entry for each
// folder skill whose entry isn't there any more, linked to its source
// folder as install made it (a copy where no link can be made, as
// install does). The skill is listed and given as it was: nothing of the
// library's record changes, and the next links the sync writes lead to
// the entry again.
func (l *Library) rebuildMissingFolderEntries() {
	for _, s := range l.Skills {
		if s.Source == nil || s.Source.Kind != "folder" || s.Source.Dir == "" {
			continue
		}
		p := skillDir(s.Name)
		_, err := os.Lstat(p)
		if err == nil {
			continue // the entry is there, in whatever shape: not ours to write over
		}
		if !absent(err) {
			continue // can't be told what is there: unknown, not missing
		}
		src := realDir(s.Source.Dir)
		if !hasSkillMD(src) {
			continue // the source isn't the skill's folder any more: nothing to rebuild from
		}
		if err := dirLink(src, p); err == nil {
			log.Printf("library: %s's entry in the library's folder was gone, rebuilt as a link to %s", s.Name, src)
			continue
		}
		if !errors.Is(err, fs.ErrExist) {
			// no link can be made here, as install does: the folder is copied in
			if err := copyDir(src, p); err != nil {
				os.RemoveAll(p)
				log.Printf("library: rebuilding %s's entry from %s: %v", s.Name, src, err)
				continue
			}
			log.Printf("library: %s's entry in the library's folder was gone, rebuilt as a copy of %s", s.Name, src)
		}
	}
}
