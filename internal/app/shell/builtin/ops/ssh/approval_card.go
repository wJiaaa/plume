// approval_card.go 渲染 ssh_run 强制审批卡（支持人工编辑实际执行命令）与 TOFU 首次主机指纹确认弹窗。
package ssh

import (
	"fmt"
	"slices"
	"strconv"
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
}

func (p *Plugin) buildRunApprovalCards(m locales.Messages) {
	c := ui.Current()
	r := theme.Reader()

	pendingMapMemo := ui.NewMemo(func() *map[string]domain.ApprovalRequest {
		_ = p.watchApprovals()
		out := map[string]domain.ApprovalRequest{}
		if g := p.Gate(); g != nil {
			for _, item := range g.Pending() {
				out[item.ID] = item
			}
		}
		return &out
	})
	pendingIDsMemo := ui.NewMemoFunc(func() []string {
		_ = p.watchApprovals()
		g := p.Gate()
		if g == nil {
			return nil
		}
		pending := g.Pending()
		ids := make([]string, len(pending))
		for i, item := range pending {
			ids[i] = item.ID
		}
		return ids
	}, slices.Equal)

	ui.Show(func() bool { return len(pendingIDsMemo.Get()) > 0 }, func() {
		ui.Column().Key("ssh-approval-stack").Style(
			s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space8),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.For(pendingIDsMemo, func(id string) string { return id }, func(reqID string) {
				req, ok := (*ui.Untrack(pendingMapMemo.Get))[reqID]
				if !ok {
					return
				}
				initDraft := req.Command
				if saved, exists := p.approvalDrafts[req.ID]; exists {
					initDraft = saved
				} else {
					p.approvalDrafts[req.ID] = initDraft
				}
				draftSig := ui.NewSignal(initDraft)

				ui.Column().Key("ssh-apr-card-"+req.ID).Style(
					s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space6), s.BorderWidth(1),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.Warning))
					}),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
						ui.Icon(icons.ShieldAlert).Style(
							s.Width(15), s.Height(15), s.NoShrink(true),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })),
						)
						ui.Text(func() string { return liveMessages(c, m).SshApprovalTitle() }).Style(
							s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
							s.Grow(1), s.MinWidth(0), s.SingleLine(true),
						)
					})
					ui.Text(fmt.Sprintf("%s (%s@%s) · %s", req.HostName, req.User, req.Addr, clipRunes(req.Fingerprint, 28))).Style(
						s.FontSize(theme.FontMicro), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					)
					ui.Text(func() string { return liveMessages(c, m).SshApprovalNotice() }).Style(
						s.FontSize(theme.FontMicro), s.LineHeight(1.4),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)

					ui.DynamicOn(c.Locale, func(loc string) {
						form.TextField(form.TextFieldSpec{
							InputKey:    "ssh-apr-cmd-" + req.ID,
							Value:       draftSig,
							Label:       func() string { return locales.In(loc).SshApprovalCommandLabel() },
							Placeholder: func() string { return req.Command },
							Height:      theme.HeightMD,
							FontSize:    theme.FontCaption,
							OnChange: func(v string) {
								p.approvalDrafts[req.ID] = v
							},
						})
					})

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space6)).Children(func() {
						action.Button(action.ButtonSpec{
							Key:   "ssh-apr-deny-" + req.ID,
							Label: func() string { return liveMessages(c, m).SshApprovalReject() },
							Tone:  action.ToneDangerOutline,
							Size:  action.SizeSM,
							OnClick: func() {
								delete(p.approvalDrafts, req.ID)
								if gate := p.Gate(); gate != nil {
									gate.Resolve(req.ID, domain.ApprovalDecision{Approved: false})
								}
								p.notifyApprovals()
							},
						})
						action.Button(action.ButtonSpec{
							Key:   "ssh-apr-ok-" + req.ID,
							Label: func() string { return liveMessages(c, m).SshApprovalApprove() },
							Icon:  icons.Check,
							Tone:  action.TonePrimary,
							Size:  action.SizeSM,
							OnClick: func() {
								edited := strings.TrimSpace(draftSig.Peek())
								delete(p.approvalDrafts, req.ID)
								if gate := p.Gate(); gate != nil {
									gate.Resolve(req.ID, domain.ApprovalDecision{
										Approved:      true,
										EditedCommand: edited,
									})
								}
								p.notifyApprovals()
							},
						})
					})
				})
			})
		})
	})
}

func (p *Plugin) buildTofuModal(m locales.Messages) {
	d := p.tofuModal
	if d == nil {
		return
	}
	c := ui.Current()
	r := theme.Reader()
	render := func(lm locales.Messages) {
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey:    "ssh-tofu-dialog",
			Label:        lm.SshTofuTitle(),
			Icon:         icons.ShieldCheck,
			IconColor:    r.Peek().Accent,
			Title:        lm.SshTofuTitle(),
			Detail:       lm.SshTofuDetail(),
			CancelKey:    "ssh-tofu-cancel",
			CancelLabel:  func() string { return lm.CommonCancel() },
			ConfirmKey:   "ssh-tofu-trust",
			ConfirmLabel: lm.SshTofuTrust(),
			ConfirmTone:  overlay.DialogTonePrimary,
			Body: func() {
				ui.Column().Key("ssh-tofu-fp-box").Style(
					s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space4), s.BorderWidth(1),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
					}),
				).Children(func() {
					ui.Text(fmt.Sprintf("%s (%s)", d.Addr, d.KeyType)).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
					ui.Text(d.Fingerprint).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
					)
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
				p.connectHostAsync(hostID)
			},
		})
	}
	if c != nil {
		ui.DynamicOn(c.Locale, func(loc string) { render(locales.In(loc)) })
		return
	}
	render(m)
}

func (p *Plugin) openNewHostModal(group string) {
	p.hostModal = &hostFormModal{Port: "22", Group: group}
	p.notifyModals()
}

func (p *Plugin) openEditHostModal(item domain.PublicHost) {
	p.hostModal = &hostFormModal{
		EditingID: item.ID, Name: item.Name, Group: item.Group, Address: item.Address,
		Port: strconv.Itoa(item.Port), User: item.User, Password: "", // 密码绝不回显界面！
		Tags: strings.Join(item.Tags, ", "), Notes: item.Notes, Favorite: item.Favorite,
	}
	p.notifyModals()
}

func (p *Plugin) closeHostModal() {
	p.hostModal = nil
	p.notifyModals()
}

func (p *Plugin) isHostSectionCollapsed(key string) bool {
	return p.collapsedGroups != nil && p.collapsedGroups[key]
}

func (p *Plugin) toggleHostSectionCollapsed(key string) {
	if p.collapsedGroups == nil {
		p.collapsedGroups = map[string]bool{}
	}
	p.collapsedGroups[key] = !p.collapsedGroups[key]
}

func (p *Plugin) connectedCountIn(hosts []domain.PublicHost) int {
	n := 0
	for _, h := range hosts {
		if p.isHostConnected(h.ID) {
			n++
		}
	}
	return n
}

func (p *Plugin) isHostActiveTab(hostID string) bool {
	tab := p.activeTab()
	return tab != nil && !tab.Disconnected && tab.HostID == hostID
}

func (p *Plugin) focusConnectedHostTab(hostID string) bool {
	for _, t := range p.tabs {
		if t.HostID == hostID && !t.Disconnected {
			p.activeTabID = t.SessionID
			p.syncMetricsTarget()
			if p.sftpOpen {
				p.openSFTPForActiveTab()
			}
			p.notifyTabs()
			p.notifyHosts()
			p.notifyMetrics()
			return true
		}
	}
	return false
}
