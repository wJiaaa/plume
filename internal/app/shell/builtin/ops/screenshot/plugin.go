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

// Host 定义全局截屏插件对主壳层的显式回调依赖。
type Host struct {
	NotifyPopoutWindows func()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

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

type screenshotRuntime struct {
	host    stateplugins.HostContext
	hotkeys *domain.HotkeyController
}

type hotkeyBinderRef struct {
	binder domain.HotkeyBinder
}

type windowHandleRef struct {
	win WindowHandle
}

// Plugin 是 plume.screenshot 全局截屏内置插件的 L3 宿主适配器。
type Plugin struct {
	app       *state.App
	shellHost *Host

	rt            atomic.Pointer[screenshotRuntime]
	settings      atomic.Pointer[domain.Settings]
	binder        atomic.Pointer[hotkeyBinderRef]
	winFactory    atomic.Pointer[WindowFactory]
	enabled       atomic.Bool
	suspended     atomic.Bool
	capturing     atomic.Bool
	permChecked   atomic.Bool
	permGranted   atomic.Bool
	guideRunning  atomic.Bool
	activeCapture atomic.Pointer[captureSession]
	captureWin    atomic.Pointer[windowHandleRef]
	pinSeq        atomic.Uint64
	pinWins       sync.Map // uint64 -> WindowHandle

	// 以下为 UI 主线程独占状态（零锁）。
	shortcutDraft string
	shortcutH     ui.Handle
}

// New 构造绑定指定应用状态的全局截屏内置插件实例。
func New(a *state.App, h *Host) *Plugin {
	p := &Plugin{
		app:       a,
		shellHost: h.orEmpty(),
	}
	defCfg := domain.Settings{Shortcut: domain.DefaultShortcut}
	p.settings.Store(&defCfg)
	p.binder.Store(&hotkeyBinderRef{binder: mygoHotkeyBinder{}})
	wf := WindowFactory(defaultWindowFactory)
	p.winFactory.Store(&wf)
	return p
}

// Enabled 报告全局截屏插件当前是否处于激活态（供壳层决定是否展示输入框截图快捷钮）。
func (p *Plugin) Enabled() bool {
	return p != nil && p.enabled.Load()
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
	if binder != nil {
		p.binder.Store(&hotkeyBinderRef{binder: binder})
	}
	if winFactory != nil {
		wf := winFactory
		p.winFactory.Store(&wf)
	}
}

// Activate 激活全局截屏插件：加载设置、同步输入框快捷按钮偏好、注册全局热键并异步探测录屏权限。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	cfg := domain.Settings{Shortcut: domain.DefaultShortcut}
	if ctx != nil && ctx.Prefs() != nil {
		_ = ctx.Prefs().Load(&cfg)
	}
	cfg = cfg.Normalized()
	if p.app != nil && p.app.Prefs.ScreenshotInComposer != nil {
		cfg.ShowInComposer = *p.app.Prefs.ScreenshotInComposer
	}

	var binder domain.HotkeyBinder
	if ref := p.binder.Load(); ref != nil && ref.binder != nil {
		binder = ref.binder
	} else {
		binder = mygoHotkeyBinder{}
	}
	ctrl := domain.NewHotkeyController(binder, cfg.ConflictNotified)
	cfgCopy := cfg
	p.settings.Store(&cfgCopy)
	p.rt.Store(&screenshotRuntime{host: ctx, hotkeys: ctrl})

	p.shortcutDraft = cfg.Shortcut
	p.enabled.Store(true)
	if p.app != nil && p.app.Overlays.OnboardingOpen {
		p.suspended.Store(true)
	}

	// 生产启动阶段 Activate 早于 App.Run() 时经 WhenReady 延迟注册全局热键，防止触发 needsApp panic；
	// 注入自定义测试 binder 或 App 已就绪时立即绑定并做首次冲突提示；欢迎引导期间暂缓绑定。
	_, isProdBinder := binder.(mygoHotkeyBinder)
	if isProdBinder && !mygo.App.IsReady() {
		mygo.App.WhenReady(func() {
			if p.enabled.Load() && !p.suspended.Load() {
				p.bindActiveShortcut()
			}
		})
	} else if !p.suspended.Load() {
		p.bindActiveShortcut()
	}

	// 严格在后台协程检查屏幕录制权限，绝不在 UI 主线程调用 permissionflow。
	p.probePermissionAsync()
	return nil
}

func (p *Plugin) bindActiveShortcut() {
	rt := p.rt.Load()
	if rt == nil || rt.hotkeys == nil {
		return
	}
	shortcut := p.currentSettings().Shortcut
	status, shouldNotify := rt.hotkeys.Bind(shortcut, func() {
		p.TriggerCapture()
	})
	if shouldNotify && status.Conflict {
		updated := p.updateSettings(func(s *domain.Settings) {
			s.ConflictNotified = true
		})
		p.saveSettings(updated)
		p.notifyToast(locales.ShotShortcutConflict(status.ConflictError), true)
	}
}

// Deactivate 停用插件：反注册全局快捷键并关闭所有截屏覆盖窗与钉图窗。
func (p *Plugin) Deactivate(context.Context) error {
	p.enabled.Store(false)
	p.capturing.Store(false)
	oldRT := p.rt.Swap(nil)
	oldCap := p.captureWin.Swap(nil)
	p.activeCapture.Store(nil)
	var pins []WindowHandle
	p.pinWins.Range(func(k, v any) bool {
		p.pinWins.Delete(k)
		if w, ok := v.(WindowHandle); ok && w != nil {
			pins = append(pins, w)
		}
		return true
	})
	if oldRT != nil && oldRT.hotkeys != nil {
		oldRT.hotkeys.Unbind()
	}
	if oldCap != nil && oldCap.win != nil {
		oldCap.win.Close()
	}
	for _, w := range pins {
		w.Close()
	}
	return nil
}

// HotkeyStatus 返回当前全局截屏热键的绑定与冲突状态。
func (p *Plugin) HotkeyStatus() domain.HotkeyStatus {
	rt := p.rt.Load()
	if rt == nil || rt.hotkeys == nil {
		return domain.HotkeyStatus{}
	}
	return rt.hotkeys.Status()
}

// TriggerCapture 启动一次全局定格截屏（防重入、后台抓屏、主线程弹全屏透明置顶覆盖窗）。
func (p *Plugin) TriggerCapture() {
	if p == nil || !p.enabled.Load() || p.suspended.Load() || (p.app != nil && p.app.Overlays.OnboardingOpen) {
		return
	}
	if !p.capturing.CompareAndSwap(false, true) {
		if ref := p.captureWin.Load(); ref != nil && ref.win != nil {
			ref.win.Focus()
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
	if h := p.currentHost(); h != nil && h.Context() != nil {
		return h.Context()
	}
	if p.app != nil && p.app.RT != nil && p.app.RT.LifeCtx != nil {
		return p.app.RT.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) saveSettings(cfg domain.Settings) {
	if h := p.currentHost(); h != nil && h.Prefs() != nil {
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
	if p.app != nil {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *Plugin) requestRepaint() {
	if h := p.currentHost(); h != nil {
		h.RequestRepaint()
		return
	}
	if p.app != nil && p.app.RT != nil {
		p.app.RT.PostUI(func() {})
	}
}

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if h := p.currentHost(); h != nil {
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
