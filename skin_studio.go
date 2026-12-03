// skin_studio.go 封装换肤工坊运行时状态、持久化同步、theme.SkinOverride 映射以及复制/导入/AI 设计动作。
package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/skinstudio"
	"plume/internal/ui/theme"
)

const aiSkinDesignPrompt = `请为 Plume 设计一套温和、清晰、适合长时间阅读的数据皮肤，优先考虑我在这条消息里补充的风格偏好。请使用 skin_studio_theme 工具，action="apply"，提供 name、base（light 或 dark）和完整的 12 色 colors，把它保存为新作品并立即应用，不要只在回复中输出 JSON。colors 必须含 bgRoot、bgMain、bgSidebar、bgElevated、bgHover、bgActive、textPrimary、textSecondary、textTertiary、accent、accentDim、border，所有值都用 #RRGGBB。textPrimary 和 textSecondary 对全部六种背景的对比度至少为 4.5:1，textTertiary 至少为 3:1。如需进一步细化卡片/输入框/浮层分层、半透明悬停与描边、状态色、代码与语法高亮或圆角，可通过可选的 tokens 覆盖对应 SkinToken。想让窗口外圈有渐变底纹时，可以再给 backdrop：from、to 两个 #RRGGBB，文字对 from、to 也要满足同样的对比度。`

type skinStudioState struct {
	store     *skinstudio.Store
	view      skinstudio.View
	loadErr   error
	actionErr error

	overrideKey string
	overrideRev int
	overrideVal *theme.SkinOverride

	scroll            ui.ScrollState
	saveDialogOpen    bool
	saveName          string
	saveInputHandle   ui.Handle
	saveFocusPending  bool
	importDialogOpen  bool
	importSource      string
	importInputHandle ui.Handle
	importFocusPend   bool
	removeConfirm     *skinstudio.StudioSkin
}

func (a *app) initSkinStudio() {
	st := skinstudio.NewStore(a.dataDir, nil)
	a.skinStudio.store = st
	a.syncSkinStudioSnapshot()
	st.SetOnChange(func(view skinstudio.View) {
		apply := func() {
			a.skinStudio.view = view
			a.skinStudio.loadErr = nil
			a.skinStudio.actionErr = nil
			a.skinStudio.overrideKey = ""
			a.skinStudio.overrideRev++
			a.skinStudio.overrideVal = nil
			a.notifyPopoutWindows()
		}
		if a.update != nil {
			a.update(apply)
			return
		}
		apply()
	})
}

func (a *app) syncSkinStudioSnapshot() {
	if a.skinStudio.store == nil {
		return
	}
	view, err := a.skinStudio.store.View()
	if err != nil {
		a.skinStudio.loadErr = err
		a.skinStudio.view = skinstudio.View{}
		a.skinStudio.overrideKey = ""
		a.skinStudio.overrideVal = nil
		return
	}
	a.skinStudio.loadErr = nil
	a.skinStudio.view = view
	a.skinStudio.overrideKey = ""
	a.skinStudio.overrideVal = nil
}

func (a *app) reloadSkinStudio() {
	if a.skinStudio.store == nil {
		return
	}
	_ = a.skinStudio.store.Reload()
	a.skinStudio.actionErr = nil
	a.skinStudio.overrideRev++
	a.syncSkinStudioSnapshot()
	a.notifyPopoutWindows()
}

func (a *app) activeStudioSkin() (skinstudio.StudioSkin, bool) {
	if a.skinStudio.loadErr != nil {
		return skinstudio.StudioSkin{}, false
	}
	return a.skinStudio.view.ActiveSkin()
}

func (a *app) activeSkinOverride() *theme.SkinOverride {
	skin, ok := a.activeStudioSkin()
	if !ok {
		return nil
	}
	cacheKey := skin.ID + "#" + strconv.Itoa(a.skinStudio.overrideRev)
	if a.skinStudio.overrideVal != nil && a.skinStudio.overrideKey == cacheKey {
		return a.skinStudio.overrideVal
	}
	ov := buildThemeSkinOverride(skin)
	ov.Key = cacheKey
	a.skinStudio.overrideKey = cacheKey
	a.skinStudio.overrideVal = &ov
	return a.skinStudio.overrideVal
}

func (a *app) resolvedThemePalette(c *ui.Context) palette {
	return animatedPlumePaletteWithSkinAndColors(
		c,
		a.resolvedDarkTarget(c),
		a.prefs.accentColor(),
		a.prefs.contrastValue(),
		a.prefs.customBaseColors(),
		a.activeSkinOverride(),
		a.reduceMotion(c),
	)
}

func (a *app) effectiveDarkTarget(c *ui.Context) bool {
	if skin, ok := a.activeStudioSkin(); ok {
		return skin.Base == "dark"
	}
	return a.resolvedDarkTarget(c)
}

func (a *app) hasSkinStudioDialog() bool {
	return a.skinStudio.saveDialogOpen || a.skinStudio.importDialogOpen || a.skinStudio.removeConfirm != nil
}

func (a *app) applySkinStudioID(id *string) bool {
	if a.skinStudio.store == nil {
		return false
	}
	a.skinStudio.actionErr = nil
	view, err := a.skinStudio.store.Apply(id)
	if err != nil {
		a.skinStudio.actionErr = err
		return false
	}
	a.skinStudio.view = view
	a.skinStudio.overrideKey = ""
	a.skinStudio.overrideVal = nil
	a.notifyPopoutWindows()
	return true
}

// chooseSkinStudioSystemTheme 响应「系统外观」三态按钮：先撤下工坊皮肤，再更新用户主题偏好。
func (a *app) chooseSkinStudioSystemTheme(source mygo.ThemeSource) {
	if _, active := a.activeStudioSkin(); active {
		if !a.applySkinStudioID(nil) {
			return
		}
	}
	a.setThemeSource(source)
}

func (a *app) saveCurrentSkinStudio(name string) bool {
	if a.skinStudio.store == nil {
		return false
	}
	a.skinStudio.actionErr = nil
	view, err := a.skinStudio.store.SaveCurrent(strings.TrimSpace(name), true)
	if err != nil {
		a.skinStudio.actionErr = err
		return false
	}
	a.skinStudio.view = view
	a.skinStudio.overrideKey = ""
	a.skinStudio.overrideVal = nil
	a.skinStudio.saveDialogOpen = false
	a.notifyPopoutWindows()
	return true
}

func (a *app) importSkinStudioJSON(raw string) bool {
	if a.skinStudio.store == nil {
		return false
	}
	a.skinStudio.actionErr = nil
	skin, err := parseSkinStudioJSON(raw)
	if err != nil {
		a.skinStudio.actionErr = err
		return false
	}
	view, err := a.skinStudio.store.Save(skin, true)
	if err != nil {
		a.skinStudio.actionErr = err
		return false
	}
	a.skinStudio.view = view
	a.skinStudio.overrideKey = ""
	a.skinStudio.overrideVal = nil
	a.skinStudio.importDialogOpen = false
	a.skinStudio.importSource = ""
	a.notifyPopoutWindows()
	return true
}

func (a *app) removeSkinStudioID(id string) bool {
	if a.skinStudio.store == nil {
		return false
	}
	a.skinStudio.actionErr = nil
	view, err := a.skinStudio.store.Remove(id)
	if err != nil {
		a.skinStudio.actionErr = err
		return false
	}
	a.skinStudio.view = view
	a.skinStudio.overrideKey = ""
	a.skinStudio.overrideVal = nil
	a.skinStudio.removeConfirm = nil
	a.notifyPopoutWindows()
	return true
}

func (a *app) copySkinStudioJSON(m locales.Messages, skin skinstudio.StudioSkin) {
	clean, err := skinstudio.ValidateSkin(skin.ToSkin())
	if err != nil {
		a.pushToast(ui.Toast{Title: m.SkinStudioCopyFailed(), Type: "error"})
		return
	}
	payload, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		a.pushToast(ui.Toast{Title: m.SkinStudioCopyFailed(), Type: "error"})
		return
	}
	writer := a.writeClipboardText
	if writer == nil {
		writer = mygo.Clipboard.WriteText
	}
	writer(string(payload))
	a.pushToast(ui.Toast{Title: m.SkinStudioCopied(), Type: "success"})
}

func (a *app) draftAISkinDesign(c *ui.Context, m locales.Messages) {
	if cur := strings.TrimSpace(a.input); cur == "" {
		a.input = aiSkinDesignPrompt
	} else {
		a.input = cur + "\n\n" + aiSkinDesignPrompt
	}
	a.pendingDraft = a.input
	a.pendingDraftSet = true
	a.pendingFocusEnd = true
	a.pendingFocus = true
	a.pushToast(ui.Toast{Title: m.SkinStudioAiReady(), Type: "success"})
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

func skinStudioDisplayName(m locales.Messages, skin skinstudio.StudioSkin) string {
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
