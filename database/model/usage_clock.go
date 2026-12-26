//go:build !windows

package model

import "time"

func UsageTimeNS() int64 { return time.Now().UnixNano() }
