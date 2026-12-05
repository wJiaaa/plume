// provider_default_model.go 提供普通对话默认模型选择入口，以及供应商连接探测、加载态按钮与内联结果反馈组件。
package providers

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) setDefaultModelID(fullID string) {
	idx := a.ModelIndexByID(fullID)
	if idx < 0 {
		return
	}
	prevModel := a.Prefs.Model
	nextModel := a.Models[idx].Id
	if strings.HasPrefix(nextModel, "magpie/") {
		if !strings.HasPrefix(prevModel, "magpie/") {
			if ref := ParseModelRefString(prevModel); ref.ProviderID != "" {
				a.MagpieFallback.RememberBeforeMagpie(ref)
				a.Prefs.PreMagpieModel = ref.ProviderID + "/" + ref.ModelID
			}
		}
	} else if strings.HasPrefix(prevModel, "magpie/") || a.Prefs.PreMagpieModel != "" {
		a.MagpieFallback.Clear()
		a.Prefs.PreMagpieModel = ""
	}
	a.Prefs.Model = nextModel
	a.SavePreferences()
	a.Bus.SyncSessionModelAndEffortOnSwitch()
}

func (a *view) providerTestElapsedSeconds(run *providerTestRun) int {
	if run == nil || run.startedAt.IsZero() {
		return 0
	}
	sec := int(time.Since(run.startedAt).Seconds())
	if sec < 0 {
		return 0
	}
	return sec
}

func (a *view) buildProviderTestButton(
	c *ui.Context,
	providerID string,
	testing, hasRes bool,
	res llm.ProviderTestResult,
	p theme.Palette,
	m locales.Messages,
	beforeTest func(),
) {
	triggerTest := func() {
		if beforeTest != nil {
			beforeTest()
		}
		a.runProviderTest(providerID, "")
	}
	key := "provider-test-btn-" + providerID
	switch {
	case testing:
		run := a.activeTestRun(providerID, "")
		elapsed := a.providerTestElapsedSeconds(run)
		lbl := m.ProviderTesting()
		if elapsed > 0 {
			lbl = fmt.Sprintf("%s %ds", m.ProviderTesting(), elapsed)
		}
		tip := m.CommonCancel()
		if run != nil && run.target != "" {
			tip = fmt.Sprintf("%s · %s", m.CommonCancel(), run.target)
		}
		btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightForm).Padding(0, theme.Space12).Radius(p.RBtn).
			Gap(theme.Space6).Center().Cursor(ui.CursorPointer).Label(m.ProviderTesting()).Tooltip(tip)
		bg := p.Accent.Alpha(0.08)
		if btn.Pressed() {
			bg = p.Accent.Alpha(0.18)
		} else if btn.Hovered() {
			bg = p.Accent.Alpha(0.13)
		}
		p.Hover(btn.Background(bg).Border(1, p.Accent.Alpha(0.35))).Children(func() {
			a.DrawActionSpinner(c, 13, p.Accent)
			ui.Text(c, lbl).FontFeatures("tnum").FontSize(theme.FontControl).
				FontWeight(theme.WeightMedium).TextColor(p.Accent).SingleLine()
		})
		btn.OnClick(func() { a.cancelProviderTest(providerID, "") })
	case hasRes && !res.OK:
		action.Button(c, p, action.ButtonSpec{
			Key:     key,
			Label:   m.ProviderTestFailed(),
			Tooltip: res.Message,
			Icon:    icons.CircleAlert,
			Tone:    action.ToneDangerOutline,
			Size:    action.SizeLG,
			OnClick: triggerTest,
		})
	case hasRes && res.OK:
		lbl, tip := m.ProviderTestPassed(), res.Message
		if res.LatencyMs > 0 {
			lbl = fmt.Sprintf("%dms", res.LatencyMs)
			tip = fmt.Sprintf("%s · %d ms", res.Message, res.LatencyMs)
		}
		btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightForm).Padding(0, theme.Space12).Radius(p.RBtn).
			Gap(theme.Space6).Center().Cursor(ui.CursorPointer).Label(m.ProviderTest()).Tooltip(tip)
		bg := p.Ok.Alpha(0.10)
		if btn.Pressed() {
			bg = p.Ok.Alpha(0.20)
		} else if btn.Hovered() {
			bg = p.Ok.Alpha(0.15)
		}
		p.Hover(btn.Background(bg).Border(1, p.Ok.Alpha(0.35))).Children(func() {
			ui.Icon(c, icons.Check).Size(13, 13).TextColor(p.Ok).Shrink(0)
			ui.Text(c, lbl).Font("monospace").FontFeatures("tnum").FontSize(theme.FontCaption).
				FontWeight(theme.WeightMedium).TextColor(p.Ok).SingleLine()
		})
		btn.OnClick(triggerTest)
	default:
		action.Button(c, p, action.ButtonSpec{Key: key, Label: m.ProviderTest(), Icon: icons.Zap, Tone: action.ToneOutline, Size: action.SizeLG, OnClick: triggerTest})
	}
}

// buildProviderTestFeedback 在供应商连接卡片底部仅渲染失败详情横幅；
// 进行中与连通态已在按钮自身（旋转指示器/耗时/可点取消/绿色延迟）与 Toast 给出反馈，避免重复并防止卡片高度跳动。
func (a *view) buildProviderTestFeedback(
	c *ui.Context,
	providerID string,
	testing, hasRes bool,
	res llm.ProviderTestResult,
	p theme.Palette,
	_ locales.Messages,
) {
	if testing || !hasRes || res.OK {
		return
	}
	ui.Box(c.Key("provider-test-error-"+providerID)).FillWidth().Padding(0, theme.Space16, theme.Space12, theme.Space16).Children(func() {
		feedback.Banner(c, p, feedback.BannerSpec{
			Key:    "provider-test-err-banner-" + providerID,
			Tone:   feedback.BannerDanger,
			Icon:   icons.CircleAlert,
			Detail: res.Message,
		})
	})
}

// buildFetchModelsButton 渲染「拉取模型」动作按钮，拉取期间展示真实旋转指示器。
func (a *view) buildFetchModelsButton(
	c *ui.Context,
	key string,
	fetching, disabled bool,
	p theme.Palette,
	m locales.Messages,
	onClick func(),
) {
	if !fetching {
		action.Button(c, p, action.ButtonSpec{
			Key:      key,
			Label:    m.ProviderModelsFetch(),
			Icon:     icons.Download,
			Tone:     action.ToneGhost,
			Size:     action.SizeSM,
			Disabled: disabled,
			OnClick:  onClick,
		})
		return
	}
	ui.Row(c.Key(key)).Height(theme.HeightSM).Padding(0, theme.Space8).Radius(p.RSM).
		Gap(theme.Space4).AlignItems(ui.Center).Background(p.Accent.Alpha(0.08)).Children(func() {
		a.DrawActionSpinner(c, 12, p.Accent)
		ui.Text(c, m.ProviderModelsFetching()).FontSize(theme.FontLabel).TextColor(p.Accent).SingleLine()
	})
}

// buildModelTestButton 渲染模型列表行的单模型测速按钮：探测中显示旋转指示器且点击可取消。
func (a *view) buildModelTestButton(
	c *ui.Context,
	key, providerID, modelID string,
	isImage, testing bool,
	p theme.Palette,
	m locales.Messages,
) {
	if !testing {
		tip := m.ProviderModelsTestOne()
		if isImage {
			tip = m.ProviderModelsTestImage()
		}
		action.IconButton(c, p, action.IconSpec{
			Key:      key,
			Icon:     icons.Play,
			Label:    m.ProviderModelsTestOne() + " " + modelID,
			Tooltip:  tip,
			Size:     theme.HeightCompact,
			IconSize: 12,
			Tone:     action.IconToneGhost,
			OnClick:  func() { a.runProviderTest(providerID, modelID) },
		})
		return
	}
	btn := ui.ButtonBase(c.Key(key)).Size(theme.HeightCompact, theme.HeightCompact).Radius(p.RSM).
		Center().Cursor(ui.CursorPointer).Label(m.CommonCancel() + " " + modelID).Tooltip(m.CommonCancel())
	bg := p.Accent.Alpha(0.08)
	if btn.Pressed() {
		bg = p.Accent.Alpha(0.18)
	} else if btn.Hovered() {
		bg = p.Accent.Alpha(0.13)
	}
	p.Hover(btn.Background(bg)).Children(func() {
		a.DrawActionSpinner(c, 12, p.Accent)
	})
	btn.OnClick(func() { a.cancelProviderTest(providerID, modelID) })
}
