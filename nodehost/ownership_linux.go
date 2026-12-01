package nodehost

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

func rootOwned(st os.FileInfo) bool {
	metadata, ok := st.Sys().(*syscall.Stat_t)
	return ok && metadata.Uid == 0
}

func lockScope(ctx context.Context, c Config) (func(), error) {
	path := "/etc/s-ui-nodes/" + c.Slot() + "/operation.lock"
	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = syscall.Close(fd) }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			syscall.Close(fd)
			return nil, err
		}
		select {
		case <-ctx.Done():
			syscall.Close(fd)
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
