// skin_studio.go 封装换肤工坊运行时状态、持久化同步、theme.SkinOverride 映射以及复制/导入/AI 设计动作。
package skinstudio

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const aiSkinDesignPrompt = `请为 Plume 设计一套温和、清晰、适合长时间阅读的数据皮肤，优先考虑我在这条消息里补充的风格偏好。请使用 skin_studio_theme 工具，action="apply"，提供 name、base（light 或 dark）和完整的 12 色 colors，把它保存为新作品并立即应用，不要只在回复中输出 JSON。colors 必须含 bgRoot、bgMain、bgSidebar、bgElevated、bgHover、bgActive、textPrimary、textSecondary、textTertiary、accent、accentDim、border，所有值都用 #RRGGBB。textPrimary 和 textSecondary 对全部六种背景的对比度至少为 4.5:1，textTertiary 至少为 3:1。如需进一步细化卡片/输入框/浮层分层、半透明悬停与描边、状态色、代码与语法高亮或圆角，可通过可选的 tokens 覆盖对应 SkinToken。想让窗口外圈有渐变底纹时，可以再给 backdrop：from、to 两个 #RRGGBB，文字对 from、to 也要满足同样的对比度。`

func (a *view) initSkinStudio() {
	st := skinstudio.NewStore(a.DataDir, nil)
	a.SkinStudio.Store = st
	a.syncSkinStudioSnapshot()
	st.SetOnChange(func(skinstudio.View) {
		apply := func() {
			latest, err := st.View()
			if err != nil {
				return
			}
			a.SkinStudio.LoadErr = nil
			a.SkinStudio.ActionErr = nil
			a.SkinStudio.OverrideRev++
			a.commitSkinStudioView(latest, true)
		}
		if a.RT.HasDispatch() {
			a.RT.Dispatch(apply)
			return
		}
		apply()
	})
}

func (a *view) desiredNativeThemeSource() mygo.ThemeSource {
	if skin, ok := a.activeStudioSkin(); ok {
		if skin.Base == "dark" {
			return mygo.ThemeDark
		}
		return mygo.ThemeLight
	}
	switch src := mygo.ThemeSource(a.Prefs.Theme); src {
	case mygo.ThemeLight, mygo.ThemeDark:
		return src
	default:
		return mygo.ThemeSystem
	}
}

func (a *view) syncNativeAppearance() {
	if a.Host.ApplyThemeSource != nil {
		a.Host.ApplyThemeSource(a.desiredNativeThemeSource())
	}
}

func (a *view) commitSkinStudioView(view skinstudio.View, syncAppearance bool) {
	prevSrc := a.desiredNativeThemeSource()
	a.SkinStudio.View = view
	a.SkinStudio.OverrideKey, a.SkinStudio.OverrideVal = "", nil
	ClearBackdropCache(a.host)
	if syncAppearance && a.desiredNativeThemeSource() != prevSrc {
		a.syncNativeAppearance()
	}
	a.notifyPopout()
	a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
}

func (a *view) syncSkinStudioSnapshot() {
	if a.SkinStudio.Store == nil {
		return
	}
	view, err := a.SkinStudio.Store.View()
	a.SkinStudio.OverrideKey, a.SkinStudio.OverrideVal = "", nil
	if err != nil {
		a.SkinStudio.LoadErr, a.SkinStudio.View = err, skinstudio.View{}
		return
	}
	a.SkinStudio.LoadErr, a.SkinStudio.View = nil, view
}

func (a *view) reloadSkinStudio() {
	if a.SkinStudio.Store == nil {
		return
	}
	prevSrc := a.desiredNativeThemeSource()
	_ = a.SkinStudio.Store.Reload()
	a.SkinStudio.ActionErr = nil
	a.SkinStudio.OverrideRev++
	a.syncSkinStudioSnapshot()
	if a.desiredNativeThemeSource() != prevSrc {
		a.syncNativeAppearance()
	}
	a.notifyPopout()
	a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
}

func (a *view) activeStudioSkin() (skinstudio.StudioSkin, bool) {
	if a.SkinStudio.LoadErr != nil {
		return skinstudio.StudioSkin{}, false
	}
	return a.SkinStudio.View.ActiveSkin()
}

func (a *view) activeSkinOverride() *theme.SkinOverride {
	skin, ok := a.activeStudioSkin()
	if !ok {
		return nil
	}
	cacheKey := skin.ID + "#" + strconv.Itoa(a.SkinStudio.OverrideRev)
	if a.SkinStudio.OverrideVal != nil && a.SkinStudio.OverrideKey == cacheKey {
		return a.SkinStudio.OverrideVal
	}
	ov := buildThemeSkinOverride(skin)
	ov.Key = cacheKey
	a.SkinStudio.OverrideKey = cacheKey
	a.SkinStudio.OverrideVal = &ov
	return a.SkinStudio.OverrideVal
}

func (a *view) resolvedDarkTarget() bool {
	if a.host != nil && a.host.ResolvedDarkTarget != nil {
		return a.host.ResolvedDarkTarget()
	}
	return a.Prefs.Theme == string(mygo.ThemeDark)
}

func (a *view) effectiveDarkTarget() bool {
	if skin, ok := a.activeStudioSkin(); ok {
		return skin.Base == "dark"
	}
	return a.resolvedDarkTarget()
}

func (a *view) applySkinStudioID(id *string) bool {
	return a.applySkinStudioIDWithSync(id, true)
}

func (a *view) applySkinStudioIDWithSync(id *string, syncAppearance bool) bool {
	if id == nil {
		ClearBackdropCache(a.host)
	}
	if a.SkinStudio.Store == nil {
		return false
	}
	a.SkinStudio.ActionErr = nil
	view, err := a.SkinStudio.Store.Apply(id)
	if err != nil {
		a.SkinStudio.ActionErr = err
		a.Signals.Notify(kit.DomainOverlays)
		return false
	}
	a.commitSkinStudioView(view, syncAppearance)
	return true
}

// chooseSkinStudioSystemTheme 响应「系统外观」三态按钮：先撤下工坊皮肤，再更新用户主题偏好。
func (a *view) chooseSkinStudioSystemTheme(source mygo.ThemeSource) {
	if _, active := a.activeStudioSkin(); active {
		if !a.applySkinStudioIDWithSync(nil, false) {
			return
		}
	}
	if a.host != nil && a.host.SetThemeSource != nil {
		a.host.SetThemeSource(source)
	}
	a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
}

func (a *view) saveCurrentSkinStudio(name string) bool {
	if a.SkinStudio.Store == nil {
		return false
	}
	a.SkinStudio.ActionErr = nil
	view, err := a.SkinStudio.Store.SaveCurrent(strings.TrimSpace(name), true)
	if err != nil {
		a.SkinStudio.ActionErr = err
		a.Signals.Notify(kit.DomainOverlays)
		return false
	}
	a.SkinStudio.SaveDialogOpen = false
	a.commitSkinStudioView(view, true)
	return true
}

func (a *view) importSkinStudioJSON(raw string) bool {
	if a.SkinStudio.Store == nil {
		return false
	}
	a.SkinStudio.ActionErr = nil
	skin, err := parseSkinStudioJSON(raw)
	if err != nil {
		a.SkinStudio.ActionErr = err
		a.Signals.Notify(kit.DomainOverlays)
		return false
	}
	view, err := a.SkinStudio.Store.Save(skin, true)
	if err != nil {
		a.SkinStudio.ActionErr = err
		a.Signals.Notify(kit.DomainOverlays)
		return false
	}
	a.SkinStudio.ImportDialogOpen = false
	a.SkinStudio.ImportSource = ""
	a.commitSkinStudioView(view, true)
	return true
}

func (a *view) removeSkinStudioID(id string) bool {
	if a.SkinStudio.Store == nil {
		return false
	}
	a.SkinStudio.ActionErr = nil
	view, err := a.SkinStudio.Store.Remove(id)
	if err != nil {
		a.SkinStudio.ActionErr = err
		a.Signals.Notify(kit.DomainOverlays)
		return false
	}
	a.SkinStudio.RemoveConfirm = nil
	a.commitSkinStudioView(view, true)
	return true
}

func (a *view) copySkinStudioJSON(m locales.Messages, skin skinstudio.StudioSkin) {
	clean, err := skinstudio.ValidateSkin(skin.ToSkin())
	if err != nil {
		a.PushToast(ui.Toast{Title: m.SkinStudioCopyFailed(), Type: "error"})
		return
	}
	payload, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		a.PushToast(ui.Toast{Title: m.SkinStudioCopyFailed(), Type: "error"})
		return
	}
	writer := a.Host.WriteClipboardText
	if writer == nil {
		writer = mygo.Clipboard.WriteText
	}
	writer(string(payload))
	a.PushToast(ui.Toast{Title: m.SkinStudioCopied(), Type: "success"})
}

func (a *view) draftAISkinDesign(m locales.Messages) {
	if cur := strings.TrimSpace(a.Composer.Input); cur == "" {
		a.Composer.Input = aiSkinDesignPrompt
	} else {
		a.Composer.Input = cur + "\n\n" + aiSkinDesignPrompt
	}
	a.Composer.PendingDraft = a.Composer.Input
	a.Composer.PendingDraftSet = true
	a.Composer.PendingFocusEnd = true
	a.Composer.PendingFocus = true
	a.SkinStudio.DialogOpen = false
	a.AgentRuntime.LeaveExtensions()
	a.LeavePluginRailPage()
	a.PushToast(ui.Toast{Title: m.SkinStudioAiReady(), Type: "success"})
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays, kit.DomainLayout)
}

func parseSkinStudioJSON(raw string) (skinstudio.Skin, error) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return skinstudio.Skin{}, err
	}
	return skinstudio.ParseSkinMap(obj)
}

func studioRGBAToUI(c skinstudio.RGBA) s.Color {
	return s.RGBA(c.R, c.G, c.B, c.A)
}

func buildThemeSkinOverride(skin skinstudio.StudioSkin) theme.SkinOverride {
	return buildThemeSkinOverrideFromSkin(skin.ID, skin.ToSkin())
}

func buildThemeSkinOverrideFromSkin(id string, skin skinstudio.Skin) theme.SkinOverride {
	res := skinstudio.ResolveSkinTokens(skin)
	col := func(key string) s.Color {
		if c, ok := res.Colors[key]; ok {
			return studioRGBAToUI(c)
		}
		return s.Color{}
	}
	ov := theme.SkinOverride{
		Key:           id,
		Dark:          skin.Base == "dark",
		WindowBg:      col("root"),
		WindowTint:    col("window-tint"),
		Shell:         col("shell"),
		Sidebar:       col("sidebar"),
		Card:          col("card"),
		CardHover:     col("card-hover"),
		Elevated:      col("elevated"),
		Input:         col("input"),
		Float:         col("float"),
		Line:          col("line"),
		LineSoft:      col("line-soft"),
		LineFloat:     col("line-float"),
		Ink:           col("ink"),
		InkMuted:      col("ink-muted"),
		InkFaint:      col("ink-faint"),
		Accent:        col("accent"),
		AccentDim:     col("accent-dim"),
		OnAccent:      col("on-accent"),
		Violet:        col("violet"),
		Ok:            col("ok"),
		Warning:       col("warning"),
		Danger:        col("danger"),
		CodeBg:        col("code-bg"),
		CodeFg:        col("code-fg"),
		InlineCodeBg:  col("inline-code-bg"),
		InlineCodeFg:  col("inline-code-fg"),
		HasRadiusBtn:  res.HasRadiusBtn,
		RadiusBtn:     res.RadiusBtn,
		HasRadiusCard: res.HasRadiusPan,
		RadiusCard:    res.RadiusPanel,
	}
	if skin.Backdrop != nil {
		ov.HasBackdrop = true
		ov.BackdropFrom = theme.ParseHexOr(skin.Backdrop.From, ov.Sidebar)
		ov.BackdropTo = theme.ParseHexOr(skin.Backdrop.To, ov.Shell)
	}
	return ov
}

var builtinSkinDisplayNames = map[string]func(locales.Messages) string{
	"light-t3-code":       locales.Messages.SkinStudioPresetT3Light,
	"dark-t3-code":        locales.Messages.SkinStudioPresetT3Dark,
	"light-clawd":         locales.Messages.SkinStudioPresetClawdLight,
	"dark-clawd":          locales.Messages.SkinStudioPresetClawdDark,
	"light-mint":          locales.Messages.SkinStudioPresetMint,
	"light-peach":         locales.Messages.SkinStudioPresetPeach,
	"dark-graphite":       locales.Messages.SkinStudioPresetGraphite,
	"dark-berry":          locales.Messages.SkinStudioPresetBerry,
	"dark-teal":           locales.Messages.SkinStudioPresetTeal,
	"light-tone-sky":      locales.Messages.SkinStudioPresetToneSky,
	"light-tone-lavender": locales.Messages.SkinStudioPresetToneLavender,
	"light-tone-celadon":  locales.Messages.SkinStudioPresetToneCeladon,
}

var skinStudioErrorMessages = map[skinstudio.ErrorCode]func(locales.Messages) string{
	skinstudio.ErrInvalidSkin:     locales.Messages.SkinStudioErrInvalidSkin,
	skinstudio.ErrInvalidName:     locales.Messages.SkinStudioErrInvalidName,
	skinstudio.ErrInvalidBase:     locales.Messages.SkinStudioErrInvalidBase,
	skinstudio.ErrInvalidColors:   locales.Messages.SkinStudioErrInvalidColors,
	skinstudio.ErrInvalidTokens:   locales.Messages.SkinStudioErrInvalidTokens,
	skinstudio.ErrInvalidBackdrop: locales.Messages.SkinStudioErrInvalidBackdrop,
	skinstudio.ErrLowContrast:     locales.Messages.SkinStudioErrLowContrast,
	skinstudio.ErrMissingSkin:     locales.Messages.SkinStudioErrMissingSkin,
	skinstudio.ErrNoCurrent:       locales.Messages.SkinStudioErrNoCurrent,
	skinstudio.ErrBuiltinSkin:     locales.Messages.SkinStudioErrBuiltinSkin,
	skinstudio.ErrTooMany:         locales.Messages.SkinStudioErrTooMany,
	skinstudio.ErrInvalidLibrary:  locales.Messages.SkinStudioErrInvalidLibrary,
}

// SkinStudioDisplayName 返回皮肤的本地化显示名（内置预设查 i18n，用户皮肤直接返回名称）。
func SkinStudioDisplayName(m locales.Messages, skin skinstudio.StudioSkin) string {
	if skin.Builtin {
		if fn, ok := builtinSkinDisplayNames[skin.ID]; ok {
			return fn(m)
		}
	}
	return skin.Name
}

func skinStudioErrorText(m locales.Messages, err error) string {
	if err == nil {
		return ""
	}
	if fn, ok := skinStudioErrorMessages[skinstudio.ErrorCodeOf(err)]; ok {
		return fn(m)
	}
	return m.SkinStudioInvalidJson()
}
