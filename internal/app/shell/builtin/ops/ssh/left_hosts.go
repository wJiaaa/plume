// left_hosts.go 实现左栏可收起加密主机库列表、分组过滤、收藏排序、快捷入口与新建/编辑主机模态框（密码绝不回显）。
package ssh

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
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

func (p *Plugin) buildLeftHostsColumn(c *ui.Context, pal theme.Palette, m locales.Messages, width float32) {
	st := p.Store()
	reduced := p.app != nil && p.app.ReduceMotion(c)

	ui.Column(c.Key("ssh-left-col")).Width(width).Shrink(0).FillHeight().
		Background(pal.Sidebar).BorderWidth(0, 1, 0, 0).BorderColor(pal.Line).Clip().Children(func() {
		// 1. 头部：标题 + 新建 / 收起按钮
		ui.Row(c.Key("ssh-left-hdr")).FillWidth().Height(38).Padding(0, theme.Space10).Gap(theme.Space6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Icon(c, icons.Server).Size(14, 14).TextColor(pal.InkMuted).Shrink(0)
			ui.Text(c, m.SshHostsTitle()).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).
				TextColor(pal.Ink).Grow(1).MinWidth(0).NoWrap().Clip()
			action.IconButton(c, pal, action.IconSpec{
				Key:      "ssh-add-host-btn",
				Icon:     icons.Plus,
				Label:    m.SshHostsAdd(),
				Tooltip:  m.SshHostsAdd(),
				Size:     24,
				IconSize: 14,
				OnClick: func() {
					p.hostModal = &hostFormModal{Port: "22"}
					c.Invalidate()
				},
			})
			action.IconButton(c, pal, action.IconSpec{
				Key:      "ssh-collapse-hosts-btn",
				Icon:     icons.ChevronLeft,
				Label:    m.SshTermToggleHosts(),
				Tooltip:  m.SshTermToggleHosts(),
				Size:     24,
				IconSize: 13,
				OnClick: func() {
					p.leftCollapsed = true
					c.Invalidate()
				},
			})
		})

		// 2. 搜索框 + 导入/导出模板/批量按钮 + 分组过滤芯片
		ui.Column(c.Key("ssh-left-controls")).FillWidth().Padding(theme.Space8, theme.Space10).Gap(theme.Space6).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			form.SearchBox(c, pal, form.SearchBoxSpec{
				BoxKey:      "ssh-host-search-box",
				InputKey:    "ssh-host-search-in",
				ClearKey:    "ssh-host-search-clr",
				Query:       &p.hostSearch,
				Label:       m.SshHostsSearchPlaceholder(),
				Placeholder: m.SshHostsSearchPlaceholder(),
				Height:      theme.HeightMD,
				Handle:      &p.hostSearchH,
			})
			ui.Row(c.Key("ssh-left-actions")).FillWidth().Wrap().Gap(theme.Space4).Children(func() {
				action.Button(c, pal, action.ButtonSpec{
					Key:   "ssh-import-xlsx-btn",
					Label: m.SshHostsImport(),
					Icon:  icons.FileSpreadsheet,
					Tone:  action.ToneOutline,
					Size:  action.SizeXS,
					OnClick: func() {
						p.openImportDialog(c, m)
					},
				})
				action.Button(c, pal, action.ButtonSpec{
					Key:   "ssh-export-tpl-btn",
					Label: m.SshHostsExportTemplate(),
					Icon:  icons.Download,
					Tone:  action.ToneOutline,
					Size:  action.SizeXS,
					OnClick: func() {
						p.exportTemplateToDownloads(m)
					},
				})
				action.Button(c, pal, action.ButtonSpec{
					Key:   "ssh-batch-open-btn",
					Label: m.SshHostsBatch(),
					Icon:  icons.Terminal,
					Tone:  action.ToneOutline,
					Size:  action.SizeXS,
					OnClick: func() {
						p.openBatchModal()
						c.Invalidate()
					},
				})
			})
			if st != nil {
				groups := st.Groups()
				if len(groups) > 0 {
					ui.Row(c.Key("ssh-group-chips")).FillWidth().Wrap().Gap(theme.Space4).Children(func() {
						action.Chip(c, pal, action.ChipSpec{
							Key:      "ssh-grp-all",
							Label:    m.SshHostsAllGroups(),
							Selected: p.groupFilter == "",
							Accent:   true,
							OnClick: func() {
								p.groupFilter = ""
								c.Invalidate()
							},
						})
						for _, g := range groups {
							grp := g
							action.Chip(c, pal, action.ChipSpec{
								Key:      "ssh-grp-" + grp,
								Label:    grp,
								Selected: p.groupFilter == grp,
								Accent:   true,
								OnClick: func() {
									p.groupFilter = grp
									c.Invalidate()
								},
							})
						}
					})
				}
			}
		})

		// 3. 加密主机列表（收藏优先 → 最近连接 → 名称）
		anim.NativeScroll(c, pal, "ssh-hosts-scroll", &p.hostsScroll, anim.NativeScrollOptions{
			Reduced: reduced,
		}, func() {
			ui.Column(c.Key("ssh-hosts-list")).FillWidth().Padding(theme.Space8).Gap(theme.Space4).Children(func() {
				var hosts []domain.PublicHost
				if st != nil {
					hosts = st.ListPublic(p.groupFilter, p.hostSearch)
				}
				if len(hosts) == 0 {
					ui.Text(c, m.SshHostsEmpty()).FontSize(theme.FontCaption).LineHeight(1.45).
						TextColor(pal.InkFaint).Padding(theme.Space12, theme.Space8)
					return
				}
				for _, item := range hosts {
					p.buildHostRow(c, pal, m, item)
				}
			})
		})
	})
}

func (p *Plugin) buildHostRow(c *ui.Context, pal theme.Palette, m locales.Messages, item domain.PublicHost) {
	connected := p.isHostConnected(item.ID)
	row := ui.Column(c.Key("ssh-host-row-"+item.ID)).FillWidth().Padding(theme.Space8).Gap(theme.Space4).
		Radius(pal.RBtn).Border(1, pal.LineSoft).Background(pal.Card).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(pal.CardHover)
	}
	pal.Hover(row)
	if row.DoubleClicked() {
		p.connectHostAsync(item.ID, pal)
	}

	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			dotCol := pal.InkFaint.Alpha(0.35)
			if connected {
				dotCol = pal.Ok
			}
			ui.Box(c).Size(7, 7).Radius(4).Background(dotCol).Shrink(0)
			ui.Text(c, item.Name).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).Grow(1).MinWidth(0).NoWrap().Clip()
			starIcon := icons.Star
			if item.Favorite {
				starIcon = icons.StarFilled
			}
			action.IconButton(c, pal, action.IconSpec{
				Key:      "ssh-star-" + item.ID,
				Icon:     starIcon,
				Label:    item.Name,
				Size:     20,
				IconSize: 12,
				OnClick: func() {
					if st := p.Store(); st != nil {
						_, _ = st.ToggleFavorite(item.ID)
						c.Invalidate()
					}
				},
			})
			action.IconButton(c, pal, action.IconSpec{
				Key:      "ssh-edit-" + item.ID,
				Icon:     icons.Pencil,
				Label:    m.SshHostEditTitle(),
				Size:     20,
				IconSize: 11.5,
				OnClick: func() {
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
					c.Invalidate()
				},
			})
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, fmt.Sprintf("%s@%s:%d", item.User, item.Address, item.Port)).
				FontSize(theme.FontMicro).TextColor(pal.InkMuted).Grow(1).MinWidth(0).NoWrap().Clip()
			action.Button(c, pal, action.ButtonSpec{
				Key:   "ssh-conn-" + item.ID,
				Label: m.SshHostConnect(),
				Tone:  action.ToneSoft,
				Size:  action.SizeXS,
				OnClick: func() {
					p.connectHostAsync(item.ID, pal)
				},
			})
		})

		if item.Group != "" || len(item.Tags) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(theme.Space4).Children(func() {
				if item.Group != "" {
					display.Badge(c, pal, display.BadgeSpec{Key: "ssh-hb-g-" + item.ID, Text: item.Group, Tone: display.BadgeNeutral})
				}
				for i, tag := range item.Tags {
					if i >= 3 {
						break
					}
					display.Badge(c, pal, display.BadgeSpec{Key: fmt.Sprintf("ssh-hb-t-%s-%d", item.ID, i), Text: tag, Tone: display.BadgeInfo})
				}
			})
		}
	})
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

func (p *Plugin) exportTemplateToDownloads(m locales.Messages) {
	dst := filepath.Join(domain.DefaultDownloadsDir(), fmt.Sprintf("plume-ssh-hosts-template-%s.xlsx", time.Now().Format("20060102")))
	if err := domain.ExportTemplate(dst); err != nil {
		p.notifyToast(err.Error(), true)
		return
	}
	p.notifyToast(m.SshHostsExportTemplate()+": "+dst, false)
}

func (p *Plugin) openImportDialog(c *ui.Context, m locales.Messages) {
	p.importModal = &importPreviewModal{}
	if p.app != nil && p.app.OpenFileDialog != nil {
		openFn := p.app.OpenFileDialog
		go func() {
			paths, err := openFn(mygo.OpenDialogOptions{
				Title:   m.SshImportPickFile(),
				Filters: []mygo.FileFilter{{Name: "Excel (.xlsx)", Extensions: []string{"xlsx"}}},
			})
			if err != nil || len(paths) == 0 {
				return
			}
			prev, perr := domain.ParseImportXLSX(paths[0], p.Store())
			p.dispatchUI(func() {
				if p.importModal == nil {
					p.importModal = &importPreviewModal{}
				}
				if perr != nil {
					p.importModal.ErrText = perr.Error()
					return
				}
				p.importModal.Preview = prev
				p.importModal.Loaded = true
				p.importModal.ErrText = ""
			})
		}()
	}
	if c != nil {
		c.Invalidate()
	}
}
