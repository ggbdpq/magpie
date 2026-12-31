package main

import "fmt"

// foregroundProcess is the app magpie.com waits for. The small interface
// keeps process lifetime tests independent of the operating system.
type foregroundProcess interface {
	handle() uintptr
	resume() error
	kill() error
	wait() (int, error)
}

// foregroundTree owns exactly the process tree started by one foreground
// launcher invocation.
type foregroundTree interface {
	assign(handle uintptr) error
	wait() error
	close() error
}

// runForeground starts the app and returns its exit code after its whole tree,
// including an update started before the old app exits, has ended.
func runForeground(start func() (foregroundProcess, error), newTree func() (foregroundTree, error)) (int, error) {
	p, err := start()
	if err != nil {
		return 0, err
	}
	job, err := newTree()
	if job != nil {
		defer job.close()
	}
	if err == nil {
		err = job.assign(p.handle())
	}
	if err != nil {
		// Never leave an app running without the lifetime ownership its
		// caller asked for. Wait reaps the process after ending it.
		_ = p.kill()
		_, _ = p.wait()
		return 0, fmt.Errorf("owning the foreground app: %w", err)
	}
	if err := p.resume(); err != nil {
		// A suspended process cannot be left behind either. Resume closes
		// the primary-thread handle; wait closes the process handle.
		_ = p.kill()
		_, _ = p.wait()
		return 0, fmt.Errorf("resuming the foreground app: %w", err)
	}
	code, err := p.wait()
	if err != nil {
		return 0, err
	}
	if err := job.wait(); err != nil {
		return 0, fmt.Errorf("waiting for the foreground app's process tree: %w", err)
	}
	return code, nil
}
