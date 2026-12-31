//go:build darwin

// snapshot_darwin.go 把 Chrome 的 Cookie 库连同日志文件拷成一份前后一致的临时副本，核心入口为 copyStableSnapshot。
package chromesync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const (
	chromeSnapshotAttempts = 3
	// Chrome 一次提交通常在几十毫秒内写完，隔一小会儿再拷，免得三次都撞在同一次提交里。
	chromeSnapshotRetryGap = 80 * time.Millisecond
)

// chromeCookieSidecars 是主库旁边会影响内容的日志文件；少拷 -journal 会读到没提交的改动。
var chromeCookieSidecars = []string{"-wal", "-shm", "-journal"}

// errSnapshotUnstable 表示几次拷贝期间 Chrome 都在写；属于偶发情况，留给下一轮重试。
var errSnapshotUnstable = errors.New("browser: chrome cookie store kept changing while copying")

// copyStableSnapshot 把 srcPath 拷进 tmpDir 并返回副本路径。
// 拷贝前后各取一次指纹，不一致说明 Chrome 中途写过、副本可能残缺，丢掉重拷；几次都不一致就报错，绝不交出残缺副本。
func (r *darwinChromeReader) copyStableSnapshot(ctx context.Context, srcPath, tmpDir string) (string, error) {
	for attempt := range chromeSnapshotAttempts {
		if attempt > 0 {
			if err := waitOrCanceled(ctx, chromeSnapshotRetryGap); err != nil {
				return "", err
			}
		}
		// 每次用新目录：上一次留下的日志文件混进来，会把新副本改坏。
		dir := filepath.Join(tmpDir, strconv.Itoa(attempt))
		if err := os.Mkdir(dir, 0o700); err != nil {
			return "", err
		}
		dst := filepath.Join(dir, "Cookies")
		before := chromeSourceFingerprint("", srcPath)
		if err := r.copyCookieFiles(srcPath, dst); err != nil {
			return "", err
		}
		if chromeSourceFingerprint("", srcPath) == before {
			return dst, nil
		}
	}
	return "", errSnapshotUnstable
}

func (r *darwinChromeReader) copyCookieFiles(srcPath, dst string) error {
	copyFile := r.copyFile
	if copyFile == nil {
		copyFile = copyFileReadOnly
	}
	if err := copyFile(srcPath, dst); err != nil {
		return asAccessError(err)
	}
	for _, suf := range chromeCookieSidecars {
		if err := copyFile(srcPath+suf, dst+suf); err != nil && !errors.Is(err, os.ErrNotExist) {
			return asAccessError(err)
		}
	}
	return nil
}

func asAccessError(err error) error {
	if errors.Is(err, os.ErrPermission) {
		return ErrFDARequired
	}
	return err
}

func waitOrCanceled(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
