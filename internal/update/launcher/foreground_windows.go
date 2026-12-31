package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// windowsForegroundProcess owns the handles returned by CreateProcess itself:
// assigning by that handle, rather than reopening a pid, cannot pick up an
// unrelated process after the app exits. The primary thread stays suspended
// until the process is in its job, so neither it nor an early descendant can
// run before that ownership is established.
type windowsForegroundProcess struct {
	process windows.Handle
	thread  windows.Handle
}

func startWindowsForeground(target string, attr *os.ProcAttr) (foregroundProcess, error) {
	process, thread, err := createSuspendedWindowsProcess(target, attr)
	runtime.KeepAlive(attr)
	if err != nil {
		return nil, &os.PathError{Op: "fork/exec", Path: target, Err: err}
	}
	return &windowsForegroundProcess{process: process, thread: thread}, nil
}

// startupInfoEx is STARTUPINFOEXW. The standard library's StartProcess closes
// the primary thread before returning, so the launcher performs the same setup
// here and keeps both handles until the job owns the suspended process.
type startupInfoEx struct {
	syscall.StartupInfo
	procThreadAttributeList *windows.ProcThreadAttributeList
}

func createSuspendedWindowsProcess(target string, attr *os.ProcAttr) (windows.Handle, windows.Handle, error) {
	if target == "" {
		return 0, 0, syscall.EWINDOWS
	}
	if attr == nil {
		attr = &os.ProcAttr{}
	}
	sys := attr.Sys
	if sys == nil {
		sys = &syscall.SysProcAttr{}
	}
	if len(attr.Files) > 3 {
		return 0, 0, syscall.EWINDOWS
	}
	if len(attr.Files) < 3 {
		return 0, 0, syscall.EINVAL
	}
	if attr.Dir != "" {
		var err error
		target, err = windowsTargetInDir(attr.Dir, target)
		if err != nil {
			return 0, 0, err
		}
	}
	targetp, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return 0, 0, err
	}
	var cmdlinep *uint16
	if sys.CmdLine != "" {
		cmdlinep, err = syscall.UTF16PtrFromString(sys.CmdLine)
		if err != nil {
			return 0, 0, err
		}
	}
	var dirp *uint16
	if attr.Dir != "" {
		dirp, err = syscall.UTF16PtrFromString(attr.Dir)
		if err != nil {
			return 0, 0, err
		}
	}

	current, _ := syscall.GetCurrentProcess()
	parent := current
	if sys.ParentProcess != 0 {
		parent = sys.ParentProcess
	}
	fd := make([]syscall.Handle, len(attr.Files))
	for i, f := range attr.Files {
		if f != nil && f.Fd() > 0 {
			if err := syscall.DuplicateHandle(current, syscall.Handle(f.Fd()), parent, &fd[i], 0, true, syscall.DUPLICATE_SAME_ACCESS); err != nil {
				return 0, 0, err
			}
			defer syscall.DuplicateHandle(parent, fd[i], 0, nil, 0, false, syscall.DUPLICATE_CLOSE_SOURCE)
		}
	}
	attributes, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return 0, 0, err
	}
	defer attributes.Delete()
	si := startupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = syscall.STARTF_USESTDHANDLES
	if sys.HideWindow {
		si.Flags |= syscall.STARTF_USESHOWWINDOW
		si.ShowWindow = syscall.SW_HIDE
	}
	if sys.ParentProcess != 0 {
		if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_PARENT_PROCESS, unsafe.Pointer(&sys.ParentProcess), unsafe.Sizeof(sys.ParentProcess)); err != nil {
			return 0, 0, err
		}
	}
	si.StdInput = fd[0]
	si.StdOutput = fd[1]
	si.StdErr = fd[2]
	fd = append(fd, sys.AdditionalInheritedHandles...)
	inherited := fd[:0]
	for _, handle := range fd {
		if handle != 0 {
			inherited = append(inherited, handle)
		}
	}
	willInherit := len(inherited) > 0 && !sys.NoInheritHandles
	if willInherit {
		if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&inherited[0]), uintptr(len(inherited))*unsafe.Sizeof(inherited[0])); err != nil {
			return 0, 0, err
		}
	}
	environment, err := windowsEnvironment(attr.Env)
	if err != nil {
		return 0, 0, err
	}
	si.procThreadAttributeList = attributes.List()
	pi := new(syscall.ProcessInformation)
	flags := sys.CreationFlags | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT
	if sys.Token != 0 {
		err = syscall.CreateProcessAsUser(sys.Token, targetp, cmdlinep, sys.ProcessAttributes, sys.ThreadAttributes, willInherit, flags, &environment[0], dirp, &si.StartupInfo, pi)
	} else {
		err = syscall.CreateProcess(targetp, cmdlinep, sys.ProcessAttributes, sys.ThreadAttributes, willInherit, flags, &environment[0], dirp, &si.StartupInfo, pi)
	}
	runtime.KeepAlive(inherited)
	runtime.KeepAlive(sys)
	if err != nil {
		_ = windows.CloseHandle(windows.Handle(pi.Thread))
		_ = windows.CloseHandle(windows.Handle(pi.Process))
		return 0, 0, err
	}
	return windows.Handle(pi.Process), windows.Handle(pi.Thread), nil
}

// windowsTargetInDir preserves StartProcess's rule that a relative executable
// is resolved from ProcAttr.Dir, rather than from the launcher's directory.
func windowsTargetInDir(dir, target string) (string, error) {
	if target == "" {
		return "", syscall.EINVAL
	}
	if len(target) > 2 && isWindowsSlash(target[0]) && isWindowsSlash(target[1]) {
		return target, nil
	}
	if len(target) > 1 && target[1] == ':' {
		if len(target) == 2 {
			return "", syscall.EINVAL
		}
		if isWindowsSlash(target[2]) {
			return target, nil
		}
		d, err := normalizeWindowsDir(dir)
		if err != nil {
			return "", err
		}
		if upperWindowsVolume(target[0]) == upperWindowsVolume(d[0]) {
			return syscall.FullPath(d + "\\" + target[2:])
		}
		return syscall.FullPath(target)
	}
	d, err := normalizeWindowsDir(dir)
	if err != nil {
		return "", err
	}
	if isWindowsSlash(target[0]) {
		return syscall.FullPath(d[:2] + target)
	}
	return syscall.FullPath(d + "\\" + target)
}

func normalizeWindowsDir(dir string) (string, error) {
	full, err := syscall.FullPath(dir)
	if err != nil {
		return "", err
	}
	if len(full) > 2 && isWindowsSlash(full[0]) && isWindowsSlash(full[1]) {
		return "", syscall.EINVAL
	}
	return full, nil
}

func isWindowsSlash(c byte) bool { return c == '\\' || c == '/' }

func upperWindowsVolume(c byte) byte {
	if 'a' <= c && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// windowsEnvironment builds the double-NUL-terminated UTF-16 block expected
// by CreateProcess, matching StartProcess's environment semantics.
func windowsEnvironment(env []string) ([]uint16, error) {
	if len(env) == 0 {
		return utf16.Encode([]rune("\x00\x00")), nil
	}
	length := 1
	for _, value := range env {
		if strings.IndexByte(value, 0) >= 0 {
			return nil, syscall.EINVAL
		}
		length += len(value) + 1
	}
	block := make([]uint16, 0, length)
	for _, value := range env {
		for _, r := range value {
			block = utf16.AppendRune(block, r)
		}
		block = utf16.AppendRune(block, 0)
	}
	return utf16.AppendRune(block, 0), nil
}

func (p *windowsForegroundProcess) handle() uintptr { return uintptr(p.process) }
func (p *windowsForegroundProcess) resume() error {
	_, err := windows.ResumeThread(p.thread)
	_ = windows.CloseHandle(p.thread)
	p.thread = 0
	if err != nil {
		return os.NewSyscallError("ResumeThread", err)
	}
	return nil
}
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
	if p.thread != 0 {
		_ = windows.CloseHandle(p.thread)
		p.thread = 0
	}
	if p.process != 0 {
		_ = windows.CloseHandle(p.process)
		p.process = 0
	}
}

// launcherJob is the one foreground app's process tree. Without breakaway
// permission its descendants join the same job, including serve's re-exec;
// closing the last handle ends that job alone, not another app or service.
type launcherJob struct{ handle windows.Handle }

type jobObjectBasicAccountingInformation struct {
	totalUserTime             int64
	totalKernelTime           int64
	thisPeriodTotalUserTime   int64
	thisPeriodTotalKernelTime int64
	totalPageFaultCount       uint32
	totalProcesses            uint32
	activeProcesses           uint32
	totalTerminatedProcesses  uint32
}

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

// Serve starts its update before the old app exits, so wait for that replacement too.
func (j *launcherJob) wait() error {
	for {
		var info jobObjectBasicAccountingInformation
		if err := windows.QueryInformationJobObject(j.handle, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
			return os.NewSyscallError("QueryInformationJobObject", err)
		}
		if info.activeProcesses == 0 {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (j *launcherJob) close() error {
	if j == nil || j.handle == 0 {
		return nil
	}
	h := j.handle
	j.handle = 0
	return windows.CloseHandle(h)
}
