// types.go 定义隔离 HTML 插件 WebView 宿主（plume-plugin-ui://）的跨文件共享契约、
// 视图实例与原生 WebView 句柄适配器、TSX 无锁桥接钩子、请求类型与资源上限常量。
package htmlhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	// PluginUIScheme 是外部插件 HTML 视图专用的隔离内存协议名。
	PluginUIScheme = "plume-plugin-ui"
	// MaxActiveCardWebViews 是单个窗口对话流中同时活跃的插件卡片 WebView 硬上限。
	MaxActiveCardWebViews = 4
	// MaxActivePanelWebViews 是全局右侧面板与左侧独立页同时活跃的插件 WebView LRU 上限。
	MaxActivePanelWebViews = 6
	// MaxBridgeRequestBytes 是单次 /__plume_bridge POST 载荷上限（256 KiB）。
	MaxBridgeRequestBytes = 256 * 1024
	// MaxGestureRequestBytes 是单次 /__plume_gesture POST 载荷上限（4 KiB）。
	MaxGestureRequestBytes = 4 * 1024
	// MaxFileStreamBytes 是 /__plume_file 受控只读文档与媒体预览流单文件上限（16 MiB）。
	MaxFileStreamBytes = 16 * 1024 * 1024
	// UnmountAllMountSeq 表示无上界全量回收目标插件全部挂载（与同步采样水位 0 严格区分）。
	UnmountAllMountSeq uint64 = math.MaxUint64

	externalSlotPrefix        = "ext:"
	maxWebViewConsoleLogBytes = 512
)

var (
	// ErrManagerClosed 表示插件 WebView 管理器已关闭，拒绝继续挂载。
	ErrManagerClosed = errors.New("pluginui manager closed")
	// ErrWebViewUnavailable 表示当前运行环境无可用原生 WebView 后端。
	ErrWebViewUnavailable = errors.New("native webview unavailable")
)

// WebViewHandle 封装隔离插件 WebView 的最小可控句柄，生产由 *mygo.WebView 实装，测试可注入无头假实现。
type WebViewHandle interface {
	WebView() *mygo.WebView
	Page() *mygo.Page
	LoadURL(rawURL string) error
	Eval(js string) error
	IsDestroyed() bool
	Destroy()
}

// WebViewFactory 按目标窗口与隔离参数创建插件 WebView 句柄。
type WebViewFactory func(win *mygo.Window, opts mygo.WebViewOptions) (WebViewHandle, error)

// ManagerConfig 配置隔离 HTML 插件 WebView 宿主的运行时门面、请求解析、媒体读取与宿主回调。
type ManagerConfig struct {
	Runtime            RuntimeFacade
	HostActionFn       func(ctx context.Context, pluginID string, act uischema.HostAction) (json.RawMessage, error)
	OpenExternalFn     func(ctx context.Context, rawURL, sessionID string) error
	ResolveRequestFn   func(ctx context.Context, pluginID, surfaceID, requestID, decision string, payload json.RawMessage) (json.RawMessage, error)
	ResolveMediaFileFn func(pluginID, surfaceID, mediaRef string) (string, string, error)
	SessionIDFn        func() string
	OnResize           func(surfaceID string, height float32)
	OnError            func(pluginID string, err error)
	OnErrorToast       func(msg string)
	OnTSXConsole       func(pluginID, level, message string)
	OnInvalidate       func()
	WebViewFactory     WebViewFactory
	NativeSlotGraceDur time.Duration
}

// TSXHooks 聚合外部 TSX 宿主向 Manager 注册的无锁只读与分发回调（原子替换，零互斥锁且零反向依赖 tsxhost）。
type TSXHooks struct {
	Publish           func(pluginID, instanceGen string, body pluginapi.UIPublishBody) bool
	UnmountCard       func(surfaceID, reason string)
	Identity          func(surfaceID string) (pluginID, instanceGen string, mountSeq uint64, slotKind pluginapi.UISlotKind, ok bool)
	WaitIdentity      func(ctx context.Context, pluginID, surfaceID string) (instanceGen string, mountSeq uint64, ok bool, err error)
	WindowOwner       func(surfaceID string) (windowID string, popout, ok bool)
	DispatchHostEvent func(slot pluginapi.UISlotKind, pluginID, sessionID, event string, payload json.RawMessage) int
	UpdateToolCard    func(surfaceID string, raw json.RawMessage) (handled, pushed bool)
}

// BridgeRequest 描述隔离页面经 window.plume 向 /__plume_bridge 提交的结构化桥接请求。
type BridgeRequest struct {
	Kind         string          `json:"kind"`
	Method       string          `json:"method,omitempty"`
	Key          string          `json:"key,omitempty"`
	Value        json.RawMessage `json:"value,omitempty"`
	Args         json.RawMessage `json:"args,omitempty"`
	SessionID    string          `json:"sessionId,omitempty"`
	Action       string          `json:"action,omitempty"`
	Target       string          `json:"target,omitempty"`
	Payload      map[string]any  `json:"payload,omitempty"`
	GestureToken string          `json:"gestureToken,omitempty"`
	Height       float64         `json:"height,omitempty"`
	Text         string          `json:"text,omitempty"`
	RequestID    string          `json:"requestId,omitempty"`
	Decision     string          `json:"decision,omitempty"`
}

// SurfaceDescriptor 描述一个待挂载或已挂载的插件 HTML 视图实例。
type SurfaceDescriptor struct {
	PluginID, DisplayName, Generation, SurfaceID, SlotID string
	Slot                                                 uischema.SlotKind
	Entry, Title, Icon, SessionID, DocumentPath          string
	WindowID                                             string
	Popout                                               bool
	NewWebView                                           func(mygo.WebViewOptions) *mygo.WebView
	InitialContext                                       json.RawMessage
	Order                                                int
	PreferredHeight                                      float32
	MultiInstance                                        bool
}

// SlotMeta 记录外部插件经 setBadge/setTitle/setUnread 动态更新的实时槽位与面板元数据。
type SlotMeta struct {
	PluginID   string
	Title      string
	HasTitle   bool
	BadgeCount int
	HasBadge   bool
	Unread     bool
	HasUnread  bool
	mountSeq   uint64
}

// BridgeReceiver 由 Manager 实现并注册给 protocol.go，确保零跨包依赖与无头可测性。
type BridgeReceiver interface {
	AuthorizeCallerPage(pluginID, surfaceID string, caller *mygo.Page) bool
	ResolveStagedFile(pluginID, surfaceID, relPath string) (absPath string, allowed bool)
	OpenUIAsset(pluginID, surfaceID, relPath string) (rc io.ReadCloser, size int64, status int)
	ResolveThemeCSS(pluginID, surfaceID string) string
	ResolveDocumentFile(pluginID, surfaceID, requestedPath string) (absPath string, allowed bool)
	ResolveMediaFile(pluginID, surfaceID, mediaRef string) (absPath, mimeType string, err error)
	IssueGestureToken(pluginID, surfaceID string, caller *mygo.Page, eventType string) (string, error)
	HandleBridgeCall(ctx context.Context, pluginID, surfaceID string, caller *mygo.Page, req BridgeRequest) (json.RawMessage, error)
}

// RuntimeFacade 抽象 htmlhost 依赖的最小外部插件运行时能力，支持无头测试注入假后端。
type RuntimeFacade interface {
	StagedUIAssets(pluginID string) (dir, generation string, assets []pluginapi.AssetDigest, ok bool)
	MountUI(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error)
	UnmountUI(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error
	InvokeUIRPC(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error)
	InvokeCapability(ctx context.Context, pluginID string, cap pluginapi.Capability, action, sessionID string, payload json.RawMessage) (json.RawMessage, error)
}

type pageBinding struct{ pluginID, surfaceID string }

// SurfaceInstance 表示一个已挂载的隔离 HTML 插件视图实例快照。
type SurfaceInstance struct {
	desc               SurfaceDescriptor
	instanceGeneration string
	win                *mygo.Window
	handle             WebViewHandle
	page               *mygo.Page
	mountCancel        context.CancelFunc
	mountDone          chan struct{}
	mountErr           error
	mountSeq           uint64
	visible            bool
	ready              bool
	height             float32
	lastUsedSeq        uint64
}

// WebView 返回底层原生 *mygo.WebView（无头假句柄或已销毁时返回 nil）。
func (s *SurfaceInstance) WebView() *mygo.WebView {
	if s == nil || s.handle == nil || s.handle.IsDestroyed() {
		return nil
	}
	return s.handle.WebView()
}

// Page 返回该实例绑定的 *mygo.Page。
func (s *SurfaceInstance) Page() *mygo.Page {
	if s == nil {
		return nil
	}
	return s.page
}

// MountSeq 返回该视图实例分配的单调挂载序号。
func (s *SurfaceInstance) MountSeq() uint64 {
	if s == nil {
		return 0
	}
	return s.mountSeq
}

// IsDestroyed 报告该视图实例的底层 WebView 句柄是否已销毁或为空。
func (s *SurfaceInstance) IsDestroyed() bool {
	return s == nil || s.handle == nil || s.handle.IsDestroyed()
}

// NativeWebView 提取底层可供 ui.WebView 挂载的原生视图句柄（兼容测试替身实现 NativeWebView 接口）。
func (s *SurfaceInstance) NativeWebView() ui.NativeWebView {
	if s == nil || s.handle == nil || s.handle.IsDestroyed() {
		return nil
	}
	if wv := s.handle.WebView(); wv != nil {
		return wv
	}
	if nv, ok := s.handle.(interface{ NativeWebView() ui.NativeWebView }); ok {
		return nv.NativeWebView()
	}
	return nil
}

type realWebViewHandle struct{ wv *mygo.WebView }

func (r realWebViewHandle) WebView() *mygo.WebView { return r.wv }
func (r realWebViewHandle) IsDestroyed() bool      { return r.wv == nil || r.wv.IsDestroyed() }
func (r realWebViewHandle) Page() *mygo.Page {
	if r.wv == nil {
		return nil
	}
	return r.wv.Page()
}
func (r realWebViewHandle) LoadURL(rawURL string) error {
	if pg := r.Page(); pg != nil {
		return pg.LoadURL(rawURL)
	}
	return errors.New("webview page unavailable")
}
func (r realWebViewHandle) Eval(js string) error {
	if pg := r.Page(); pg != nil {
		_, err := pg.Eval(js)
		return err
	}
	return nil
}
func (r realWebViewHandle) Destroy() {
	if r.wv != nil && !r.wv.IsDestroyed() {
		r.wv.Destroy()
	}
}

func isAllowedSurfaceNavigation(pluginID, rawURL string) bool {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, PluginUIScheme) && strings.EqualFold(u.Host, pid)
}

func sanitizeWebViewConsoleText(msg mygo.ConsoleMessage) string {
	raw := strings.TrimSpace(msg.Text)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxWebViewConsoleLogBytes))
	for _, r := range raw {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f:
			continue
		default:
			if b.Len()+len(string(r)) > maxWebViewConsoleLogBytes {
				return b.String() + "…"
			}
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return ""
	}
	if u := strings.TrimSpace(msg.URL); u != "" && msg.Line > 0 {
		return fmt.Sprintf("%s (%s:%d)", out, u, msg.Line)
	}
	return out
}

func hardenWebViewPage(wv *mygo.WebView, pluginID string, onError func(string, error), onConsole func(string, string, string)) {
	if wv == nil {
		return
	}
	pg := wv.Page()
	if pg == nil {
		return
	}
	pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	pg.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	// 隔离插件 HTML 页面不得绕过宿主能力网关弹出裸系统文件选择框。
	pg.OnFileChooser(func(fc *mygo.FileChooser) { fc.Cancel() })
	// 显式锁定同源导航，既防止 Untrusted 页面跳转外站，也避免 MyGo 单布尔 programmatic 竞态误取消首屏加载。
	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e != nil && !isAllowedSurfaceNavigation(pluginID, e.URL) {
			e.PreventDefault()
		}
	})
	bindWebViewDiagnostics(pg, pluginID, onError, onConsole)
}

func bindWebViewDiagnostics(pg *mygo.Page, pluginID string, onError func(string, error), onConsole func(string, string, string)) {
	if onConsole != nil || onError != nil {
		pg.OnConsoleMessage(func(msg mygo.ConsoleMessage) {
			text := sanitizeWebViewConsoleText(msg)
			if text == "" {
				return
			}
			if onConsole != nil {
				lvl := string(msg.Level)
				if lvl == "" {
					lvl = string(mygo.ConsoleLog)
				}
				onConsole(pluginID, lvl, text)
			} else if msg.Level == mygo.ConsoleError && onError != nil {
				onError(pluginID, fmt.Errorf("webview console error: %s", text))
			}
		})
	}
	if onError != nil {
		pg.OnDidFailLoad(func(loadErr *mygo.LoadError) {
			if loadErr != nil {
				onError(pluginID, fmt.Errorf("webview load failed (%d): %s (%s)", loadErr.Code, loadErr.Description, loadErr.URL))
			}
		})
	}
}

func normalizeDescriptor(desc SurfaceDescriptor) (SurfaceDescriptor, error) {
	desc.PluginID, desc.SurfaceID = strings.TrimSpace(desc.PluginID), strings.TrimSpace(desc.SurfaceID)
	desc.SlotID, desc.WindowID = strings.TrimSpace(desc.SlotID), strings.TrimSpace(desc.WindowID)
	desc.InitialContext = bytes.Clone(bytes.TrimSpace(desc.InitialContext))
	if desc.Entry = strings.TrimSpace(desc.Entry); desc.Entry == "" {
		desc.Entry = defaultEntryPath
	}
	if desc.PluginID == "" || desc.SurfaceID == "" {
		return SurfaceDescriptor{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "pluginId and surfaceId are required")
	}
	if !desc.Slot.IsHTMLSurface() {
		return SurfaceDescriptor{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "slot is not an HTML surface slot")
	}
	return desc, nil
}

func isCardSlot(slot uischema.SlotKind) bool {
	switch slot {
	case uischema.SlotToolCard, uischema.SlotRequestCard, uischema.SlotCodeBlock,
		uischema.SlotConversationCard:
		return true
	default:
		return false
	}
}
