package model

import "golang.org/x/sys/windows"

// Windows wall clock ticks can span a whole manual reset. Sample transfers
// and reset boundaries from the same high resolution UTC clock.
func UsageTimeNS() int64 {
	var t windows.Filetime
	windows.GetSystemTimePreciseAsFileTime(&t)
	return t.Nanoseconds()
}
