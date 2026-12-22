//go:build !darwin

package filememo

import (
	"context"
	"log"
	"path/filepath"
	"strings"

	"github.com/fsnotify/fsnotify"
)

// watcher tells of changes to the followed files of its folders.
type watcher struct {
	*fsnotify.Watcher
	ours   map[string]bool
	seen   func(string) // a followed file changed
	tell   func()       // after a change, or the watch lost
	dirSet map[string]bool
	// a folder watched for its own entries' changes (FollowDirs) is told
	// of each: an event names the entry that changed, within the folder,
	// or the folder itself made, put in its place or removed
	tellDir func(string)
}

// watchAdd adds a folder to a watcher (a test's stands in).
var watchAdd = (*fsnotify.Watcher).Add

// watchDirs is a watcher of dirs telling of ours — or, with tellDir, of
// each of dirs' own entries' changes — or the folder it couldn't watch
// ("" for none: no watcher) and why.
func watchDirs(dirs, ours map[string]bool, seen func(string), tell func(), tellDir func(string)) (*watcher, string, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, "", err
	}
	for d := range dirs {
		if err := watchAdd(w, d); err != nil {
			w.Close()
			return nil, d, err
		}
	}
	return &watcher{Watcher: w, ours: ours, seen: seen, tell: tell, dirSet: dirs, tellDir: tellDir}, "", nil
}

// run has each change to a followed file seen at once, until ctx ends or
// the watch can't go on.
func (w *watcher) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-w.Events:
			if !ok {
				return
			}
			if p := filepath.Clean(e.Name); w.ours[p] {
				w.seen(p)
				w.tell()
			} else if w.tellDir != nil {
				d, watched := w.dirOf(p)
				if !watched {
					continue
				}
				w.told(d)
				if d == p && (e.Has(fsnotify.Remove) || e.Has(fsnotify.Rename)) {
					// the folder watched for its own entries went: what
					// is in its place is looked for from here
					return
				}
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			// a change may be lost (the queue overflowed): looked for at
			// once, and every few seconds again from here
			log.Printf("filememo: watching for changes: %v", err)
			w.told("")
			return
		}
	}
}

// dirOf is the folder watched for its own entries that p is in — p itself
// when it is one — ok false when none is.
func (w *watcher) dirOf(p string) (string, bool) {
	if w.dirSet[p] {
		return p, true
	}
	for d := range w.dirSet {
		if strings.HasPrefix(p, d+string(filepath.Separator)) {
			return d, true
		}
	}
	return "", false
}

// told says the watch's caller of a change in dir, or of the watch lost
// (""), the way it asked to be told.
func (w *watcher) told(dir string) {
	if w.tellDir != nil {
		w.tellDir(dir)
		return
	}
	w.tell()
}
