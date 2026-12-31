package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// windowsForegroundProcess owns the handle returned by StartProcess itself:
// assigning by that handle, rather than reopening a pid, cannot pick up an
// unrelated process after the app exits.
type windowsForegroundProcess struct{ process windows.Handle }

func startWindowsForeground(target string, attr *os.ProcAttr) (foregroundProcess, error) {
	files := make([]uintptr, len(attr.Files))
	for i, f := range attr.Files {
		files[i] = f.Fd()
	}
	_, handle, err := syscall.StartProcess(target, nil, &syscall.ProcAttr{
		Dir:   attr.Dir,
		Env:   attr.Env,
		Files: files,
		Sys:   attr.Sys,
	})
	runtime.KeepAlive(attr)
	if err != nil {
		return nil, &os.PathError{Op: "fork/exec", Path: target, Err: err}
	}
	return &windowsForegroundProcess{process: windows.Handle(handle)}, nil
}

func (p *windowsForegroundProcess) handle() uintptr { return uintptr(p.process) }
func (p *windowsForegroundProcess) kill() error {
	return windows.TerminateProcess(p.process, 1)
}
func (p *windowsForegroundProcess) wait() (int, error) {
	defer p.close()
	event, err := windows.WaitForSingleObject(p.process, windows.INFINITE)
	if err != nil {
		return 0, os.NewSyscallError("WaitForSingleObject", err)
	}
	if event != windows.WAIT_OBJECT_0 {
		return 0, errors.New("os: unexpected result from WaitForSingleObject")
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.process, &code); err != nil {
		return 0, os.NewSyscallError("GetExitCodeProcess", err)
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(p.process, &creation, &exit, &kernel, &user); err != nil {
		return 0, os.NewSyscallError("GetProcessTimes", err)
	}
	return int(code), nil
}
func (p *windowsForegroundProcess) close() {
	if p.process != 0 {
		_ = windows.CloseHandle(p.process)
		p.process = 0
	}
}

// launcherJob is the one foreground app's process tree. Without breakaway
// permission its descendants join the same job, including serve's re-exec;
// closing the last handle ends that job alone, not another app or service.
type launcherJob struct{ handle windows.Handle }

func newLauncherJob() (foregroundTree, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("creating a job: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("setting the job's lifetime: %w", err)
	}
	return &launcherJob{handle: job}, nil
}

func (j *launcherJob) assign(handle uintptr) error {
	if err := windows.AssignProcessToJobObject(j.handle, windows.Handle(handle)); err != nil {
		return fmt.Errorf("assigning the foreground app to its job: %w", err)
	}
	return nil
}

func (j *launcherJob) close() error {
	if j == nil || j.handle == 0 {
		return nil
	}
	h := j.handle
	j.handle = 0
	return windows.CloseHandle(h)
}
