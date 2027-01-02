package provider

import (
	"sync"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filelock"
)

// Lock the file writePrivate edits, including through a symlink. An
// unresolved link must not fall back to a different lock file.
func providerLockPath() string {
	target, err := edit.Target(Path())
	if err != nil {
		return "" // Strict refuses a lock it cannot open
	}
	return target + ".lock"
}

// A notification can both read logins and start another providers edit.
// Deliver it synchronously after releasing both locks. A Copilot login
// rename enters with loginsMu already held; in that case the login writer
// delivers the notification. Like the catalog itself, a single notification
// covers all changes made before it is read again.
type providerWrites struct {
	filelock.Strict
	changed bool
	after   func()
}

func (w *providerWrites) Unlock() {
	changed, after := w.changed, w.after
	w.changed, w.after = false, nil
	w.Strict.Unlock()
	if after != nil {
		after()
	}
	if changed {
		loginsMu.providersChanged()
	}
}

type loginWrites struct {
	filelock.Mutex
	notify        sync.Mutex
	held, pending bool
}

func (w *loginWrites) Lock() {
	w.Mutex.Lock()
	w.notify.Lock()
	w.held = true
	w.notify.Unlock()
}

func (w *loginWrites) Unlock() {
	w.notify.Lock()
	pending := w.pending
	w.pending, w.held = false, false
	w.Mutex.Unlock()
	w.notify.Unlock()
	if pending {
		providersChanged()
	}
}

func (w *loginWrites) providersChanged() {
	w.notify.Lock()
	if w.held {
		w.pending = true
		w.notify.Unlock()
		return
	}
	w.notify.Unlock()
	providersChanged()
}

func providersChanged() {
	// The last writer may have changed since unlock. Use the latest
	// icons, not the ones in a snapshot saved by an earlier writer.
	if f, err := read(); err == nil {
		pruneIcons(f)
	}
	catalog.Touched()
	editedNow()
}
