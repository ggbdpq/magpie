package plugin

import (
	"os"

	"golang.org/x/sys/unix"
)

// Another container can have supplied exe since we looked. Use a
// no-replace rename even on a volume without hard links. On an older
// kernel or file system without that rename, a link won't replace exe
// either. Leave old alone if neither works.
func takeBunName(old, exe string) {
	switch unix.Renameat2(unix.AT_FDCWD, old, unix.AT_FDCWD, exe, unix.RENAME_NOREPLACE) {
	case unix.ENOSYS, unix.EINVAL, unix.EOPNOTSUPP:
		if os.Link(old, exe) == nil {
			_ = os.Remove(old)
		}
	}
}
