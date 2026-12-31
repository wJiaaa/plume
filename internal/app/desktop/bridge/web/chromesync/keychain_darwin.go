//go:build darwin

// keychain_darwin.go 经系统 security 命令读取 Chrome 的 Cookie 密钥，核心入口为 readChromeKeychainKey。
package chromesync

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"os/exec"
	"time"

	"golang.org/x/crypto/pbkdf2"
)

const (
	// 系统会弹框等用户回应，没人理时到点收回，避免一直占着同步。
	chromeKeychainTimeout = 60 * time.Second

	// security 命令的退出码是系统错误码的低 8 位：用户点了拒绝（-128）、授权没通过（-25293）。
	securityExitUserCanceled = 128
	securityExitAuthFailed   = 51
)

func readChromeKeychainKey(ctx context.Context) ([]byte, error) {
	rawSecret, err := keychainSecret(ctx, chromeKeychainTimeout,
		"security", "find-generic-password", "-w", "-s", "Chrome Safe Storage", "-a", "Chrome")
	if err != nil {
		return nil, err
	}
	defer func() {
		for i := range rawSecret {
			rawSecret[i] = 0
		}
	}()
	pass := bytes.TrimSpace(rawSecret)
	if len(pass) == 0 {
		return nil, ErrKeychainUnavailable
	}
	return pbkdf2.Key(pass, []byte(chromeSalt), chromePBKDF2Iterations, chromeKeyLen, sha1.New), nil
}

// keychainSecret 限时跑一次读取命令；用户明确拒绝返回 ErrKeychainDenied，到点没人理返回 ErrKeychainUnanswered，
// 其余失败都算暂时读不到。
func keychainSecret(parent context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err == nil {
		return out, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		switch exit.ExitCode() {
		case securityExitUserCanceled, securityExitAuthFailed:
			return nil, ErrKeychainDenied
		}
	}
	if parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, ErrKeychainUnanswered
	}
	return nil, ErrKeychainUnavailable
}
