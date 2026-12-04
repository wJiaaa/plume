//go:build !windows

package lsp

import (
	"errors"
	"syscall"
)

func assertProcessGone(pid int) error {
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
