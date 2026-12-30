// preview_types.go 定义交互网页预览常量、错误哨兵、快照与旋钮数据模型，
// 以及底层预览页面句柄契约 PageHandle、PageCreateRequest 与协议入口地址构造 SnapshotURL。
package preview

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	webpage "plume/internal/app/desktop/bridge/web/page"
)

const (
	// PreviewPluginID 是交互网页预览插件的保留标识。
	PreviewPluginID = "plume.preview"
	// PreviewPanelKind 是交互网页移入右侧面板后的面板类型标识。
	PreviewPanelKind = "web-preview"
	// PreviewScheme 是服务交互网页预览与受限桥接通信的自定义 WebView 协议名。
	PreviewScheme = "plume-preview"

	// MaxStateBytes 限制单个交互网页快照的 plume.state JSON 体积（16 KiB）。
	MaxStateBytes = 16 * 1024
	// MaxTweakGroups 限制 plume.tweak 旋钮栏最大分组数量。
	MaxTweakGroups = 12
	// MaxTweakControls 限制每个分组内最大控件数量。
	MaxTweakControls = 12
	// MaxTweakOptions 限制单个下拉控件最大选项数量。
	MaxTweakOptions = 12
	// MaxSendChars 限制 plume.send(text) 单次发送的最大 Unicode 字符数。
	MaxSendChars = 2000
	// MaxSnapshotHeightPx 限制整页分段滚屏拼接 PNG 的最大像素高度。
	MaxSnapshotHeightPx = 32767
	// MaxSnapshotWidthPx 限制整页截图拼接画布的最大像素宽度。
	MaxSnapshotWidthPx = 16384
	// MaxSnapshotPixels 限制整页截图拼接画布的最大总像素面积（防 OOM）。
	MaxSnapshotPixels = 64_000_000
	// MaxSnapshotSlices 限制分段滚屏截屏的最大切片数。
	MaxSnapshotSlices = 64
	// MinSnapshotStepPx 限制分段滚屏截屏的单次最小滚动步长（像素）。
	MinSnapshotStepPx = 100
	// MaxSnapshotIDLen 限制快照 ID 最大长度（配合 ^[a-z0-9-]+$ 杜绝 CSP 头注入）。
	MaxSnapshotIDLen = 64
	// ResizeDebounce 限制卡片/面板拖动改宽时的重排防抖时长（0.14 秒）。
	ResizeDebounce = 140 * time.Millisecond

	// MaxActiveChatCardWebViews 限制对话流中同时存活的预览卡片 WebView 硬上限。
	MaxActiveChatCardWebViews = 4
	// MaxActivePanelWebViews 限制面板/独立窗中同时存活的预览 WebView 硬上限。
	MaxActivePanelWebViews = 6
)

var (
	// ErrSnapshotNotFound 表示目标交互网页快照不存在或归属其他会话。
	ErrSnapshotNotFound = errors.New("preview: snapshot not found")
	// ErrInvalidSnapshotID 表示快照 ID 非法（仅允许 ^[a-z0-9-]+$ 且长度 <= 64）。
	ErrInvalidSnapshotID = errors.New("preview: snapshot id must match ^[a-z0-9-]+$ (max 64 chars)")
	// ErrInvalidSource 表示快照来源缺失或同时冲突。
	ErrInvalidSource = errors.New("preview: specify html, files, path, or a checked id")
	// ErrStateTooLarge 表示 plume.state JSON 体积超过 16 KiB 硬上限。
	ErrStateTooLarge = errors.New("preview: plume.state exceeds 16 KB limit")
	// ErrInvalidStateJSON 表示 plume.state 不是合法 JSON。
	ErrInvalidStateJSON = errors.New("preview: plume.state must be valid JSON")
	// ErrTweakLimitExceeded 表示 plume.tweak 超出 12x12x12 限额或定义非法。
	ErrTweakLimitExceeded = errors.New("preview: plume.tweak exceeds 12x12x12 limits or has invalid control")
	// ErrSendTooLong 表示 plume.send(text) 超过 2000 字符上限。
	ErrSendTooLong = errors.New("preview: plume.send exceeds 2000 character limit")
	// ErrSendUntrusted 表示 plume.send(text) 未由真实用户点击或表单提交触发。
	ErrSendUntrusted = errors.New("preview: plume.send requires a real user click or submit gesture")
	// ErrSendReadOnly 表示当前会话处于只读状态，禁止通过 plume.send 发起新消息。
	ErrSendReadOnly = errors.New("preview: plume.send is disabled in read-only sessions")
	// ErrPublishUnchecked 表示仅传 id 发布时目标快照尚未通过无异常的 check:true 预检。
	ErrPublishUnchecked = errors.New("preview: snapshot must pass check:true with zero errors before publishing by id")
	// ErrSnapshotTooTall 表示整页截图拼接高度超过 32767 px 上限。
	ErrSnapshotTooTall = errors.New("preview: full-page snapshot exceeds 32767 px height limit")
	// ErrSnapshotTooLarge 表示整页截图宽度、总像素面积或切片数超出安全上限。
	ErrSnapshotTooLarge = errors.New("preview: full-page snapshot exceeds safe width, pixel area, or slice limit")
	// ErrPreviewBusy 表示同一预览槽正在创建，调用方可稍后重试。
	ErrPreviewBusy = errors.New("preview: surface creation in progress, retry later")
)

// PoolStats 描述当前活跃 WebView 池的占用与硬上限统计。
type PoolStats struct {
	ActiveChatCards int `json:"activeChatCards"`
	ActivePanels    int `json:"activePanels"`
	MaxChatCards    int `json:"maxChatCards"`
	MaxPanels       int `json:"maxPanels"`
}

// PreviewSourceKind 标识预览快照的内容来源。
type PreviewSourceKind string

const (
	// SourceHTML 表示内联 HTML 字符串来源。
	SourceHTML PreviewSourceKind = "html"
	// SourceFiles 表示多文件虚拟映射来源。
	SourceFiles PreviewSourceKind = "files"
	// SourceLocalPath 表示受控校验后的本机单 .html/.htm 文件路径来源。
	SourceLocalPath PreviewSourceKind = "path"
)

// TweakControlType 枚举 plume.tweak 支持的原生旋钮控件类型。
type TweakControlType string

const (
	// TweakSlider 表示滑块控件。
	TweakSlider TweakControlType = "slider"
	// TweakNumber 表示数值输入控件。
	TweakNumber TweakControlType = "number"
	// TweakToggle 表示布尔开关控件。
	TweakToggle TweakControlType = "toggle"
	// TweakSelect 表示下拉选项控件。
	TweakSelect TweakControlType = "select"
	// TweakColor 表示颜色选择控件。
	TweakColor TweakControlType = "color"
	// TweakText 表示单行文本控件。
	TweakText TweakControlType = "text"
)

// TweakOption 描述下拉控件的单个选项。
type TweakOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// TweakControl 描述单个可调参数控件定义与当前值。
type TweakControl struct {
	Key     string           `json:"key"`
	Label   string           `json:"label"`
	Type    TweakControlType `json:"type"`
	Value   any              `json:"value,omitempty"`
	Min     float64          `json:"min,omitempty"`
	Max     float64          `json:"max,omitempty"`
	Step    float64          `json:"step,omitempty"`
	Options []TweakOption    `json:"options,omitempty"`
}

// TweakGroup 描述 plume.tweak 旋钮栏的一个参数分组。
type TweakGroup struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Controls []TweakControl `json:"controls"`
}

// TweakSchema 是完整校验后的旋钮栏定义。
type TweakSchema struct {
	Groups []TweakGroup `json:"groups"`
}

// PreviewSnapshot 描述交互网页的完整快照与持久状态（JSON 字段与历史落盘格式完全一致）。
type PreviewSnapshot struct {
	ID              string            `json:"id"`
	SessionID       string            `json:"sessionId"`
	Title           string            `json:"title"`
	SourceKind      PreviewSourceKind `json:"sourceKind"`
	HTML            string            `json:"html,omitempty"`
	Files           map[string]string `json:"files,omitempty"`
	Text            string            `json:"text,omitempty"` // 网页里看得见的文字，供复制与导出
	LocalPath       string            `json:"localPath,omitempty"`
	AllowedRoots    []string          `json:"allowedRoots,omitempty"`
	Height          int               `json:"height,omitempty"`
	Checked         bool              `json:"checked"`
	CheckedOK       bool              `json:"checkedOk"`
	LastCheckErrors []string          `json:"lastCheckErrors,omitempty"`
	Published       bool              `json:"published"`
	State           json.RawMessage   `json:"state,omitempty"`
	Tweak           *TweakSchema      `json:"tweak,omitempty"`
	StateVersion    int64             `json:"stateVersion,omitempty"`
	DirtyForModel   bool              `json:"dirtyForModel,omitempty"`
	UpdatedAt       time.Time         `json:"updatedAt"`
}

// PreviewCheckResult 描述离屏预检（check:true）采集到的运行期诊断与渲染快照。
type PreviewCheckResult struct {
	ScreenshotPNG []byte   `json:"-"`
	Text          string   `json:"-"`
	Exceptions    []string `json:"exceptions,omitempty"`
	ConsoleErrors []string `json:"consoleErrors,omitempty"`
	LayoutIssues  []string `json:"layoutIssues,omitempty"`
	Height        int      `json:"height"`
	Width         int      `json:"width,omitempty"`
}

// AllErrors 合并未捕获异常、控制台错误与版面毛病，用于判断是否允许发布。
func (r PreviewCheckResult) AllErrors() []string {
	return slices.Concat(r.Exceptions, r.ConsoleErrors, r.LayoutIssues)
}

// OK 返回离屏预检是否没有任何异常、控制台错误与版面毛病。
func (r PreviewCheckResult) OK() bool {
	return len(r.Exceptions) == 0 && len(r.ConsoleErrors) == 0 && len(r.LayoutIssues) == 0
}

// PreviewPageEvent 是正文中的网页报回的变化：内容高度，或指针是否在其上方。
type PreviewPageEvent struct {
	Height   int
	HasHover bool
	Inside   bool
}

// PreviewStateChangeSummary 描述单条待下轮用户消息注入给模型的 plume.state 变更摘要。
type PreviewStateChangeSummary struct {
	SnapshotID string          `json:"snapshotId"`
	Title      string          `json:"title"`
	State      json.RawMessage `json:"state"`
	Version    int64           `json:"version"`
}

// PreviewCreateRequest 描述创建、更新、预检或发布预览快照的参数。
type PreviewCreateRequest struct {
	ID         string            `json:"id,omitempty"`
	SessionID  string            `json:"sessionId,omitempty"`
	Title      string            `json:"title,omitempty"`
	HTML       string            `json:"html,omitempty"`
	Files      map[string]string `json:"files,omitempty"`
	Path       string            `json:"path,omitempty"`
	Height     int               `json:"height,omitempty"`
	Check      bool              `json:"check,omitempty"`
	State      json.RawMessage   `json:"state,omitempty"`
	CWD        string            `json:"-"`
	ExtraRoots []string          `json:"-"`
}

// PageHandle 封装底层原生 WebView 或无头假预览页面的最小受控操作契约。
type PageHandle interface {
	WebView() *mygo.WebView
	Page() *mygo.Page
	SessionKind() webpage.WebViewSessionKind
	Untrusted() bool
	DevToolsMode() mygo.DevTools
	PreloadAllFrames() bool
	LoadURL(rawURL string) error
	EvalContext(ctx context.Context, code string) (any, error)
	CapturePage() ([]byte, error)
	CaptureGate() *webpage.CaptureGate
	IsDestroyed() bool
	Destroy()
}

// PageCreateRequest 描述预览页或受控 WebView 页面的创建参数。
type PageCreateRequest struct {
	Binding          webpage.PageBinding
	SessionKind      webpage.WebViewSessionKind
	URL              string
	PreloadScript    string
	PreloadAllFrames bool
	DevTools         mygo.DevTools
	SwipeNavigation  bool
	IsCheck          bool
	Inline           bool // 嵌在正文中：滚轮交给对话
	Factory          webpage.WebViewFactory
	OnFinishLoad     chan<- struct{}
	OnBeforeLoad     func(pg *mygo.Page) error
}

// SnapshotURL 返回指定预览快照在 plume-preview 自定义协议下的入口地址。
func SnapshotURL(snapshotID string) string {
	return PreviewScheme + "://" + strings.TrimSpace(snapshotID) + "/index.html"
}
