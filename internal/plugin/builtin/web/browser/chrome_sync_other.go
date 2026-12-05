//go:build !darwin

// chrome_sync_other.go 为非 macOS 平台提供零 cgo 的 Chrome Cookie 同步存根实现。
package browser

import "context"

func isChromeSyncSupported() bool { return false }

func defaultChromeCookieReader() ChromeCookieReader {
	return unsupportedChromeReader{}
}

type unsupportedChromeReader struct{}

func (unsupportedChromeReader) CheckAccess(string) error { return ErrChromeSyncUnsupported }

func (unsupportedChromeReader) ReadCookies(context.Context, string) ([]SyncCookie, error) {
	return nil, ErrChromeSyncUnsupported
}
