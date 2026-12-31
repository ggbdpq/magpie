package main

import (
	"errors"
	"reflect"
	"testing"
)

type fakeForegroundProcess struct {
	handleValue uintptr
	code        int
	resumeErr   error
	waitErr     error
	events      *[]string
	exited      bool
}

func (p *fakeForegroundProcess) handle() uintptr { return p.handleValue }
func (p *fakeForegroundProcess) resume() error {
	*p.events = append(*p.events, "resume")
	if p.resumeErr == nil {
		p.exited = true
	}
	return p.resumeErr
}
func (p *fakeForegroundProcess) kill() error {
	*p.events = append(*p.events, "kill")
	return nil
}
func (p *fakeForegroundProcess) wait() (int, error) {
	*p.events = append(*p.events, "wait")
	return p.code, p.waitErr
}

type fakeForegroundTree struct {
	assignErr error
	waitErr   error
	events    *[]string
	assigned  []uintptr
	empty     bool
	closed    bool
}

func (j *fakeForegroundTree) assign(handle uintptr) error {
	*j.events = append(*j.events, "assign")
	j.assigned = append(j.assigned, handle)
	return j.assignErr
}
func (j *fakeForegroundTree) wait() error {
	*j.events = append(*j.events, "tree wait")
	j.empty = true
	return j.waitErr
}
func (j *fakeForegroundTree) close() error {
	*j.events = append(*j.events, "close")
	j.closed = true
	return nil
}

func startFake(p *fakeForegroundProcess) func() (foregroundProcess, error) {
	return func() (foregroundProcess, error) {
		*p.events = append(*p.events, "suspended start")
		return p, nil
	}
}

func TestForegroundOwnsOnlyItsProcessTree(t *testing.T) {
	var events []string
	p := &fakeForegroundProcess{handleValue: 4242, code: 17, events: &events}
	job := &fakeForegroundTree{events: &events}
	unrelated := &fakeForegroundTree{}
	code, err := runForeground(startFake(p), func() (foregroundTree, error) {
		events = append(events, "job")
		return job, nil
	})
	if err != nil || code != 17 {
		t.Fatalf("runForeground = %d, %v, want the app's exit code 17", code, err)
	}
	if want := []string{"suspended start", "job", "assign", "resume", "wait", "tree wait", "close"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("lifetime events = %q, want %q", events, want)
	}
	if !reflect.DeepEqual(job.assigned, []uintptr{4242}) {
		t.Fatalf("owned process handles = %v, want only the foreground app 4242", job.assigned)
	}
	if !job.closed {
		t.Fatal("the launcher's process-tree owner was not closed")
	}
	if len(unrelated.assigned) != 0 || unrelated.closed {
		t.Fatal("an unrelated service's process-tree owner was touched")
	}
}

func TestForegroundUpdateChainOutlivesOldRoot(t *testing.T) {
	var events []string
	p := &fakeForegroundProcess{handleValue: 4242, events: &events}
	job := &fakeForegroundTree{events: &events}
	_, err := runForeground(startFake(p), func() (foregroundTree, error) { return job, nil })
	if err != nil {
		t.Fatal(err)
	}
	if !job.empty {
		t.Fatal("the old app's exit closed its job while an update replacement was still running")
	}
	if want := []string{"suspended start", "assign", "resume", "wait", "tree wait", "close"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("lifetime events = %q, want %q", events, want)
	}
}

func TestForegroundStartFailureKeepsItsError(t *testing.T) {
	startErr := errors.New("start failed")
	called := false
	_, err := runForeground(func() (foregroundProcess, error) {
		return nil, startErr
	}, func() (foregroundTree, error) {
		called = true
		return nil, nil
	})
	if !errors.Is(err, startErr) {
		t.Fatalf("start error = %v, want %v", err, startErr)
	}
	if called {
		t.Fatal("a process-tree owner was created when the app did not start")
	}
}

func TestForegroundOwnershipFailuresCleanUp(t *testing.T) {
	for _, test := range []struct {
		name      string
		jobErr    error
		assignErr error
	}{
		{name: "create", jobErr: errors.New("job failed")},
		{name: "assign", assignErr: errors.New("assign failed")},
	} {
		t.Run(test.name, func(t *testing.T) {
			var events []string
			p := &fakeForegroundProcess{handleValue: 42, events: &events}
			job := &fakeForegroundTree{assignErr: test.assignErr, events: &events}
			_, err := runForeground(startFake(p), func() (foregroundTree, error) {
				events = append(events, "job")
				if test.jobErr != nil {
					return job, test.jobErr
				}
				return job, nil
			})
			if test.jobErr != nil && !errors.Is(err, test.jobErr) || test.assignErr != nil && !errors.Is(err, test.assignErr) {
				t.Fatalf("ownership error = %v", err)
			}
			if !job.closed {
				t.Fatal("the partially initialized process-tree owner leaked")
			}
			want := []string{"suspended start", "job", "kill", "wait", "close"}
			if test.assignErr != nil {
				want = []string{"suspended start", "job", "assign", "kill", "wait", "close"}
			}
			if !reflect.DeepEqual(events, want) {
				t.Fatalf("cleanup events = %q, want %q", events, want)
			}
		})
	}
}

func TestForegroundResumeFailureCleansUpSuspendedProcess(t *testing.T) {
	var events []string
	resumeErr := errors.New("resume failed")
	p := &fakeForegroundProcess{handleValue: 42, resumeErr: resumeErr, events: &events}
	job := &fakeForegroundTree{events: &events}
	_, err := runForeground(startFake(p), func() (foregroundTree, error) {
		events = append(events, "job")
		return job, nil
	})
	if !errors.Is(err, resumeErr) {
		t.Fatalf("resume error = %v, want %v", err, resumeErr)
	}
	if want := []string{"suspended start", "job", "assign", "resume", "kill", "wait", "close"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("cleanup events = %q, want %q", events, want)
	}
	if !job.closed {
		t.Fatal("the process-tree owner leaked after resume failed")
	}
}

func TestForegroundShortCommandExitSurvivesOwnershipSetup(t *testing.T) {
	var events []string
	p := &fakeForegroundProcess{handleValue: 42, code: 23, events: &events}
	job := &fakeForegroundTree{events: &events}
	code, err := runForeground(startFake(p), func() (foregroundTree, error) {
		events = append(events, "job")
		return job, nil
	})
	if err != nil || code != 23 {
		t.Fatalf("runForeground = %d, %v, want the short command's exit code 23", code, err)
	}
	if !p.exited {
		t.Fatal("the short command was never resumed and allowed to exit")
	}
	if want := []string{"suspended start", "job", "assign", "resume", "wait", "tree wait", "close"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("lifetime events = %q, want %q", events, want)
	}
}

func TestForegroundWaitFailureStillClosesOwner(t *testing.T) {
	var events []string
	waitErr := errors.New("wait failed")
	p := &fakeForegroundProcess{handleValue: 42, waitErr: waitErr, events: &events}
	job := &fakeForegroundTree{events: &events}
	_, err := runForeground(startFake(p), func() (foregroundTree, error) { return job, nil })
	if !errors.Is(err, waitErr) {
		t.Fatalf("wait error = %v, want %v", err, waitErr)
	}
	if want := []string{"suspended start", "assign", "resume", "wait", "close"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("lifetime events = %q, want %q", events, want)
	}
}

func TestForegroundTreeWaitFailureStillClosesOwner(t *testing.T) {
	var events []string
	waitErr := errors.New("tree wait failed")
	p := &fakeForegroundProcess{handleValue: 42, events: &events}
	job := &fakeForegroundTree{waitErr: waitErr, events: &events}
	_, err := runForeground(startFake(p), func() (foregroundTree, error) { return job, nil })
	if !errors.Is(err, waitErr) {
		t.Fatalf("tree wait error = %v, want %v", err, waitErr)
	}
	if want := []string{"suspended start", "assign", "resume", "wait", "tree wait", "close"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("lifetime events = %q, want %q", events, want)
	}
}
