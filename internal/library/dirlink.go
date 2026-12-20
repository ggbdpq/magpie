package library

import (
	"errors"
	"os"
)

// errUnread is what a link just made says when it doesn't read through to
// its target (#9558): on Windows an untrusted mount point, anywhere a
// target that isn't there. The link is taken away and this said, never a
// success for the agents to read a skill that isn't there.
var errUnread = errors.New("the link made doesn't read through to its target")

// linkReads is whether what was just made at link reads through: a stat of
// the link is a read of its target past it, and one that fails is a link
// no agent can use. A test has it refuse, as an untrusted mount point does
// (#9558).
var linkReads = func(link string) bool {
	_, err := os.Stat(link)
	return err == nil
}
