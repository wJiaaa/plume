// types.go 定义原生浏览器设置页的模块标识、快照 DTO、窄 Host 契约及跨帧浮层句柄 State。
package browser

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/browserdata"
)

const (
	// PluginID 是内置浏览器原生模块在统一目录与偏好开关中的稳定标识。
	PluginID = "plume.browser"
	// DefaultVersion 是内置浏览器原生模块在插件目录中展示的语义版本。
	DefaultVersion = "1.0.0"

	defaultZoom = 1.0
)

// ChromeProfile 描述单个可同步的 macOS Chrome 用户配置目录。
type ChromeProfile struct {
	Dir         string
	DisplayName string
	Active      bool
	HasCookies  bool
}

// ChromeSyncStatus 描述 macOS Chrome 登录态单向同步的实时状态。
type ChromeSyncStatus struct {
	Supported      bool
	Enabled        bool
	NeedsFDA       bool
	Paused         bool
	SyncedCount    int
	LastSyncAtUnix int64
	ActiveProfile  string
	LastErrMessage string
}

// Snapshot 汇总浏览器设置页所需的单一权威快照（browser.json 配置、Chrome 目录列表与同步状态）。
type Snapshot struct {
	Settings       browserdata.BrowserSettings
	ChromeProfiles []ChromeProfile
	ChromeSync     *ChromeSyncStatus
}

// Host 定义浏览器原生设置页向设置宿主申请的最小强类型依赖契约（主线程独占，零互斥锁）。
type Host struct {
	BaseCtx          func() context.Context `wire:"optional"`
	Shown            func() bool            `wire:"optional"`
	WatchSettingsRev func() uint64
	RunAsync         func(work func() error, onDone func(error)) `wire:"optional"`

	LoadSnapshot  func(ctx context.Context) (Snapshot, error)
	SaveSettings  func(ctx context.Context, next browserdata.BrowserSettings) (Snapshot, error)
	ListProfiles  func(ctx context.Context) (Snapshot, error)
	SyncChromeNow func(ctx context.Context) (Snapshot, error)
	ClearSiteData func(ctx context.Context) (Snapshot, error)
	OpenURL       func(rawURL string) error
	NotifyToast   func(level, title, body string) `wire:"optional"`
	OnMutated     func()
}

// State 持有浏览器设置页跨渲染帧的浮层句柄，供设置弹窗统一查询阻塞确认弹窗与收起浮层（主线程独占、零锁）。
type State struct {
	active     *settingsViewState
	overlaySig *ui.Signal[uint64]
}

// NewState 构造空的浏览器设置页状态句柄。
func NewState() *State {
	return &State{
		overlaySig: ui.NewSignal[uint64](0),
	}
}

func (s *State) bumpOverlay() {
	if s == nil || s.overlaySig == nil {
		return
	}
	s.overlaySig.Set(s.overlaySig.Peek() + 1)
}

// HasChildOverlay 响应式报告浏览器设置页当前是否展开了确认或编辑弹窗。
func (s *State) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	if s.overlaySig != nil {
		_ = s.overlaySig.Get()
	}
	if s.active == nil || s.active.disposed {
		return false
	}
	return s.active.hasBlockingDialog()
}

// ResetOverlays 关闭浏览器设置页中所有展开中的确认与编辑浮层。
func (s *State) ResetOverlays() {
	if s == nil || s.active == nil {
		return
	}
	s.active.resetAllOverlays()
}

func normalizeSnapshot(snap Snapshot) Snapshot {
	out := snap
	out.Settings = snap.Settings.Normalize()
	if out.ChromeProfiles == nil {
		out.ChromeProfiles = []ChromeProfile{}
	} else {
		out.ChromeProfiles = append([]ChromeProfile(nil), out.ChromeProfiles...)
	}
	if snap.ChromeSync != nil {
		cp := *snap.ChromeSync
		out.ChromeSync = &cp
	}
	return out
}

func formatZoomPercent(z float64) string {
	if z <= 0 {
		z = defaultZoom
	}
	return fmt.Sprintf("%d%%", int(math.Round(z*100)))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
