// provider_default_model.go 提供普通对话默认模型的选择入口，与生图默认模型保持独立。
package providers

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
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
		action.Button(c, p, action.ButtonSpec{Key: key, Label: m.ProviderTesting(), Icon: icons.RefreshCw, Tone: action.ToneOutline, Size: action.SizeLG, Disabled: true})
	case hasRes && !res.OK:
		action.Button(c, p, action.ButtonSpec{Key: key, Label: m.ProviderTestFailed(), Icon: icons.CircleAlert, Tone: action.ToneDangerOutline, Size: action.SizeLG, OnClick: triggerTest})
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
