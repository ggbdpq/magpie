package awake

import (
	"bytes"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"
)

// settle is how long a helper is given to quit at once before its hold is
// believed: systemd-inhibit refused by polkit (#8482) quits at once, and
// is not taken for a hold. A refusal on a loaded machine takes a moment,
// so the wait is generous; a helper that ends later is logged.
const settle = 500 * time.Millisecond

// sayMax is how much of a helper's stderr is kept for the error that says
// why it quit: systemd-inhibit's "Failed to inhibit: Access denied".
const sayMax = 512

// holdHelper starts cmd, a program that keeps the computer awake while it
// runs, and returns the release that ends it. The helper is reaped when it
// ends, released or not: a helper magpie started is magpie's to reap, or
// it stays a <defunct> child of magpie until magpie quits (#8482).
//
// A helper that ends before it is released holds nothing. If it ends at
// once, holdHelper returns that as an error, with what it said on stderr,
// rather than a hold; if it ends later, the hold was real until then, and
// the ending is logged. The helper's own ending is the only answer taken:
// a status that can't be read is never a hold.
func holdHelper(cmd *exec.Cmd, kill func() error) (func(), error) {
	var said bytes.Buffer
	if cmd.Stderr == nil {
		cmd.Stderr = &said
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	t := time.NewTimer(settle)
	defer t.Stop()
	select {
	case <-done:
		return nil, fmt.Errorf("the helper quit as soon as it started (%s)%s", ending(waitErr), why(said.String()))
	case <-t.C:
	}
	released := make(chan struct{})
	go func() {
		<-done
		select {
		case <-released:
		default:
			log.Printf("awake: the helper that keeps the computer awake quit (%s)%s; the computer may sleep", ending(waitErr), why(said.String()))
		}
	}()
	return func() {
		close(released)
		_ = kill()
		<-done
	}, nil
}

// ending is a helper's Wait error as the error says it, with a clean exit
// named too: the helper quit, and that is what matters.
func ending(err error) string {
	if err == nil {
		return "exit status 0"
	}
	return err.Error()
}

// why is what a helper said on stderr, for an error: ": ..." or "".
func why(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) > sayMax {
		s = s[:sayMax]
	}
	return ": " + s
}
