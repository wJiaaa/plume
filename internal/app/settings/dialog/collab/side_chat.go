// side_chat.go 实现侧边聊天（plume.side-chat）原生设置页 BuildSideChatPage 及窄 SideChatHost 契约：
// 复用 state/kit/modelpicker（显式指定 FollowDefaultLabel: locales.SettingsSideChatModelFollow），
// 提供跟随主会话模型开关、默认模型选择、关闭标签前确认开关、错误回滚重试与快捷键提示。
package collab

import (
	"cmp"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// SideChatPluginID 是侧边聊天原生协作模块的稳定标识。
const SideChatPluginID = "plume.side-chat"

// SideChatState 持有侧边聊天设置页模型选择器状态，供设置弹窗统一执行子浮层守卫与复位。
type SideChatState struct {
	Picker *modelpicker.State
}

func (s *SideChatState) ensurePicker() *modelpicker.State {
	if s == nil {
		return &modelpicker.State{}
	}
	if s.Picker == nil {
		s.Picker = &modelpicker.State{}
	}
	return s.Picker
}

// HasChildOverlay 响应式报告侧聊设置页模型选择弹层当前是否处于展开态。
func (s *SideChatState) HasChildOverlay() bool {
	if s == nil || s.Picker == nil {
		return false
	}
	return s.Picker.WatchOpen()
}

// ResetOverlays 关闭侧聊设置页展开的模型选择弹层。
func (s *SideChatState) ResetOverlays() {
	if s != nil && s.Picker != nil {
		s.Picker.Close()
	}
}

// SideChatHost 汇集侧边聊天设置页直连宿主 Prefs 的最小读写与订阅回调，杜绝任何插件 KV 或双写镜像。
type SideChatHost struct {
	// KeyPrefix 为同屏多实例提供稳定组件键前缀，留空时默认 "sidechat-settings"。
	KeyPrefix string
	// State 可选：由外层设置弹窗持有的浮层状态句柄，用于统一 Esc/切页守卫与复位。
	State *SideChatState
	// Models 返回当前可用于侧边聊天的模型候选项（透传给 shared modelpicker）。
	Models func() []kit.ModelPickerOption
	// DefaultModel 读取宿主 Prefs 中持久化的侧聊默认模型 ID（空串表示跟随主会话）。
	DefaultModel func() string
	// SetDefaultModel 将侧聊默认模型 ID 写入宿主 Prefs 并落盘（空串表示跟随主会话）。
	SetDefaultModel func(modelID string) error
	// ConfirmCloseTab 读取宿主 Prefs 中的「关闭非空侧聊标签前确认」开关（缺省视为 true）。
	ConfirmCloseTab func() bool
	// SetConfirmCloseTab 将「关闭非空侧聊标签前确认」开关写入宿主 Prefs 并落盘。
	SetConfirmCloseTab func(confirm bool) error
	// FollowMainHint 可选：为「跟随主会话」菜单项右侧提供当前继承的主会话模型名提示。
	FollowMainHint func() string
	// WatchPrefs 可选：订阅宿主 Prefs 外部变更并在触发时回刷设置页信号，返回取消函数。
	WatchPrefs func(c *ui.Context, fn func()) func()
}

func (h SideChatHost) readDefaultModel() string {
	if h.DefaultModel == nil {
		return ""
	}
	return h.DefaultModel()
}

func (h SideChatHost) readConfirmClose() bool {
	if h.ConfirmCloseTab == nil {
		return true
	}
	return h.ConfirmCloseTab()
}

const (
	sideChatFeedbackNone uint8 = iota
	sideChatFeedbackSaved
	sideChatFeedbackError
)

type sideChatPageController struct {
	host    SideChatHost
	state   *SideChatState
	viewKey string
	r       ui.Reader[theme.Palette]
	scope   *modelpicker.Scope

	defaultModelSig    *ui.Signal[string]
	lastCustomModelSig *ui.Signal[string]
	followMainSig      *ui.Signal[bool]
	confirmCloseSig    *ui.Signal[bool]
	modelPickerOpenSig *ui.Signal[uint64]
	feedbackKindSig    *ui.Signal[uint8]
	feedbackMsgSig     *ui.Signal[string]
	retryOp            func()
}

// BuildSideChatPage 渲染侧边聊天原生设置页（须在 UI 主线程调用）。
// 所有配置项均经 SideChatHost 直连宿主 Prefs，主题与语言热切零重建，保存失败自动回滚并提供重试。
func BuildSideChatPage(host SideChatHost) {
	initModel := strings.TrimSpace(host.readDefaultModel())
	initConfirm := host.readConfirmClose()
	st := host.State
	if st == nil {
		st = &SideChatState{}
	}

	ctrl := &sideChatPageController{
		host:               host,
		state:              st,
		viewKey:            cmp.Or(strings.TrimSpace(host.KeyPrefix), "sidechat-settings"),
		r:                  theme.Reader(),
		scope:              modelpicker.MountScope(),
		defaultModelSig:    ui.NewSignal(initModel),
		lastCustomModelSig: ui.NewSignal(initModel),
		followMainSig:      ui.NewSignal(initModel == ""),
		confirmCloseSig:    ui.NewSignal(initConfirm),
		modelPickerOpenSig: ui.NewSignal[uint64](0),
		feedbackKindSig:    ui.NewSignal(sideChatFeedbackNone),
		feedbackMsgSig:     ui.NewSignal(""),
	}

	if host.WatchPrefs != nil {
		unsub := host.WatchPrefs(ui.Current(), ctrl.syncFromHost)
		if unsub != nil {
			ui.OnCleanup(unsub)
		}
	}

	ctrl.buildRoot()
}

func (c *sideChatPageController) syncFromHost() {
	modelID := strings.TrimSpace(c.host.readDefaultModel())
	c.defaultModelSig.Set(modelID)
	c.followMainSig.Set(modelID == "")
	if modelID != "" {
		c.lastCustomModelSig.Set(modelID)
	}
	c.confirmCloseSig.Set(c.host.readConfirmClose())
}

func (c *sideChatPageController) saveDefaultModel(nextModel, prevModel string) {
	trimmed := strings.TrimSpace(nextModel)
	prevTrimmed := strings.TrimSpace(prevModel)

	c.defaultModelSig.Set(trimmed)
	c.followMainSig.Set(trimmed == "")
	if trimmed != "" {
		c.lastCustomModelSig.Set(trimmed)
	}
	if c.host.SetDefaultModel != nil {
		if err := c.host.SetDefaultModel(trimmed); err != nil {
			// 保存失败立即回滚本地信号，保留显式重试入口。
			c.defaultModelSig.Set(prevTrimmed)
			c.followMainSig.Set(prevTrimmed == "")
			c.retryOp = func() { c.saveDefaultModel(trimmed, prevTrimmed) }
			c.feedbackKindSig.Set(sideChatFeedbackError)
			c.feedbackMsgSig.Set(err.Error())
			return
		}
	}
	c.retryOp = nil
	c.feedbackKindSig.Set(sideChatFeedbackSaved)
	c.feedbackMsgSig.Set("")
}

func (c *sideChatPageController) saveConfirmClose(nextConfirm, prevConfirm bool) {
	c.confirmCloseSig.Set(nextConfirm)
	if c.host.SetConfirmCloseTab != nil {
		if err := c.host.SetConfirmCloseTab(nextConfirm); err != nil {
			c.confirmCloseSig.Set(prevConfirm)
			c.retryOp = func() { c.saveConfirmClose(nextConfirm, prevConfirm) }
			c.feedbackKindSig.Set(sideChatFeedbackError)
			c.feedbackMsgSig.Set(err.Error())
			return
		}
	}
	c.retryOp = nil
	c.feedbackKindSig.Set(sideChatFeedbackSaved)
	c.feedbackMsgSig.Set("")
}

func (c *sideChatPageController) buildRoot() {
	faintCol := theme.ColorOf(c.r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.Column().Key(c.viewKey).Style(
		s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space12), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.SettingsCard),
				s.BorderColor(cur.SettingsCardBorder),
				theme.CardShadowAttr(cur.DarkMix),
			)
		}),
	).Children(func() {
		c.buildFollowMainRow(faintCol)
		c.buildDefaultModelRow(faintCol)
		c.buildConfirmCloseRow(faintCol)
		c.buildFeedbackSection()
		c.buildShortcutsFooter()
	})
}

func (c *sideChatPageController) buildFollowMainRow(faintCol func() s.Color) {
	ui.Row().Key(c.viewKey+"-follow-row").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Text(locales.SettingsSideChatModelFollow).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
			)
			ui.Text(locales.SideChatSettingsFollowMainHint).Style(
				s.FontSize(theme.FontLabel), s.TextColor(faintCol),
			)
		})
		form.Switch(c.viewKey+"-follow-sw", locales.SettingsSideChatModelFollow, c.followMainSig, func(on bool) {
			prevModel := strings.TrimSpace(c.defaultModelSig.Peek())
			if on {
				if prevModel != "" {
					c.lastCustomModelSig.Set(prevModel)
				}
				c.saveDefaultModel("", prevModel)
				return
			}
			if savedCustom := strings.TrimSpace(c.lastCustomModelSig.Peek()); savedCustom != "" {
				c.followMainSig.Set(false)
				c.saveDefaultModel(savedCustom, prevModel)
				return
			}
			// 尚无已选自定义模型时绝不落入「关闭但无自定义模型」的无效空态：
			// 立即回弹开关并程序化展开模型选择器，待用户真正选定模型后再由 OnSelect 切为关闭态。
			c.followMainSig.Set(true)
			c.modelPickerOpenSig.Update(func(v uint64) uint64 { return v + 1 })
		})
	})
}

func (c *sideChatPageController) buildDefaultModelRow(faintCol func() s.Color) {
	followHint := c.host.FollowMainHint
	if followHint == nil {
		followHint = locales.SideChatSettingsFollowMainHint
	}

	ui.Row().Key(c.viewKey+"-model-row").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Text(locales.SettingsSideChatModelTitle).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
			)
			ui.Text(locales.SettingsSideChatModelDetail).Style(
				s.FontSize(theme.FontLabel), s.TextColor(faintCol),
			)
		})
		modelpicker.BuildPicker(modelpicker.Options{
			Key:                c.viewKey + "-model-picker",
			State:              c.state.ensurePicker(),
			Scope:              c.scope,
			Selected:           c.defaultModelSig.Get,
			Models:             c.host.Models,
			Width:              168,
			Label:              locales.SettingsSideChatModelTitle,
			FollowDefaultLabel: locales.SettingsSideChatModelFollow,
			FollowDefaultHint:  followHint,
			OpenNow:            c.modelPickerOpenSig,
			OnSelect: func(picked string) {
				prev := strings.TrimSpace(c.defaultModelSig.Peek())
				c.saveDefaultModel(picked, prev)
			},
		})
	})
}

func (c *sideChatPageController) buildConfirmCloseRow(faintCol func() s.Color) {
	ui.Row().Key(c.viewKey+"-confirm-row").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Text(locales.SideChatSettingsConfirmCloseLabel).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
			)
			ui.Text(locales.SideChatSettingsConfirmCloseHint).Style(
				s.FontSize(theme.FontLabel), s.TextColor(faintCol),
			)
		})
		form.Switch(c.viewKey+"-confirm-sw", locales.SideChatSettingsConfirmCloseLabel, c.confirmCloseSig, func(on bool) {
			c.saveConfirmClose(on, !on)
		})
	})
}

func (c *sideChatPageController) buildFeedbackSection() {
	ui.Show(func() bool { return c.feedbackKindSig.Get() == sideChatFeedbackSaved }, func() {
		feedback.Banner(feedback.BannerSpec{
			Key:    c.viewKey + "-saved",
			Tone:   feedback.BannerSuccess,
			Icon:   icons.CheckCircle,
			Detail: locales.SideChatSettingsSavedNotice,
		})
	})

	ui.Show(func() bool { return c.feedbackKindSig.Get() == sideChatFeedbackError }, func() {
		feedback.Banner(feedback.BannerSpec{
			Key:    c.viewKey + "-error",
			Tone:   feedback.BannerDanger,
			Icon:   icons.TriangleAlert,
			Detail: c.feedbackMsgSig.Get,
			Actions: func() {
				action.Button(action.ButtonSpec{
					Key:   c.viewKey + "-retry",
					Label: locales.CommonRetry,
					Icon:  icons.RotateCcw,
					Tone:  action.ToneSecondary,
					Size:  action.SizeXS,
					OnClick: func() {
						if c.retryOp != nil {
							c.retryOp()
						}
					},
				})
			},
		})
	})
}

func (c *sideChatPageController) buildShortcutsFooter() {
	ui.Row().Key(c.viewKey+"-shortcuts").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10), s.Wrap(true),
		s.Padding(theme.Space10, 0, 0, 0), s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(theme.ColorOf(c.r, func(cur theme.Palette) s.Color { return cur.SettingsCardBorder })),
	).Children(func() {
		ui.Text(locales.SideChatSettingsShortcutsLabel).Style(
			s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.TextMuted),
		)
		buildSideChatKeycapHint(c.r, locales.SideChatSettingsShortcutPanel, sideChatPanelShortcutHint())
		buildSideChatKeycapHint(c.r, locales.SideChatSettingsShortcutBtw, "/btw")
	})
}

func buildSideChatKeycapHint(r ui.Reader[theme.Palette], labelFn func() string, keys string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
		ui.Text(labelFn).Style(
			s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
		ui.Box().Style(
			s.Height(theme.HeightXS), s.Padding(0, theme.Space6), s.BorderWidth(1),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RXS), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder))
			}),
		).Children(func() {
			ui.Text(keys).Style(
				s.Font("monospace"), s.FontSize(theme.FontMicro),
				s.TextColor(s.Palette.Text), s.SingleLine(true),
			)
		})
	})
}

func sideChatPanelShortcutHint() string {
	if runtime.GOOS == "darwin" {
		return "⌥⌘S"
	}
	return "Ctrl+Alt+S"
}
