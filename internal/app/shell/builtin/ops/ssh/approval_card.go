// approval_card.go 渲染挂载在 AI 运维助手输入框上方的 ssh_run 强制审批卡（支持人工编辑实际执行命令，不可绕过）。
package ssh

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildRunApprovalCards(c *ui.Context, pal theme.Palette, m locales.Messages) {
	gate := p.Gate()
	if gate == nil {
		return
	}
	pending := gate.Pending()
	if len(pending) == 0 {
		return
	}

	ui.Column(c.Key("ssh-approval-stack")).FillWidth().Padding(theme.Space8, theme.Space10).Gap(theme.Space8).
		BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
		for _, item := range pending {
			req := item
			if _, ok := p.approvalDrafts[req.ID]; !ok {
				p.approvalDrafts[req.ID] = req.Command
			}
			draft := p.approvalDrafts[req.ID]

			ui.Column(c.Key("ssh-apr-card-"+req.ID)).FillWidth().Padding(theme.Space10).Gap(theme.Space6).
				Radius(pal.RCard).Background(pal.Card).Border(1, pal.Warning).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Icon(c, icons.ShieldAlert).Size(15, 15).TextColor(pal.Warning).Shrink(0)
					ui.Text(c, m.SshApprovalTitle()).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).
						TextColor(pal.Ink).Grow(1).MinWidth(0).NoWrap().Clip()
				})
				ui.Text(c, fmt.Sprintf("%s (%s@%s) · %s", req.HostName, req.User, req.Addr, clipRunes(req.Fingerprint, 28))).
					FontSize(theme.FontMicro).TextColor(pal.InkMuted).NoWrap().Clip()
				ui.Text(c, m.SshApprovalNotice()).FontSize(theme.FontMicro).LineHeight(1.4).TextColor(pal.InkFaint)

				form.TextField(c, pal, form.TextFieldSpec{
					InputKey:    "ssh-apr-cmd-" + req.ID,
					Value:       &draft,
					Label:       m.SshApprovalCommandLabel(),
					Placeholder: req.Command,
					Height:      theme.HeightMD,
					FontSize:    theme.FontCaption,
				})
				p.approvalDrafts[req.ID] = draft

				ui.Row(c).FillWidth().Justify(ui.End).Gap(theme.Space6).Children(func() {
					action.Button(c, pal, action.ButtonSpec{
						Key:   "ssh-apr-deny-" + req.ID,
						Label: m.SshApprovalReject(),
						Tone:  action.ToneDangerOutline,
						Size:  action.SizeSM,
						OnClick: func() {
							delete(p.approvalDrafts, req.ID)
							gate.Resolve(req.ID, domain.ApprovalDecision{Approved: false})
							c.Invalidate()
						},
					})
					action.Button(c, pal, action.ButtonSpec{
						Key:   "ssh-apr-ok-" + req.ID,
						Label: m.SshApprovalApprove(),
						Icon:  icons.Check,
						Tone:  action.TonePrimary,
						Size:  action.SizeSM,
						OnClick: func() {
							edited := strings.TrimSpace(p.approvalDrafts[req.ID])
							delete(p.approvalDrafts, req.ID)
							gate.Resolve(req.ID, domain.ApprovalDecision{
								Approved:      true,
								EditedCommand: edited,
							})
							c.Invalidate()
						},
					})
				})
			})
		}
	})
}
