// host_form_modal.go 实现侧边栏单条主机行（含悬停操作组与分组归类）及新建/编辑主机模态表单弹窗（密码绝不回显）。
package ssh

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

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

func (p *Plugin) groupHostsForSidebar(hosts []domain.PublicHost, query string, m locales.Messages) []hostSection {
	if strings.TrimSpace(query) != "" {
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

func (p *Plugin) buildSidebarHostRow(pal theme.Palette, m locales.Messages, kp string, item domain.PublicHost, reduced bool) {
	connected := p.isHostConnected(item.ID)
	active := p.isHostActiveTab(item.ID)
	rowKey := kp + "ssh-host-row-" + item.ID

	hoveredSig := ui.NewSignal(false)
	pressedSig := ui.NewSignal(false)
	var shell ui.Element
	revealMemo := ui.NewMemo(func() bool {
		return hoveredSig.Get() || (shell.Valid() && shell.FocusWithin())
	})

	shell = ui.Box().Key(rowKey).Ref(&shell).Style(
		s.Width(s.Fill), s.Radius(pal.RBtn),
		s.Background(func() s.Color {
			hov := hoveredSig.Get()
			switch {
			case pressedSig.Get():
				return pal.Elevated
			case active && hov:
				return pal.Ink.Alpha(theme.Lerp(0.085, 0.14, pal.DarkMix))
			case active:
				return pal.Ink.Alpha(theme.Lerp(0.06, 0.11, pal.DarkMix))
			case hov:
				return pal.CardHover
			default:
				return s.Transparent
			}
		}),
		theme.HoverAttr(pal.Animating),
	)
	shell.OnHover(func(in bool) { hoveredSig.Set(in) })

	tip := formatHostRowTooltip(item)
	shell.Children(func() {
		mainBtn := ui.ButtonBase().Key(rowKey+"-btn").Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				rightPad := float32(8)
				if revealMemo.Get() {
					// 3 颗 22px 悬停操作按钮 + 间距，防与主机名/地址叠字。
					rightPad = 78
				}
				return s.Padding(6, rightPad, 6, 10)
			}),
			s.Radius(pal.RBtn), s.Cursor(s.CursorPointer), theme.PressMotionAttr(reduced),
		).Label(item.Name)
		mainBtn.OnPress(func(down bool) { pressedSig.Set(down) })
		theme.AttachTooltip(mainBtn, tip, theme.TooltipRight)

		baseSub := fmt.Sprintf("%s@%s", item.User, item.Endpoint())
		mainBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				if connected {
					ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(pal.Ok), s.NoShrink(true))
				} else {
					ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.BorderWidth(1.2), s.BorderColor(pal.InkFaint.Alpha(0.55)), s.NoShrink(true))
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
						weight := theme.WeightRegular
						if active {
							weight = theme.WeightMedium
						}
						ui.Text(item.Name).Style(
							s.FontSize(13.5), s.FontWeight(weight),
							s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
						)
						if item.Favorite {
							ui.Show(func() bool { return !revealMemo.Get() }, func() {
								ui.Icon(icons.StarFilled).Style(
									s.Width(10.5), s.Height(10.5), s.TextColor(pal.Warning.Alpha(0.85)), s.NoShrink(true),
								)
							})
						}
					})
					ui.Text(func() string {
						if !revealMemo.Get() && len(item.Tags) > 0 {
							return baseSub + " · " + item.Tags[0]
						}
						return baseSub
					}).Style(s.FontSize(11.5), s.TextColor(pal.InkMuted), s.SingleLine(true), s.MinWidth(0))
				})
			})
		})
		mainBtn.OnClick(func() {
			if !p.focusConnectedHostTab(item.ID) {
				p.connectHostAsync(item.ID, pal)
			}
		})

		ui.Show(revealMemo, func() {
			pal.Motion(
				ui.Row().Key(rowKey+"-hover-actions").Style(
					s.Position(s.Absolute), s.Right(6), s.Top(0), s.Bottom(0), s.Align(s.Center), s.Gap(2),
				),
				anim.HoverRevealTransition(),
			).Children(func() {
				connTip := m.SshHostConnect()
				if connected {
					connTip = "新建连接"
				}
				kit.SidebarSmallIconButton(kp+"ssh-conn-"+item.ID, connTip, connTip, icons.Terminal, false, pal, func() {
					p.connectHostAsync(item.ID, pal)
				}, nil)
				starIcon, starLabel := icons.Star, "收藏"
				if item.Favorite {
					starIcon, starLabel = icons.StarFilled, "取消收藏"
				}
				kit.SidebarSmallIconButton(kp+"ssh-star-"+item.ID, starLabel, starLabel, starIcon, item.Favorite, pal, func() {
					if st := p.Store(); st != nil {
						_, _ = st.ToggleFavorite(item.ID)
						p.notifyHosts()
					}
				}, nil)
				kit.SidebarSmallIconButton(kp+"ssh-edit-"+item.ID, m.SshHostEditTitle(), m.SshHostEditTitle(), icons.Pencil, false, pal, func() {
					p.openEditHostModal(item)
				}, nil)
			})
		})
	})
}

func formatHostRowTooltip(item domain.PublicHost) string {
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
	return tip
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

// buildPasswordTextField 渲染与 form.TextField 同源外观的密码掩码输入框，严格调用 .Password(true) 阻止回显与复制。
func buildPasswordTextField(pal theme.Palette, inputKey string, val *ui.Signal[string], label, placeholder string, onChange func(string)) {
	ui.Row().Key(inputKey+"-box").Style(
		s.Width(s.Fill), s.Height(theme.HeightDefault), s.Padding(0, theme.Space8), s.Gap(theme.Space6),
		s.Radius(pal.RBtn), s.Background(pal.Input), s.BorderWidth(1), s.BorderColor(pal.Line),
		s.Align(s.Center),
		s.Hover(s.BorderColor(pal.InkFaint.Alpha(0.55))),
		s.FocusWithin(s.BorderColor(pal.InkFaint.Alpha(0.55))),
		theme.HoverWithAttr(motion.FieldFocusSpec(), pal.Animating),
	).Children(func() {
		ti := ui.TextInputBase(val).Placeholder(placeholder).Password(true)
		if onChange != nil {
			ti.OnChange(func() { onChange(val.Peek()) })
		}
		ti.Key(inputKey).Label(label).Style(
			s.PlaceholderColor(pal.InkFaint), s.FontSize(theme.FontControl),
			s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0),
		).ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
	})
}

func (p *Plugin) buildHostFormModal(pal theme.Palette, m locales.Messages) {
	d := p.hostModal
	if d == nil {
		return
	}
	title := m.SshHostNewTitle()
	if d.EditingID != "" {
		title = m.SshHostEditTitle()
	}
	errSig := ui.NewSignal(d.ErrText)
	closeFn := func() { p.closeHostModal() }
	addField := func(key string, dst *string, label, placeholder string) ui.Element {
		sig := ui.NewSignal(*dst)
		box, _ := form.TextField(pal, form.TextFieldSpec{
			InputKey: key, Value: sig, Label: label, Placeholder: placeholder,
			OnChange: func(v string) { *dst = v },
		})
		return box
	}

	overlay.ModalDialog(pal, overlay.ModalDialogSpec{
		DialogKey: "ssh-host-form-dialog", Label: title, Width: 460, OnClose: closeFn,
		Body: func() {
			ui.Column().Key("ssh-host-form-body").Style(s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10)).Children(func() {
				ui.Text(title).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(pal.Ink))
				addField("ssh-f-name", &d.Name, m.SshHostFieldName(), m.SshHostFieldName())
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
					addField("ssh-f-addr", &d.Address, m.SshHostFieldAddress(), "10.0.0.10").Style(s.Grow(3), s.MinWidth(0))
					addField("ssh-f-port", &d.Port, m.SshHostFieldPort(), "22").Style(s.Grow(1), s.MinWidth(68))
				})
				addField("ssh-f-user", &d.User, m.SshHostFieldUser(), "root")

				// 密码输入：严格调用 .Password(true) 掩码，编辑已有主机时绝不回显旧密码。
				pwdPh := m.SshHostFieldPassword()
				if d.EditingID != "" {
					pwdPh = m.SshHostPasswordKeepHint()
				}
				pwdSig := ui.NewSignal(d.Password)
				buildPasswordTextField(pal, "ssh-f-pwd", pwdSig, m.SshHostFieldPassword(), pwdPh, func(v string) { d.Password = v })

				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
					addField("ssh-f-group", &d.Group, m.SshHostFieldGroup(), m.SshHostFieldGroup()).Style(s.Grow(1), s.MinWidth(0))
					addField("ssh-f-tags", &d.Tags, m.SshHostFieldTags(), "web, prod").Style(s.Grow(1), s.MinWidth(0))
				})
				addField("ssh-f-notes", &d.Notes, m.SshHostFieldNotes(), m.SshHostFieldNotes())
				ui.Show(func() bool { return errSig.Get() != "" }, func() {
					ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger))
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Padding(theme.Space6, 0, 0, 0)).Children(func() {
					if d.EditingID != "" {
						overlay.DialogActionButton(pal, "ssh-host-del", m.SshHostDelete(), overlay.DialogToneDanger, false, func() {
							if st := p.Store(); st != nil {
								_ = st.Delete(d.EditingID)
							}
							p.hostModal = nil
							p.notifyModals()
							p.notifyHosts()
						})
					}
					ui.Box().Style(s.Grow(1))
					overlay.DialogActionButton(pal, "ssh-host-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeFn)
					overlay.DialogActionButton(pal, "ssh-host-save", m.SshHostSave(), overlay.DialogTonePrimary, false, func() {
						port, err := strconv.Atoi(strings.TrimSpace(d.Port))
						if err != nil || port < 1 || port > 65535 {
							d.ErrText = "端口须为 1-65535"
							errSig.Set(d.ErrText)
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
							errSig.Set(d.ErrText)
							return
						}
						p.hostModal = nil
						p.notifyModals()
						p.notifyHosts()
					})
				})
			})
		},
	})
}
