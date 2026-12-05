//go:build (!darwin || ios) && !windows

// screencap_other.go 为非 macOS/Windows 平台提供安全降级的 ErrUnsupported 实现。
package screencap

import "context"

type unsupportedCapturer struct{}

func nativeCapturer() Capturer { return unsupportedCapturer{} }

func (unsupportedCapturer) CaptureScreen(context.Context) (*CaptureResult, error) {
	return nil, ErrUnsupported
}

func (unsupportedCapturer) ListWindows(context.Context) ([]WindowRect, error) {
	return nil, ErrUnsupported
}
