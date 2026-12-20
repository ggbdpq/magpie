//go:build !windows

package library

import "os"

// dirLink makes link a link to the folder target, put to the read before
// it counts (#9558): a link that reads as nothing — its target isn't
// there — is taken away and said, never a success. A symlink made here to
// a folder that is there reads through by itself; the read is what says
// so.
func dirLink(target, link string) error {
	err := os.Symlink(target, link)
	if err == nil && !linkReads(link) {
		os.Remove(link)
		return errUnread
	}
	return err
}
