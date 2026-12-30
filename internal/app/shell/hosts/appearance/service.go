// service.go 实现主线程零锁的外观协调入口、宿主操作语义与跨窗口同步通知。
package appearancehost

import (
	"log"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state"
	"plume/internal/core/appearance"
	"plume/internal/core/appearance/background"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/theme"
)

// Deps 定义 appearancehost 所需的最小外部依赖回调。
type Deps struct {
	ResolvedDarkTarget func() bool
	SetThemeSource     func(source mygo.ThemeSource)
}

// Host 承载 appearancehost 的注入依赖、底层外观服务、色板覆写缓存与长生命周期背景运行态（主线程独占，零锁）。
type Host struct {
	Deps

	backdrop       *backdropRuntime
	service        *appearance.Service
	lastRevision   uint64
	overrideSource appearance.OverrideSourceKind
	overrideOwner  string
	overrideSkinID string
	overrideRev    uint64
	overrideKey    string
	overrideVal    *theme.SkinOverride
}

// Service 返回宿主独占的底层外观领域服务句柄（未初始化时为 nil）。
func (h *Host) Service() *appearance.Service {
	if h == nil {
		return nil
	}
	return h.service
}

func (h *Host) resetOverrideCache() {
	if h == nil {
		return
	}
	h.overrideSource = appearance.SourceNone
	h.overrideOwner = ""
	h.overrideSkinID = ""
	h.overrideRev = 0
	h.overrideKey = ""
	h.overrideVal = nil
}

// NotifyThumbReady 在主 UI 线程递增壁纸缩略图异步解码就绪版本号，通知 TSX 媒体组件重绘。
func (h *Host) NotifyThumbReady() {
	if h == nil {
		return
	}
	h.ensureBackdropRuntime().notifyThumbReady()
}

// ThumbReadyRev 响应式返回当前壁纸缩略图异步就绪版本号，供 TSX 媒体组件订阅。
func (h *Host) ThumbReadyRev() uint64 {
	if h == nil {
		return 0
	}
	return h.ensureBackdropRuntime().thumbReadyRev.Get()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// Init 初始化宿主外观领域服务并注册跨线程回主线程的增量同步监听（按单调 Revision 过滤乱序旧快照）。
func Init(a *state.App, h *Host) {
	if a == nil {
		return
	}
	svc := appearance.NewService(a.DataDir, nil)
	if h != nil {
		h.service = svc
	}
	snap := svc.View()
	a.Appearance.SetView(snap)
	if h != nil {
		h.lastRevision = snap.Active.Revision
		h.resetOverrideCache()
	}

	svc.SetOnChange(func(next appearance.View) {
		apply := func() {
			// 仅接受不低于当前已应用修订号的快照，防止跨线程通知乱序回写旧色板。
			if h != nil && next.Active.Revision < h.lastRevision {
				return
			}
			CommitView(a, h, next, true)
		}
		// 因为 PostUI 自动处理无头内联、启动期 FIFO 缓冲与关闭后丢弃，所以关闭期在途外观变更绝不回落后台直写 UI 状态。
		if a.RT != nil {
			a.RT.PostUI(apply)
			return
		}
		apply()
	})
}

// CommitView 在主线程提交最新外观快照、刷新缓存键并按需同步原生窗口外观与弹出副窗。
func CommitView(a *state.App, h *Host, view appearance.View, syncAppearance bool) {
	if a == nil {
		return
	}
	prevSrc := DesiredNativeThemeSource(a)
	a.Appearance.SetView(view.Clone())
	if h != nil {
		h.lastRevision = view.Active.Revision
		h.resetOverrideCache()
	}
	ClearBackdropCache(h)
	if syncAppearance && DesiredNativeThemeSource(a) != prevSrc {
		SyncNativeAppearance(a)
	}
	a.Appearance.BumpSkin()
	a.Appearance.BumpBackdrop()
	a.NotifyPopoutWindows()
}

// DesiredNativeThemeSource 计算当前应同步至系统原生窗口（NSAppearance）的明暗源。
func DesiredNativeThemeSource(a *state.App) mygo.ThemeSource {
	if a == nil {
		return mygo.ThemeSystem
	}
	if skin, ok := a.Appearance.View().ActiveSkin(); ok {
		if skin.Base == "dark" {
			return mygo.ThemeDark
		}
		return mygo.ThemeLight
	}
	switch src := mygo.ThemeSource(a.Prefs.Theme()); src {
	case mygo.ThemeLight, mygo.ThemeDark:
		return src
	default:
		return mygo.ThemeSystem
	}
}

// SyncNativeAppearance 将当前生效外观同步到宿主原生窗口外观。
func SyncNativeAppearance(a *state.App) {
	if a != nil && a.Host.ApplyThemeSource != nil {
		a.Host.ApplyThemeSource(DesiredNativeThemeSource(a))
	}
}

// ActiveSkinOverride 返回当前生效皮肤映射后的 theme.SkinOverride，按复合值键零分配缓存避免渲染帧重算。
func ActiveSkinOverride(a *state.App, h *Host) *theme.SkinOverride {
	if a == nil {
		return nil
	}
	st := a.Appearance.View().Active
	if !st.HasSkin() {
		return nil
	}
	if h != nil && h.overrideVal != nil &&
		h.overrideRev == st.Revision &&
		h.overrideSource == st.Source &&
		h.overrideOwner == st.OwnerPluginID &&
		h.overrideSkinID == st.Skin.ID {
		return h.overrideVal
	}
	key := st.CacheKey()
	ov := BuildThemeSkinOverride(*st.Skin)
	ov.Key = key
	if h != nil {
		h.overrideSource = st.Source
		h.overrideOwner = st.OwnerPluginID
		h.overrideSkinID = st.Skin.ID
		h.overrideRev = st.Revision
		h.overrideKey = key
		h.overrideVal = &ov
		return h.overrideVal
	}
	return &ov
}

// EffectiveDarkTarget 返回当前实际生效的深色目标（激活皮肤基底优先于系统主题偏好）。
func EffectiveDarkTarget(a *state.App, h *Host) bool {
	if a == nil {
		return false
	}
	if skin, ok := a.Appearance.View().ActiveSkin(); ok {
		return skin.Base == "dark"
	}
	return resolvedDarkTarget(a, h)
}

// ResolvedDarkTarget 返回本帧目标明暗：显式固定为浅色/深色时当帧零等待生效（不等 macOS AppKit 异步 KVO 回调），
// 跟随系统时安全读取原生窗口主题。
func ResolvedDarkTarget(a *state.App) bool {
	if a == nil {
		return false
	}
	switch mygo.ThemeSource(a.Prefs.Theme()) {
	case mygo.ThemeDark:
		return true
	case mygo.ThemeLight:
		return false
	default:
		if c := theme.TryCurrentUI(); c != nil {
			return c.Theme().Dark
		}
		return false
	}
}

// SetThemeSource 统一明暗主题切换入口：写入偏好、通知原生外观、落盘并同步刷新所有独立弹出窗口。
func SetThemeSource(a *state.App, h *Host, source mygo.ThemeSource) {
	if a == nil {
		return
	}
	a.Prefs.SetTheme(string(source))
	if a.Host.ApplyThemeSource != nil {
		a.Host.ApplyThemeSource(source)
	}
	a.SavePreferences()
	a.NotifyPopoutWindows()
}

// SetWindowVibrancy 切换主窗口系统材质（macOS 毛玻璃 / Windows 11 Mica Alt）并落盘偏好；
// 仅在当前主窗口具备系统材质能力时经 Host.SetVibrancy 钩子同步底层窗口材质。
func SetWindowVibrancy(a *state.App, on bool) {
	if a == nil {
		return
	}
	if cur := a.Prefs.Vibrancy(); cur != nil && *cur == on {
		return
	}
	v := on
	a.Prefs.SetVibrancy(&v)
	a.SavePreferences()
	if a.WindowVibrancySupported() && a.Host.SetVibrancy != nil {
		a.Host.SetVibrancy(on)
	}
}

// SetFontSmoothingPreference 切换 macOS 字体平滑偏好、同步应用域 NSUserDefaults 并在需要时提示重启生效。
func SetFontSmoothingPreference(a *state.App, on bool, restartToast string) {
	if a == nil {
		return
	}
	if a.Prefs.FontSmoothingEnabled() == on {
		return
	}
	v := on
	a.Prefs.SetFontSmoothing(&v)
	a.SavePreferences()
	if a.Host.SetFontSmoothing != nil {
		a.Host.SetFontSmoothing(on)
	}
	if restartToast != "" {
		a.PushToast(ui.Toast{Title: restartToast})
	}
}

func resolvedDarkTarget(a *state.App, h *Host) bool {
	if h != nil && h.ResolvedDarkTarget != nil {
		return h.ResolvedDarkTarget()
	}
	return ResolvedDarkTarget(a)
}

// SelectStaticSkin 在主线程激活宿主静态皮肤注册表中的指定第三方皮肤。
func SelectStaticSkin(a *state.App, h *Host, id string) error {
	if a == nil || h == nil || h.service == nil {
		return nil
	}
	view, err := h.service.SelectStaticSkin(id)
	if err != nil {
		return err
	}
	CommitView(a, h, view, true)
	return nil
}

// ClearSkinOverride 仅撤下当前静态皮肤或运行期覆写，恢复用户基础主题色并清理背景缓存。
func ClearSkinOverride(a *state.App, h *Host) error {
	ClearBackdropCache(h)
	if a == nil || h == nil || h.service == nil {
		return nil
	}
	view, err := h.service.ClearOverride()
	if err != nil {
		return err
	}
	CommitView(a, h, view, true)
	return nil
}

// SwitchSystemTheme 先撤下冲突皮肤覆写，再切换到指定系统外观（system/light/dark）并同步主副窗。
func SwitchSystemTheme(a *state.App, h *Host, source mygo.ThemeSource) error {
	if a == nil {
		return nil
	}
	if h != nil && h.service != nil && a.Appearance.View().Active.HasSkin() {
		view, err := h.service.ClearOverride()
		if err != nil {
			return err
		}
		CommitView(a, h, view, false)
	}
	if h != nil && h.SetThemeSource != nil {
		h.SetThemeSource(source)
		a.NotifyPopoutWindows()
	} else {
		SetThemeSource(a, h, source)
	}
	return nil
}

// PruneOrphanBackdrops 按当前全局背景与激活皮肤背景的联合有效集合，异步清理孤儿壁纸文件。
func PruneOrphanBackdrops(a *state.App, h *Host) {
	if a == nil {
		return
	}
	dir := strings.TrimSpace(a.DataDir)
	if dir == "" {
		return
	}
	globalFile := ""
	if bg := a.Prefs.ChatBackground(); bg != nil {
		globalFile = bg.File
	}
	var keep []string
	if h != nil && h.service != nil {
		keep = h.service.ActiveBackdropFiles(globalFile)
	} else {
		var skinBG *background.SkinBackground
		if sk, ok := a.Appearance.View().ActiveSkin(); ok {
			skinBG = sk.Background
		}
		keep = background.ActiveBackdropFiles(globalFile, skinBG)
	}
	go func() {
		// 后台孤儿文件清理失败不影响主流程渲染，故忽略返回值。
		_, _ = background.PruneOrphans(dir, keep...)
	}()
}

// ApplyExternalSkinManifests 将外部插件声明的静态 skin 清单写入宿主静态注册表。
func ApplyExternalSkinManifests(a *state.App, h *Host, owner string, skins []uischema.SkinManifest) {
	if a == nil || h == nil || h.service == nil {
		return
	}
	var converted []appearance.StaticSkin
	for _, sm := range skins {
		if items, err := appearance.ConvertPluginSkinManifest(owner, sm); err != nil {
			log.Printf("plugin skin %s/%s rejected: %v", owner, sm.ID, err)
		} else {
			converted = append(converted, items...)
		}
	}
	h.service.SetStaticSkins(owner, converted)
}

// ReconcileSkinMotionOwner 在外部插件完成皮肤热同步或卸载后对账，若当前绑定的插件动效已失效则平滑回退本地方案并持久化。
func ReconcileSkinMotionOwner(a *state.App, h *Host, owner string) {
	if a == nil {
		return
	}
	view := a.Appearance.View()
	if h != nil && h.service != nil {
		latest := h.service.View()
		view = latest
		a.Appearance.SetView(latest)
		a.Appearance.BumpSkin()
	}
	motionChanged := a.Prefs.ReconcileMotionPluginOwner(owner, view)
	mdChanged := a.Prefs.ReconcileMarkdownPluginOwner(owner, view)
	if motionChanged || mdChanged {
		a.SavePreferences()
	}
}

// ReconcileCatalog 在外部插件目录就绪后核对当前外观覆写属主与静态变体是否仍处于启用状态。
func ReconcileCatalog(a *state.App, h *Host, installedEnabled map[string]bool) {
	if a == nil || h == nil || h.service == nil {
		return
	}
	if view, err := h.service.ReconcileCatalog(installedEnabled); err == nil {
		CommitView(a, h, view, true)
	}
}

// ReconcileFromRuntime 在外部插件目录就绪后按目录快照核对外观属主插件是否仍处于启用状态。
// 注意：onDemand 插件正常空闲回收时 Phase 为 stopped，但 Status 仍为 enabled 且 DesiredEnabled 为 true，不会误撤外观。
func ReconcileFromRuntime(a *state.App, h *Host, entries []pluginruntime.PluginEntry) {
	if a == nil || h == nil || h.service == nil {
		return
	}
	enabled := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.Status == "enabled" && e.DesiredEnabled {
			enabled[e.ID] = true
		}
	}
	ReconcileCatalog(a, h, enabled)
}

// HasActiveSkin 报告宿主当前是否生效了静态第三方皮肤或运行期插件外观覆写。
func HasActiveSkin(a *state.App) bool {
	return a != nil && a.Appearance.View().Active.HasSkin()
}

// ActiveSkinDisplayInfo 返回当前生效皮肤的名称与明暗基底。
func ActiveSkinDisplayInfo(a *state.App) (string, string, bool) {
	if a == nil {
		return "", "", false
	}
	if skin, ok := a.Appearance.View().ActiveSkin(); ok {
		return skin.Name, skin.Base, true
	}
	return "", "", false
}

// ApplyOrClearSkinID 供设置页统一撤下当前外观覆写或切换宿主静态第三方皮肤。
func ApplyOrClearSkinID(a *state.App, h *Host, id *string) bool {
	if id == nil {
		_ = ClearSkinOverride(a, h)
		return true
	}
	if appearance.IsExternalSkinID(*id) {
		return SelectStaticSkin(a, h, *id) == nil
	}
	return false
}
