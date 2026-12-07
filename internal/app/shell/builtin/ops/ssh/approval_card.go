// approval_card.go 渲染 ssh_run 强制审批卡（支持人工编辑实际执行命令）与 TOFU 首次主机指纹确认弹窗。
package ssh

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type tofuConfirmModal struct {
	HostID      string
	Addr        string
	KeyType     string
	Fingerprint string
	Pal         theme.Palette
}

func (p *Plugin) buildRunApprovalCards(pal theme.Palette, m locales.Messages) {
	gate := p.Gate()
	if gate == nil {
		return
	}
	pending := gate.Pending()
	if len(pending) == 0 {
		return
	}

	ui.Column().Key("ssh-approval-stack").Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space8),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
	).Children(func() {
		for _, item := range pending {
			req := item
			initDraft := req.Command
			if saved, ok := p.approvalDrafts[req.ID]; ok {
				initDraft = saved
			} else {
				p.approvalDrafts[req.ID] = initDraft
			}
			draftSig := ui.NewSignal(initDraft)

			ui.Column().Key("ssh-apr-card-"+req.ID).Style(
				s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space6),
				s.Radius(pal.RCard), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.Warning),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Icon(icons.ShieldAlert).Style(s.Width(15), s.Height(15), s.TextColor(pal.Warning), s.NoShrink(true))
					ui.Text(m.SshApprovalTitle()).Style(
						s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold),
						s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					)
				})
				ui.Text(fmt.Sprintf("%s (%s@%s) · %s", req.HostName, req.User, req.Addr, clipRunes(req.Fingerprint, 28))).Style(
					s.FontSize(theme.FontMicro), s.TextColor(pal.InkMuted), s.SingleLine(true),
				)
				ui.Text(m.SshApprovalNotice()).Style(
					s.FontSize(theme.FontMicro), s.LineHeight(1.4), s.TextColor(pal.InkFaint),
				)

				form.TextField(pal, form.TextFieldSpec{
					InputKey:    "ssh-apr-cmd-" + req.ID,
					Value:       draftSig,
					Label:       m.SshApprovalCommandLabel(),
					Placeholder: req.Command,
					Height:      theme.HeightMD,
					FontSize:    theme.FontCaption,
					OnChange: func(v string) {
						p.approvalDrafts[req.ID] = v
					},
				})

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space6)).Children(func() {
					action.Button(pal, action.ButtonSpec{
						Key:   "ssh-apr-deny-" + req.ID,
						Label: m.SshApprovalReject(),
						Tone:  action.ToneDangerOutline,
						Size:  action.SizeSM,
						OnClick: func() {
							delete(p.approvalDrafts, req.ID)
							gate.Resolve(req.ID, domain.ApprovalDecision{Approved: false})
							p.notifyApprovals()
						},
					})
					action.Button(pal, action.ButtonSpec{
						Key:   "ssh-apr-ok-" + req.ID,
						Label: m.SshApprovalApprove(),
						Icon:  icons.Check,
						Tone:  action.TonePrimary,
						Size:  action.SizeSM,
						OnClick: func() {
							edited := strings.TrimSpace(draftSig.Peek())
							delete(p.approvalDrafts, req.ID)
							gate.Resolve(req.ID, domain.ApprovalDecision{
								Approved:      true,
								EditedCommand: edited,
							})
							p.notifyApprovals()
						},
					})
				})
			})
		}
	})
}

func (p *Plugin) buildTofuModal(pal theme.Palette, m locales.Messages) {
	d := p.tofuModal
	if d == nil {
		return
	}
	overlay.ConfirmDialog(pal, overlay.ConfirmDialogSpec{
		DialogKey:    "ssh-tofu-dialog",
		Label:        m.SshTofuTitle(),
		Icon:         icons.ShieldCheck,
		IconColor:    pal.Accent,
		Title:        m.SshTofuTitle(),
		Detail:       m.SshTofuDetail(),
		CancelKey:    "ssh-tofu-cancel",
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   "ssh-tofu-trust",
		ConfirmLabel: m.SshTofuTrust(),
		ConfirmTone:  overlay.DialogTonePrimary,
		Body: func() {
			ui.Column().Key("ssh-tofu-fp-box").Style(
				s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space4),
				s.Radius(pal.RBtn), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
			).Children(func() {
				ui.Text(fmt.Sprintf("%s (%s)", d.Addr, d.KeyType)).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink),
				)
				ui.Text(d.Fingerprint).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Accent))
			})
		},
		OnCancel: func() {
			p.tofuModal = nil
			p.notifyModals()
		},
		OnConfirm: func() {
			st := p.Store()
			if st != nil {
				if err := st.TrustHostKeyIfAbsent(d.Addr, d.KeyType, d.Fingerprint); err != nil {
					p.notifyToast(err.Error(), true)
					p.tofuModal = nil
					p.notifyModals()
					return
				}
			}
			hostID := d.HostID
			p.tofuModal = nil
			p.notifyModals()
			p.connectHostAsync(hostID, pal)
		},
	})
}
