// host_form_modal.go 实现侧边栏单条主机行（含悬停操作组与分组归类）及新建/编辑主机模态表单弹窗（密码绝不回显）。
package ssh

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type hostFormModal struct {
	EditingID string // 空表示新建；编辑时 Password 留空保持原密码不回显
	Name      string
	Group     string
	Address   string
	Port      string
	User      string
	Password  string
	Tags      string
	Notes     string
	Favorite  bool
	ErrText   string
}

func (p *Plugin) groupHostsForSidebar(hosts []domain.PublicHost, m locales.Messages) []hostSection {
	if strings.TrimSpace(p.hostSearch) != "" {
		return []hostSection{{
			Key:         sshSecSearch,
			Title:       fmt.Sprintf("%s (%d)", m.SshHostsTitle(), len(hosts)),
			Collapsible: false,
			Hosts:       hosts,
		}}
	}
	var pinned, ungrouped []domain.PublicHost
	byGroup := map[string][]domain.PublicHost{}
	var groupOrder []string
	for _, h := range hosts {
		if h.Favorite {
			pinned = append(pinned, h)
			continue
		}
		g := strings.TrimSpace(h.Group)
		if g == "" {
			ungrouped = append(ungrouped, h)
			continue
		}
		if _, ok := byGroup[g]; !ok {
			groupOrder = append(groupOrder, g)
		}
		byGroup[g] = append(byGroup[g], h)
	}
	var out []hostSection
	if len(pinned) > 0 {
		out = append(out, hostSection{Key: sshSecPinned, Title: m.SidebarSectionPinned(), Collapsible: true, Hosts: pinned})
	}
	for _, g := range groupOrder {
		out = append(out, hostSection{Key: "grp-" + g, Title: g, GroupToAdd: g, Collapsible: true, Hosts: byGroup[g]})
	}
	if len(ungrouped) > 0 {
		title := m.SshHostsTitle()
		if len(groupOrder) > 0 {
			title = "未分组"
		}
		out = append(out, hostSection{Key: sshSecUngrouped, Title: title, Collapsible: true, Hosts: ungrouped})
	}
	return out
}

func (p *Plugin) buildSidebarHostRow(c *ui.Context, pal theme.Palette, m locales.Messages, kp string, item domain.PublicHost, reduced bool) {
	connected := p.isHostConnected(item.ID)
	active := p.isHostActiveTab(item.ID)
	rowKey := kp + "ssh-host-row-" + item.ID

	shell := ui.Box(c.Key(rowKey)).FillWidth().Radius(pal.RBtn)
	hovered := shell.Hovered()
	focusWithin := shell.FocusWithin()
	reveal := hovered || focusWithin

	pressed := false
	shell.Children(func() {
		rightPad := float32(8)
		if reveal {
			// 3 颗 22px 悬停操作按钮 + 间距，防与主机名/地址叠字。
			rightPad = 78
		}
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Padding(6, rightPad, 6, 10).Radius(pal.RBtn).
			Cursor(ui.CursorPointer).Label(item.Name)
		pressed = mainBtn.Pressed()
		theme.ApplyPressMotion(mainBtn, pressed, reduced)

		subtitle := fmt.Sprintf("%s@%s", item.User, item.Endpoint())
		if !reveal && len(item.Tags) > 0 {
			subtitle += " · " + item.Tags[0]
		}
		tip := fmt.Sprintf("%s@%s", item.User, item.Endpoint())
		if item.Group != "" {
			tip += " · " + item.Group
		}
		if len(item.Tags) > 0 {
			tip += " [" + strings.Join(item.Tags, ", ") + "]"
		}
		if item.Notes != "" {
			tip += "\n" + item.Notes
		}
		theme.AttachTooltip(c, mainBtn, tip, theme.TooltipRight)

		mainBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if connected {
					ui.Box(c).Size(7, 7).Radius(3.5).Background(pal.Ok).Shrink(0)
				} else {
					ui.Box(c).Size(7, 7).Radius(3.5).Border(1.2, pal.InkFaint.Alpha(0.55)).Shrink(0)
				}
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
						weight := theme.WeightRegular
						if active {
							weight = theme.WeightMedium
						}
						ui.Text(c, item.Name).FontSize(13.5).FontWeight(weight).
							TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine()
						if !reveal && item.Favorite {
							ui.Icon(c, icons.StarFilled).Size(10.5, 10.5).TextColor(pal.Warning.Alpha(0.85)).Shrink(0)
						}
					})
					ui.Text(c, subtitle).FontSize(11.5).TextColor(pal.InkMuted).SingleLine().MinWidth(0)
				})
			})
		})
		mainBtn.OnClick(func() {
			if p.focusConnectedHostTab(item.ID) {
				c.Invalidate()
				return
			}
			p.connectHostAsync(item.ID, pal)
		})

		if reveal {
			pal.Motion(
				ui.Row(c.Key(rowKey+"-hover-actions")).Absolute().Right(6).Top(0).Bottom(0).AlignItems(ui.Center).Gap(2),
				anim.HoverRevealTransition(),
			).Children(func() {
				connTip := m.SshHostConnect()
				if connected {
					connTip = "新建连接"
				}
				kit.SidebarSmallIconButton(c, kp+"ssh-conn-"+item.ID, connTip, connTip, icons.Terminal, false, pal, func() {
					p.connectHostAsync(item.ID, pal)
				}, nil)
				starIcon, starLabel := icons.Star, "收藏"
				if item.Favorite {
					starIcon, starLabel = icons.StarFilled, "取消收藏"
				}
				kit.SidebarSmallIconButton(c, kp+"ssh-star-"+item.ID, starLabel, starLabel, starIcon, item.Favorite, pal, func() {
					if st := p.Store(); st != nil {
						_, _ = st.ToggleFavorite(item.ID)
						c.Invalidate()
					}
				}, nil)
				kit.SidebarSmallIconButton(c, kp+"ssh-edit-"+item.ID, m.SshHostEditTitle(), m.SshHostEditTitle(), icons.Pencil, false, pal, func() {
					p.openEditHostModal(item)
					c.Invalidate()
				}, nil)
			})
		}
	})

	bg := ui.Transparent
	switch {
	case pressed:
		bg = pal.Elevated
	case active && hovered:
		bg = pal.Ink.Alpha(theme.Lerp(0.085, 0.14, pal.DarkMix))
	case active:
		bg = pal.Ink.Alpha(theme.Lerp(0.06, 0.11, pal.DarkMix))
	case hovered:
		bg = pal.CardHover
	}
	pal.Hover(shell.Background(bg))
}

func (p *Plugin) openNewHostModal(group string) {
	p.hostModal = &hostFormModal{Port: "22", Group: group}
}

func (p *Plugin) openEditHostModal(item domain.PublicHost) {
	p.hostModal = &hostFormModal{
		EditingID: item.ID,
		Name:      item.Name,
		Group:     item.Group,
		Address:   item.Address,
		Port:      strconv.Itoa(item.Port),
		User:      item.User,
		Password:  "", // 密码绝不回显界面！
		Tags:      strings.Join(item.Tags, ", "),
		Notes:     item.Notes,
		Favorite:  item.Favorite,
	}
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
			return true
		}
	}
	return false
}

func (p *Plugin) buildHostFormModal(c *ui.Context, pal theme.Palette, m locales.Messages) {
	d := p.hostModal
	if d == nil {
		return
	}
	title := m.SshHostNewTitle()
	if d.EditingID != "" {
		title = m.SshHostEditTitle()
	}
	closeFn := func() {
		p.hostModal = nil
		c.Invalidate()
	}

	overlay.ModalDialog(c, pal, overlay.ModalDialogSpec{
		DialogKey: "ssh-host-form-dialog",
		Label:     title,
		Width:     460,
		OnClose:   closeFn,
		Body: func() {
			ui.Column(c.Key("ssh-host-form-body")).FillWidth().Padding(theme.Space16).Gap(theme.Space10).Children(func() {
				ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
				form.TextField(c, pal, form.TextFieldSpec{InputKey: "ssh-f-name", Value: &d.Name, Label: m.SshHostFieldName(), Placeholder: m.SshHostFieldName()})
				ui.Row(c).FillWidth().Gap(theme.Space8).Children(func() {
					b1, _ := form.TextField(c, pal, form.TextFieldSpec{InputKey: "ssh-f-addr", Value: &d.Address, Label: m.SshHostFieldAddress(), Placeholder: "10.0.0.10"})
					b1.Grow(3).MinWidth(0)
					b2, _ := form.TextField(c, pal, form.TextFieldSpec{InputKey: "ssh-f-port", Value: &d.Port, Label: m.SshHostFieldPort(), Placeholder: "22"})
					b2.Grow(1).MinWidth(68)
				})
				form.TextField(c, pal, form.TextFieldSpec{InputKey: "ssh-f-user", Value: &d.User, Label: m.SshHostFieldUser(), Placeholder: "root"})

				// 密码输入：严格调用 .Password() 掩码，编辑已有主机时绝不回显旧密码。
				pwdPh := m.SshHostFieldPassword()
				if d.EditingID != "" {
					pwdPh = m.SshHostPasswordKeepHint()
				}
				_, pwdIn := form.TextField(c, pal, form.TextFieldSpec{InputKey: "ssh-f-pwd", Value: &d.Password, Label: m.SshHostFieldPassword(), Placeholder: pwdPh})
				pwdIn.Password()

				ui.Row(c).FillWidth().Gap(theme.Space8).Children(func() {
					g1, _ := form.TextField(c, pal, form.TextFieldSpec{InputKey: "ssh-f-group", Value: &d.Group, Label: m.SshHostFieldGroup(), Placeholder: m.SshHostFieldGroup()})
					g1.Grow(1).MinWidth(0)
					t1, _ := form.TextField(c, pal, form.TextFieldSpec{InputKey: "ssh-f-tags", Value: &d.Tags, Label: m.SshHostFieldTags(), Placeholder: "web, prod"})
					t1.Grow(1).MinWidth(0)
				})
				form.TextField(c, pal, form.TextFieldSpec{InputKey: "ssh-f-notes", Value: &d.Notes, Label: m.SshHostFieldNotes(), Placeholder: m.SshHostFieldNotes()})
				if d.ErrText != "" {
					ui.Text(c, d.ErrText).FontSize(theme.FontCaption).TextColor(pal.Danger)
				}

				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Padding(theme.Space6, 0, 0, 0).Children(func() {
					if d.EditingID != "" {
						overlay.DialogActionButton(c, pal, "ssh-host-del", m.SshHostDelete(), overlay.DialogToneDanger, false, func() {
							if st := p.Store(); st != nil {
								_ = st.Delete(d.EditingID)
							}
							p.hostModal = nil
							c.Invalidate()
						})
					}
					ui.Box(c).Grow(1)
					overlay.DialogActionButton(c, pal, "ssh-host-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeFn)
					overlay.DialogActionButton(c, pal, "ssh-host-save", m.SshHostSave(), overlay.DialogTonePrimary, false, func() {
						port, err := strconv.Atoi(strings.TrimSpace(d.Port))
						if err != nil || port < 1 || port > 65535 {
							d.ErrText = "端口须为 1-65535"
							return
						}
						st := p.Store()
						if st == nil {
							return
						}
						if _, uerr := st.Upsert(domain.HostInput{
							ID: d.EditingID, Name: d.Name, Group: d.Group, Address: d.Address,
							Port: port, User: d.User, Password: d.Password,
							Tags: strings.Split(d.Tags, ","), Favorite: d.Favorite, Notes: d.Notes,
						}); uerr != nil {
							d.ErrText = uerr.Error()
							return
						}
						p.hostModal = nil
						c.Invalidate()
					})
				})
			})
		},
	})
}
