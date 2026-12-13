package main

import (
	"syscall"
	"time"
)

// Called on the same locked OS thread before and after the interpreter.
// A descheduled goroutine must not spend its game execution budget.
func threadCPU() time.Duration {
	var usage syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_THREAD, &usage) != nil {
		return -1
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}
