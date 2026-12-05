//go:build windows

package desktop

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Supervise starts the app suspended, assigns it to a kill-on-close job, then
// resumes it. Descendants cannot escape the job. The supervisor owns no DB or UI.
// Once the worker has drained HTTP and closed storage, remaining renderer/model
// children are terminated and reaped before the launcher returns.
func Supervise(args []string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("create application job: %w", err)
	}
	defer windows.CloseHandle(job)
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{executable}, append(args, "--desktop-worker")...)))
	if err != nil {
		return err
	}
	app, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return err
	}
	startup := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})), Flags: windows.STARTF_USESTDHANDLES,
		StdInput: windows.Handle(os.Stdin.Fd()), StdOutput: windows.Handle(os.Stdout.Fd()), StdErr: windows.Handle(os.Stderr.Fd())}
	var process windows.ProcessInformation
	if err := windows.CreateProcess(app, command, nil, nil, true, windows.CREATE_SUSPENDED, nil, nil, &startup, &process); err != nil {
		return fmt.Errorf("start desktop worker: %w", err)
	}
	defer windows.CloseHandle(process.Process)
	defer windows.CloseHandle(process.Thread)
	if err := windows.AssignProcessToJobObject(job, process.Process); err != nil {
		_ = windows.TerminateProcess(process.Process, 1)
		return fmt.Errorf("contain desktop worker: %w", err)
	}
	if _, err := windows.ResumeThread(process.Thread); err != nil {
		return err
	}
	if _, err := windows.WaitForSingleObject(process.Process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(process.Process, &code); err != nil {
		return err
	}
	// Termination is scoped to this job, never to executable names or shared ports.
	if err := windows.TerminateJobObject(job, 0); err != nil {
		return err
	}
	if err := waitForEmptyJob(job); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("desktop worker exited with code %d", code)
	}
	return nil
}
