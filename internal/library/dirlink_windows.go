//go:build windows

package library

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"

	"github.com/yetone/magpie/internal/appdir"
)

// dirLink makes link a link to the folder target. Windows lets a user make
// a symlink only with Developer Mode on or as an administrator (#973);
// without that it is a junction, which every user can make and most
// programs follow as they do a symlink to a folder; a Go program's walk
// may not, so the agents that skip one get copies (skipsJunctions). A
// junction can't point at a network share: that is still the symlink's
// error. What was made is put to the read before it counts (#9558): a
// link the system won't read through — an untrusted mount point on those
// machines — is taken away and said, so the caller's copy way has the
// skill there, not a success the agents can't use.
func dirLink(target, link string) error {
	err := os.Symlink(target, link)
	if err == nil {
		if linkReads(link) {
			return nil
		}
		// a symlink that reads as nothing is no better than none
		os.Remove(link)
		return errUnread
	}
	if !errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
		return err
	}
	if jerr := junction(target, link); jerr != nil {
		return err
	}
	if linkReads(link) {
		return nil
	}
	os.Remove(link)
	return errUnread
}

// junction is appdir.Junction: a junction to the folder target.
func junction(target, link string) error { return appdir.Junction(target, link) }
