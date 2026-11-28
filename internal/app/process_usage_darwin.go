//go:build darwin && cgo

package app

/*
#include <mach/mach.h>
#include <stdint.h>

static int64_t findoResidentMemory(void) {
	mach_task_basic_info_data_t info;
	mach_msg_type_number_t count = MACH_TASK_BASIC_INFO_COUNT;
	if (task_info(mach_task_self(), MACH_TASK_BASIC_INFO, (task_info_t)&info, &count) != KERN_SUCCESS) {
		return -1;
	}
	return (int64_t)info.resident_size;
}
*/
import "C"

import (
	"syscall"
	"time"
)

func platformProcessUsage() processUsageSample {
	var sample processUsageSample
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err == nil {
		sample.cpuTime = time.Duration(usage.Utime.Sec+usage.Stime.Sec)*time.Second + time.Duration(usage.Utime.Usec+usage.Stime.Usec)*time.Microsecond
		sample.cpuOK = true
	}
	sample.resident = int64(C.findoResidentMemory())
	sample.residentOK = sample.resident >= 0
	return sample
}
