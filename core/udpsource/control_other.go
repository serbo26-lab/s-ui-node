//go:build !linux

package udpsource

import (
	"errors"
	"syscall"
)

const sourceAware = false

func enableSource(_, _ string, _ syscall.RawConn) error {
	return errors.New("UDP source control is unavailable")
}

func replyControl(_ []byte, _ int) ([]byte, error) {
	return nil, errors.New("UDP source control is unavailable")
}
