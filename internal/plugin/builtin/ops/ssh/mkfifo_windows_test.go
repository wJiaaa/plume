//go:build windows

package sshops

import "errors"

func mkfifoForTest(string, uint32) error {
	return errors.New("mkfifo unsupported on windows")
}
