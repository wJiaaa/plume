// Package screenshot 实现 plume.screenshot 全局截屏内置插件的 L3 原生宿主适配：
// 注册系统全局热键（默认 Alt+A，冲突首次提示）、在后台协程检查与引导 macOS 屏幕录制权限、
// 打开无边框透明置顶定格选区窗（选区/选窗/放大镜取色/8工具标注/完成写剪贴板与可选存盘/下载桌面/置顶钉图小窗），
// 并向设置页 SecScreenshot 贡献原生配置表单。
// plugin.go 定义 Plugin 结构体、生命周期、权限异步探测与全局热键集成。
package screenshot

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	"plume/internal/ui/tokens/icons"
)

const screenshotPluginPriority = 65

var (
	_ stateplugins.BuiltinPlugin              = (*Plugin)(nil)
	_ stateplugins.Prioritized                = (*Plugin)(nil)
	_ stateplugins.SettingsContributor        = (*Plugin)(nil)
	_ stateplugins.SettingsOverlayContributor = (*Plugin)(nil)
)

// WindowHandle 抽象截屏覆盖窗与钉图窗句柄，生产由 *mygo.Window 满足，单测可注入轻替身。
type WindowHandle interface {
	Close()
	Focus()
	OnClosed(fn func()) func()
}

// WindowFactory 抽象窗口创建函数，默认走 mygo.NewWindow。
type WindowFactory func(opts mygo.WindowOptions) WindowHandle

type mygoHotkeyBinder struct{}

func (mygoHotkeyBinder) Register(acc string, fn func()) error {
	if !mygo.App.IsReady() {
		return nil
	}
	return mygo.GlobalShortcut.Register(acc, fn)
}

func (mygoHotkeyBinder) Unregister(acc string) {
	if !mygo.App.IsReady() {
		return
	}
	mygo.GlobalShortcut.Unregister(acc)
}

// Plugin 是 plume.screenshot 全局截屏内置插件的 L3 宿主适配器。
type Plugin struct {
	app *state.App

	mu            sync.RWMutex
	host          stateplugins.HostContext
	settings      domain.Settings
	hotkeys       *domain.HotkeyController
	binder        domain.HotkeyBinder
	winFactory    WindowFactory
	enabled       atomic.Bool
	capturing     atomic.Bool
	permChecked   atomic.Bool
	permGranted   atomic.Bool
	guideRunning  atomic.Bool
	activeCapture *captureSession
	captureWin    WindowHandle
	pinWins       []WindowHandle

	uiMu          sync.Mutex
	shortcutDraft string
	shortcutH     ui.Handle
}

// New 构造绑定指定应用状态的全局截屏内置插件实例。
func New(a *state.App) *Plugin {
	return &Plugin{
		app:        a,
		settings:   domain.Settings{Shortcut: domain.DefaultShortcut},
		binder:     mygoHotkeyBinder{},
		winFactory: defaultWindowFactory,
	}
}

// Manifest 声明 plume.screenshot 的身份、双语名称简介、分类与相机图标。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.ShotPluginName() },
		Desc:           func(m locales.Messages) string { return m.ShotPluginDesc() },
		Category:       stateplugins.CategoryWorkflow,
		Icon:           icons.Camera,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"settings", "global.shortcut"},
	}
}

// Priority 返回插件贡献派发顺序。
func (p *Plugin) Priority() int { return screenshotPluginPriority }

// SetTestHooks 允许无头单元测试替换热键绑定器与窗口工厂。
func (p *Plugin) SetTestHooks(binder domain.HotkeyBinder, winFactory WindowFactory) {
	p.mu.Lock()
	if binder != nil {
		p.binder = binder
	}
	if winFactory != nil {
		p.winFactory = winFactory
	}
	p.mu.Unlock()
}

// Activate 激活全局截屏插件：加载设置、同步输入框快捷按钮偏好、注册全局热键、挂接 Bus 入口并异步探测录屏权限。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	cfg := domain.Settings{Shortcut: domain.DefaultShortcut}
	if ctx != nil && ctx.Prefs() != nil {
		_ = ctx.Prefs().Load(&cfg)
	}
	cfg = cfg.Normalized()
	if p.app != nil && p.app.Prefs.ScreenshotInComposer != nil {
		cfg.ShowInComposer = *p.app.Prefs.ScreenshotInComposer
	}

	p.mu.Lock()
	p.host = ctx
	p.settings = cfg
	binder := p.binder
	if binder == nil {
		binder = mygoHotkeyBinder{}
	}
	ctrl := domain.NewHotkeyController(binder, cfg.ConflictNotified)
	p.hotkeys = ctrl
	p.mu.Unlock()

	p.uiMu.Lock()
	p.shortcutDraft = cfg.Shortcut
	p.uiMu.Unlock()

	p.enabled.Store(true)
	if p.app != nil {
		p.app.Bus.OpenGlobalScreenshot = p.TriggerCapture
	}

	// 生产启动阶段 Activate 早于 App.Run() 时经 WhenReady 延迟注册全局热键，防止触发 needsApp panic；
	// 注入自定义测试 binder 或 App 已就绪时立即绑定并做首次冲突提示。
	_, isProdBinder := binder.(mygoHotkeyBinder)
	if isProdBinder && !mygo.App.IsReady() {
		mygo.App.WhenReady(func() {
			if p.enabled.Load() {
				p.bindActiveShortcut()
			}
		})
	} else {
		p.bindActiveShortcut()
	}

	// 严格在后台协程检查屏幕录制权限，绝不在 UI 主线程调用 permissionflow。
	p.probePermissionAsync()
	return nil
}

func (p *Plugin) bindActiveShortcut() {
	p.mu.RLock()
	ctrl := p.hotkeys
	shortcut := p.settings.Shortcut
	p.mu.RUnlock()
	if ctrl == nil {
		return
	}
	status, shouldNotify := ctrl.Bind(shortcut, func() {
		p.TriggerCapture()
	})
	if shouldNotify && status.Conflict {
		p.mu.Lock()
		p.settings.ConflictNotified = true
		updated := p.settings
		p.mu.Unlock()
		p.saveSettings(updated)
		p.notifyToast(locales.ShotShortcutConflict(status.ConflictError), true)
	}
}

// Deactivate 停用插件：反注册全局快捷键、解绑 Bus 入口并关闭所有截屏覆盖窗与钉图窗。
func (p *Plugin) Deactivate(context.Context) error {
	p.enabled.Store(false)
	p.capturing.Store(false)
	if p.app != nil {
		p.app.Bus.OpenGlobalScreenshot = nil
	}
	p.mu.Lock()
	ctrl := p.hotkeys
	p.hotkeys, p.host = nil, nil
	capWin := p.captureWin
	p.captureWin, p.activeCapture = nil, nil
	pins := append([]WindowHandle(nil), p.pinWins...)
	p.pinWins = nil
	p.mu.Unlock()
	if ctrl != nil {
		ctrl.Unbind()
	}
	if capWin != nil {
		capWin.Close()
	}
	for _, w := range pins {
		if w != nil {
			w.Close()
		}
	}
	return nil
}

// HotkeyStatus 返回当前全局截屏热键的绑定与冲突状态。
func (p *Plugin) HotkeyStatus() domain.HotkeyStatus {
	p.mu.RLock()
	ctrl := p.hotkeys
	p.mu.RUnlock()
	if ctrl == nil {
		return domain.HotkeyStatus{}
	}
	return ctrl.Status()
}

// TriggerCapture 启动一次全局定格截屏（防重入、后台抓屏、主线程弹全屏透明置顶覆盖窗）。
func (p *Plugin) TriggerCapture() {
	if p == nil || !p.enabled.Load() {
		return
	}
	if !p.capturing.CompareAndSwap(false, true) {
		p.mu.RLock()
		w := p.captureWin
		p.mu.RUnlock()
		if w != nil {
			w.Focus()
		}
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(p.lifeContext(), 15*time.Second)
		defer cancel()

		// macOS 未授权录屏权限时先触发后台权限引导（绝不在主线程阻塞）；测试注入 Fake Capturer 时跳过系统权限门。
		if runtime.GOOS == "darwin" && !p.isFakeCapturerActive() {
			if !permissionflow.Allowed(permissionflow.ScreenRecording) {
				p.permChecked.Store(true)
				p.permGranted.Store(false)
				p.capturing.Store(false)
				p.openPermissionGuideAsync()
				p.notifyToast(locales.ShotPermissionDenied(), true)
				return
			}
			p.permChecked.Store(true)
			p.permGranted.Store(true)
		}

		res, err := screencap.CaptureScreen(ctx)
		if err != nil || res == nil || res.Image == nil {
			p.capturing.Store(false)
			msg := "capture returned empty image"
			if err != nil {
				msg = err.Error()
			}
			p.notifyToast(locales.ShotFailedToast(msg), true)
			return
		}
		if !p.enabled.Load() {
			p.capturing.Store(false)
			return
		}
		p.dispatch(func() { p.openCaptureOverlayWindow(res) })
	}()
}

func (p *Plugin) isFakeCapturerActive() bool {
	return os.Getenv("GO_TEST") != "" || strings.HasSuffix(filepath.Base(os.Args[0]), ".test")
}

func (p *Plugin) probePermissionAsync() {
	if runtime.GOOS != "darwin" {
		p.permChecked.Store(true)
		p.permGranted.Store(true)
		return
	}
	go func() {
		granted := permissionflow.Allowed(permissionflow.ScreenRecording)
		p.permChecked.Store(true)
		p.permGranted.Store(granted)
		p.requestRepaint()
	}()
}

func (p *Plugin) openPermissionGuideAsync() {
	if runtime.GOOS != "darwin" {
		return
	}
	if !p.guideRunning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer p.guideRunning.Store(false)
		ctx, cancel := context.WithTimeout(p.lifeContext(), 2*time.Minute)
		defer cancel()
		st, _ := permissionflow.Guide(ctx, permissionflow.ScreenRecording, permissionflow.GuideOptions{Name: "Plume"})
		p.permChecked.Store(true)
		p.permGranted.Store(st == permissionflow.Granted)
		p.requestRepaint()
	}()
}

func (p *Plugin) lifeContext() context.Context {
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil && h.Context() != nil {
		return h.Context()
	}
	if p.app != nil && p.app.LifeCtx != nil {
		return p.app.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) saveSettings(cfg domain.Settings) {
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil && h.Prefs() != nil {
		_ = h.Prefs().Save(cfg)
		return
	}
	if p.app != nil {
		_ = p.app.Prefs.SavePluginSettings(domain.PluginID, cfg)
		p.app.SavePreferences()
	}
}

func (p *Plugin) dispatch(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(fn)
		return
	}
	fn()
}

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil {
		h.RequestRepaint()
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(func() {})
	}
}

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil {
		h.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		t := ui.Toast{Title: text}
		if isError {
			t.Type = "error"
		}
		p.dispatch(func() { p.app.PushToast(t) })
	}
}
