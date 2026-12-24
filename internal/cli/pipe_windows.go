//go:build windows

package cli

import (
	"errors"
	"syscall"
)

const errNoData syscall.Errno = 232

func isBrokenPipe(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ERROR_BROKEN_PIPE) || errors.Is(err, errNoData)
}
