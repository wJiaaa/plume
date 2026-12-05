// skin_studio.go 封装换肤工坊运行时状态、持久化同步、theme.SkinOverride 映射以及复制/导入/AI 设计动作。
package skinstudio

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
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
	a.SkinStudio.OverrideKey = ""
	a.SkinStudio.OverrideVal = nil
	if syncAppearance && a.desiredNativeThemeSource() != prevSrc {
		a.syncNativeAppearance()
	}
	if a.host != nil && a.host.NotifyPopoutWindows != nil {
		a.host.NotifyPopoutWindows()
	}
}

func (a *view) syncSkinStudioSnapshot() {
	if a.SkinStudio.Store == nil {
		return
	}
	view, err := a.SkinStudio.Store.View()
	if err != nil {
		a.SkinStudio.LoadErr = err
		a.SkinStudio.View = skinstudio.View{}
		a.SkinStudio.OverrideKey = ""
		a.SkinStudio.OverrideVal = nil
		return
	}
	a.SkinStudio.LoadErr = nil
	a.SkinStudio.View = view
	a.SkinStudio.OverrideKey = ""
	a.SkinStudio.OverrideVal = nil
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
	if a.host != nil && a.host.NotifyPopoutWindows != nil {
		a.host.NotifyPopoutWindows()
	}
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

func (a *view) resolvedThemePalette(c *ui.Context) theme.Palette {
	dark := a.host.ResolvedDarkTarget(c)
	return kit.AnimatedPlumePaletteWithSkinAndColors(
		c, dark, a.Prefs.ResolvedAccentColorFor(dark),
		a.Prefs.ContrastValueFor(dark),
		a.Prefs.CustomBaseColors(),
		a.activeSkinOverride(),
		a.ReduceMotion(c),
	)
}

func (a *view) effectiveDarkTarget(c *ui.Context) bool {
	if skin, ok := a.activeStudioSkin(); ok {
		return skin.Base == "dark"
	}
	return a.host.ResolvedDarkTarget(c)
}

func (a *view) hasSkinStudioDialog() bool {
	return a.SkinStudio.SaveDialogOpen || a.SkinStudio.ImportDialogOpen || a.SkinStudio.RemoveConfirm != nil
}

func (a *view) applySkinStudioID(id *string) bool {
	return a.applySkinStudioIDWithSync(id, true)
}

func (a *view) applySkinStudioIDWithSync(id *string, syncAppearance bool) bool {
	if a.SkinStudio.Store == nil {
		return false
	}
	a.SkinStudio.ActionErr = nil
	view, err := a.SkinStudio.Store.Apply(id)
	if err != nil {
		a.SkinStudio.ActionErr = err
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
	a.host.SetThemeSource(source)
}

func (a *view) saveCurrentSkinStudio(name string) bool {
	if a.SkinStudio.Store == nil {
		return false
	}
	a.SkinStudio.ActionErr = nil
	view, err := a.SkinStudio.Store.SaveCurrent(strings.TrimSpace(name), true)
	if err != nil {
		a.SkinStudio.ActionErr = err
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
		return false
	}
	view, err := a.SkinStudio.Store.Save(skin, true)
	if err != nil {
		a.SkinStudio.ActionErr = err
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

func (a *view) draftAISkinDesign(c *ui.Context, m locales.Messages) {
	if cur := strings.TrimSpace(a.Composer.Input); cur == "" {
		a.Composer.Input = aiSkinDesignPrompt
	} else {
		a.Composer.Input = cur + "\n\n" + aiSkinDesignPrompt
	}
	a.Composer.PendingDraft = a.Composer.Input
	a.Composer.PendingDraftSet = true
	a.Composer.PendingFocusEnd = true
	a.Composer.PendingFocus = true
	a.PushToast(ui.Toast{Title: m.SkinStudioAiReady(), Type: "success"})
	if c != nil {
		c.Invalidate()
	}
}

func parseSkinStudioJSON(raw string) (skinstudio.Skin, error) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return skinstudio.Skin{}, err
	}
	return skinstudio.ParseSkinMap(obj)
}

func studioRGBAToUI(c skinstudio.RGBA) ui.Color {
	return ui.RGBA(c.R, c.G, c.B, c.A)
}

func buildThemeSkinOverride(skin skinstudio.StudioSkin) theme.SkinOverride {
	res := skinstudio.ResolveSkinTokens(skin.ToSkin())
	col := func(key string) ui.Color {
		if c, ok := res.Colors[key]; ok {
			return studioRGBAToUI(c)
		}
		return ui.Color{}
	}
	ov := theme.SkinOverride{
		Key:           skin.ID,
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
		ov.BackdropFrom = ui.Hex(skin.Backdrop.From)
		ov.BackdropTo = ui.Hex(skin.Backdrop.To)
	}
	return ov
}

func SkinStudioDisplayName(m locales.Messages, skin skinstudio.StudioSkin) string {
	if !skin.Builtin {
		return skin.Name
	}
	switch skin.ID {
	case "light-t3-code":
		return m.SkinStudioPresetT3Light()
	case "dark-t3-code":
		return m.SkinStudioPresetT3Dark()
	case "light-clawd":
		return m.SkinStudioPresetClawdLight()
	case "dark-clawd":
		return m.SkinStudioPresetClawdDark()
	case "light-mint":
		return m.SkinStudioPresetMint()
	case "light-peach":
		return m.SkinStudioPresetPeach()
	case "dark-graphite":
		return m.SkinStudioPresetGraphite()
	case "dark-berry":
		return m.SkinStudioPresetBerry()
	case "dark-teal":
		return m.SkinStudioPresetTeal()
	case "light-tone-sky":
		return m.SkinStudioPresetToneSky()
	case "light-tone-lavender":
		return m.SkinStudioPresetToneLavender()
	case "light-tone-celadon":
		return m.SkinStudioPresetToneCeladon()
	default:
		return skin.Name
	}
}

func skinStudioErrorText(m locales.Messages, err error) string {
	if err == nil {
		return ""
	}
	switch skinstudio.ErrorCodeOf(err) {
	case skinstudio.ErrInvalidSkin:
		return m.SkinStudioErrInvalidSkin()
	case skinstudio.ErrInvalidName:
		return m.SkinStudioErrInvalidName()
	case skinstudio.ErrInvalidBase:
		return m.SkinStudioErrInvalidBase()
	case skinstudio.ErrInvalidColors:
		return m.SkinStudioErrInvalidColors()
	case skinstudio.ErrInvalidTokens:
		return m.SkinStudioErrInvalidTokens()
	case skinstudio.ErrInvalidBackdrop:
		return m.SkinStudioErrInvalidBackdrop()
	case skinstudio.ErrLowContrast:
		return m.SkinStudioErrLowContrast()
	case skinstudio.ErrMissingSkin:
		return m.SkinStudioErrMissingSkin()
	case skinstudio.ErrNoCurrent:
		return m.SkinStudioErrNoCurrent()
	case skinstudio.ErrBuiltinSkin:
		return m.SkinStudioErrBuiltinSkin()
	case skinstudio.ErrTooMany:
		return m.SkinStudioErrTooMany()
	case skinstudio.ErrInvalidLibrary:
		return m.SkinStudioErrInvalidLibrary()
	default:
		return m.SkinStudioInvalidJson()
	}
}
