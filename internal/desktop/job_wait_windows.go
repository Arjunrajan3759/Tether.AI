//go:build windows

package desktop

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION, absent from the pinned x/sys types.
type jobCounters struct {
	TotalUserTime, TotalKernelTime, PeriodUserTime, PeriodKernelTime int64
	PageFaults, TotalProcesses, ActiveProcesses, TerminatedProcesses uint32
}

func waitForEmptyJob(job windows.Handle) error {
	for deadline := time.Now().Add(10 * time.Second); ; {
		var counters jobCounters
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&counters)), uint32(unsafe.Sizeof(counters)), nil)
		if err != nil {
			return err
		}
		if counters.ActiveProcesses == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("application processes did not exit within shutdown deadline")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
