// settings_always_allow.go 渲染常规页权限分组中的「以后不再问」本机永久授权清单与单条/全部撤销控件。
package dialog

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

func formatAlwaysAllowSubject(m locales.Messages, grant agent.AlwaysAllowGrant) string {
	if rest, ok := strings.CutPrefix(grant.Subject, "read:"); ok {
		return m.SettingsAlwaysAllowRead(rest)
	}
	if rest, ok := strings.CutPrefix(grant.Subject, "write:"); ok {
		return m.SettingsAlwaysAllowWrite(rest)
	}
	if rest, ok := strings.CutPrefix(grant.Subject, "bash:"); ok {
		return m.SettingsAlwaysAllowBash(rest)
	}
	return grant.Subject
}

func formatAlwaysAllowOwner(m locales.Messages, plugin string) string {
	switch plugin {
	case "":
		return m.SettingsAlwaysAllowCore()
	case "plume.tools":
		return m.SettingsAlwaysAllowTools()
	default:
		return plugin
	}
}

func (a *view) buildAlwaysAllowRow(c *ui.Context, p theme.Palette, m locales.Messages) {
	grants := a.RT.AlwaysAllow.List()
	detail := m.SettingsAlwaysAllowEmpty()
	if len(grants) > 0 {
		detail = m.SettingsAlwaysAllowDetail()
	}

	ui.Column(c.Key("set-always-allow")).FillWidth().Padding(14, 16).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Wrap().GapX(16).GapY(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).Gap(3).Children(func() {
				ui.Text(c, m.SettingsAlwaysAllowTitle()).FontSize(13.5).FontWeight(500).TextColor(p.Ink)
				ui.Text(c, detail).FontSize(11.5).TextColor(p.InkFaint).Selectable()
			})
			if len(grants) > 0 {
				action.Button(c, p, action.ButtonSpec{
					Key:   "set-always-allow-clear",
					Label: m.SettingsAlwaysAllowClear(),
					Tone:  action.ToneGhost,
					Size:  action.SizeSM,
					OnClick: func() {
						if err := a.RT.AlwaysAllow.Clear(); err != nil {
							a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						}
					},
				})
			}
		})

		if len(grants) > 0 {
			ui.Column(c).FillWidth().Dividers(1, p.LineSoft).Children(func() {
				for idx, item := range grants {
					grant := item
					owner := formatAlwaysAllowOwner(m, grant.Plugin)
					what := formatAlwaysAllowSubject(m, grant)
					ui.Row(c.Key(fmt.Sprintf("set-aa-item-%d", idx))).FillWidth().Wrap().Padding(8, 0).GapX(12).GapY(6).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).Gap(2).Children(func() {
							ui.Text(c, what).Font("monospace").FontSize(12).TextColor(p.Ink).Selectable()
							ui.Text(c, owner).FontSize(11).TextColor(p.InkFaint)
						})
						action.Button(c, p, action.ButtonSpec{
							Key:   fmt.Sprintf("set-aa-revoke-%d", idx),
							Label: m.SettingsAlwaysAllowRevoke(),
							Tone:  action.ToneGhost,
							Size:  action.SizeSM,
							OnClick: func() {
								if err := a.RT.AlwaysAllow.Revoke(grant); err != nil {
									a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
								}
							},
						})
					})
				}
			})
		}
	})
}
