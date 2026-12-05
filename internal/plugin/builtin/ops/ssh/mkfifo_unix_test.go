//go:build !windows

package sshops

import "syscall"

func mkfifoForTest(path string, mode uint32) error {
	return syscall.Mkfifo(path, mode)
}
