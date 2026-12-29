// binding.go 定义跨浏览器与预览共享的截图并发闸门 CaptureGate、会话分区枚举、
// 插件租约 Lease、五元组 PageBinding、WebView 工厂类型、会话 ID 规范化与共享错误哨兵。
package page

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
)

var (
	// ErrCaptureTimeout 表示底层 WebView 截图回调在限定时间内未返回（常见于 Windows 隐藏态 WebView2）。
	ErrCaptureTimeout = errors.New("webview capture timed out")
	// ErrCaptureBusy 表示同一 WebView 上一次阻塞截图仍在途，拒绝并发叠加新的阻塞协程。
	ErrCaptureBusy = errors.New("webview capture already in flight")
	// ErrDriverUnavailable 表示底层 WebView 驱动不可用。
	ErrDriverUnavailable = errors.New("browser: webview driver unavailable")
	// ErrLeaseRevoked 表示请求的插件实例租约无效或已撤销。
	ErrLeaseRevoked = errors.New("web: plugin lease is inactive or revoked")
	// ErrLocalHTMLRejected 表示本地文件不是受允许的单 .html/.htm 文件或触及敏感路径限制。
	ErrLocalHTMLRejected = errors.New("preview: only single local .html/.htm files are allowed")
)

// CaptureGate 保证单个 WebView 实例同一时刻最多只有 1 个在途阻塞截图操作，支持 ctx.Done() 与超时退出。
type CaptureGate struct {
	inFlight atomic.Bool
}

type captureResult struct {
	data []byte
	err  error
}

// Run 在上下文取消、超时与单实例防重入闸门下执行 fn；timeout <= 0 时仅响应 ctx.Done()。
func (g *CaptureGate) Run(ctx context.Context, timeout time.Duration, fn func() ([]byte, error)) ([]byte, error) {
	if fn == nil {
		return nil, errors.New("webview capture function is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g != nil && !g.inFlight.CompareAndSwap(false, true) {
		return nil, ErrCaptureBusy
	}

	resCh := make(chan captureResult, 1)
	go func() {
		defer func() {
			if g != nil {
				g.inFlight.Store(false)
			}
		}()
		data, err := fn()
		resCh <- captureResult{data: data, err: err}
	}()

	var timer *time.Timer
	var timerCh <-chan time.Time
	if timeout > 0 {
		timer = time.NewTimer(timeout)
		defer timer.Stop()
		timerCh = timer.C
	}
	select {
	case res := <-resCh:
		return res.data, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timerCh:
		return nil, ErrCaptureTimeout
	}
}

// WebViewSessionKind 标识 WebView 所绑定的物理隔离会话分区类型。
type WebViewSessionKind string

const (
	// SessionEphemeral 表示零落盘临时隔离会话（供 plume-preview 沙箱预览独占）。
	SessionEphemeral WebViewSessionKind = "ephemeral"
	// SessionPersistentBrowser 表示持久化独立分区 "plume-browser"（供内置浏览器独占）。
	SessionPersistentBrowser WebViewSessionKind = "plume-browser"
)

// Lease 唯一标识一次插件运行实例对宿主 WebView 与协议资源的持有租约。
type Lease struct {
	PluginID    string `json:"pluginId"`
	InstanceGen uint64 `json:"instanceGen"`
}

// Valid 报告租约是否包含非空插件标识与正数运行世代号。
func (l Lease) Valid() bool {
	return strings.TrimSpace(l.PluginID) != "" && l.InstanceGen > 0
}

// Normalize 返回去除空白后的规范租约值。
func (l Lease) Normalize() Lease {
	return Lease{PluginID: strings.TrimSpace(l.PluginID), InstanceGen: l.InstanceGen}
}

// PageBinding 描述原生 WebView 页面与插件租约、会话、资源及表面挂载世代的强绑定五元组。
type PageBinding struct {
	Lease      Lease  `json:"lease"`
	SessionID  string `json:"sessionId"`
	ResourceID string `json:"resourceId"`
	SurfaceID  string `json:"surfaceId"`
	MountSeq   uint64 `json:"mountSeq"`
}

// Valid 报告五元组绑定字段是否完整合法。
func (b PageBinding) Valid() bool {
	return b.Lease.Valid() &&
		strings.TrimSpace(b.SessionID) != "" &&
		strings.TrimSpace(b.ResourceID) != "" &&
		strings.TrimSpace(b.SurfaceID) != "" &&
		b.MountSeq > 0
}

// Normalize 返回规范化空白后的五元组绑定副本。
func (b PageBinding) Normalize() PageBinding {
	return PageBinding{
		Lease:      b.Lease.Normalize(),
		SessionID:  strings.TrimSpace(b.SessionID),
		ResourceID: strings.TrimSpace(b.ResourceID),
		SurfaceID:  strings.TrimSpace(b.SurfaceID),
		MountSeq:   b.MountSeq,
	}
}

// WebViewFactory 抽象指定窗口内创建原生 *mygo.WebView 的工厂函数。
type WebViewFactory func(mygo.WebViewOptions) (*mygo.WebView, error)

// NormalizeSessionID 将空白会话标识归一化为共享草稿池 "_default"。
func NormalizeSessionID(sessionID string) string {
	s := strings.TrimSpace(sessionID)
	if s == "" {
		return "_default"
	}
	return s
}
