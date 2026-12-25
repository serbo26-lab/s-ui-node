package core

import (
	"os"
	"sync"
)

// The core's optional regular-file log is diagnostic data. Keep its size
// bounded on the existing descriptor: no unrelated paths or archives are
// renamed, and stderr/stdout, pipes and system journal handling are unchanged.
const maxCoreLogBytes int64 = 32 * 1024 * 1024

type boundedLogFile struct {
	mu    sync.Mutex
	file  *os.File
	limit int64
}

func (w *boundedLogFile) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	info, err := w.file.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return w.file.Write(p)
	}
	// A single enormous diagnostic entry must not defeat the budget.
	if int64(len(p)) > w.limit {
		return len(p), nil
	}
	if info.Size() > w.limit-int64(len(p)) {
		if err := w.file.Truncate(0); err != nil {
			return 0, err
		}
	}
	return w.file.Write(p)
}
