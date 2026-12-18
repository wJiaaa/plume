// settings_always_allow.go 渲染「以后不再问」永久授权：常规页「权限」分组里的摘要行，
// 与按网站、文件、命令、其他分组且可搜索的管理弹窗（「全部撤销」需二次确认）。
package dialog

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// 因为授权少时一眼就能看完，搜索框只是噪音，所以满 6 条才出现。
	alwaysAllowSearchMin = 6
	// 因为路径的开头（~/项目）和结尾（所在目录与文件名）最能认出位置，所以超过这个字数时省略中段；
	// 48 个字符大约是 560 宽弹窗里一行明细留给路径的宽度。
	alwaysAllowPathRunes = 48
)

// alwaysAllowDialog 持有管理弹窗与「全部撤销」确认框的开关信号，随设置宿主常驻。
type alwaysAllowDialog struct {
	open, confirm *ui.Signal[bool]
}

func (h *Host) alwaysAllowDialog() *alwaysAllowDialog {
	if h.alwaysAllow == nil {
		h.alwaysAllow = &alwaysAllowDialog{open: ui.NewSignal(false), confirm: ui.NewSignal(false)}
	}
	return h.alwaysAllow
}

// alwaysAllowOpen 报告管理弹窗是否打开，供设置弹窗判断 Escape 与外侧点击该交给谁。
func (h *Host) alwaysAllowOpen() bool {
	return h.alwaysAllow != nil && h.alwaysAllow.open.Peek()
}

// closeAlwaysAllow 关掉管理弹窗与确认框；离开常规页或关闭设置时调用，避免回来时弹窗自己冒出来。
func (h *Host) closeAlwaysAllow() {
	if h.alwaysAllow != nil {
		h.alwaysAllow.confirm.Set(false)
		h.alwaysAllow.open.Set(false)
	}
}

type grantKind uint8

const (
	grantSite grantKind = iota
	grantFile
	grantCommand
	grantOther
	grantKinds
)

// grantView 是一条授权给人看的样子：标题说做什么，明细说在哪里、归谁。
type grantView struct {
	grant  agent.AlwaysAllowGrant
	kind   grantKind
	icon   *ui.SVG
	title  string
	mono   bool   // 标题是命令原文，用等宽字体
	detail string // 缩短后的位置或非常规来源，可空
	full   string // 悬停提示里的完整原文，可空
	owner  string
}

func (v grantView) matches(query string) bool {
	for _, text := range []string{v.title, v.detail, v.full, v.owner, v.grant.Subject} {
		if strings.Contains(strings.ToLower(text), query) {
			return true
		}
	}
	return false
}

// describeGrant 把授权主题翻成人话；认不出的主题原样显示在「其他」里，保证新类型不会凭空消失。
func describeGrant(m locales.Messages, g agent.AlwaysAllowGrant, owner string) grantView {
	v := grantView{grant: g, kind: grantOther, icon: icons.Lock, title: g.Subject, owner: owner}
	subject := strings.TrimSpace(g.Subject)
	if origin, ok := strings.CutPrefix(subject, "browser:site:"); ok {
		host := origin
		if u, err := url.Parse(origin); err == nil && u.Host != "" {
			host = u.Host
			if u.Scheme != "https" {
				v.detail = origin
			}
		}
		v.kind, v.icon, v.title = grantSite, icons.Globe, m.SettingsAlwaysAllowVisit(host)
	} else if path, ok := strings.CutPrefix(subject, "browser:file:"); ok {
		v.setPath(m.SettingsAlwaysAllowOpen, path, icons.FileCode)
	} else if path, ok := strings.CutPrefix(subject, "read:"); ok {
		v.setPath(m.SettingsAlwaysAllowRead, path, icons.FileText)
	} else if path, ok := strings.CutPrefix(subject, "write:"); ok {
		v.setPath(m.SettingsAlwaysAllowWrite, path, icons.Pencil)
	} else if cmd, ok := strings.CutPrefix(subject, "bash:"); ok {
		cmd = strings.TrimSpace(cmd)
		v.kind, v.icon, v.mono, v.full = grantCommand, icons.SquareTerminal, true, cmd
		v.title = strings.Join(strings.Fields(cmd), " ")
	} else if site, ok := strings.CutPrefix(subject, "browser:eval:"); ok {
		v.icon, v.title = icons.Code2, m.SettingsAlwaysAllowRunScript(site)
	} else if server, tool, ok := splitMCPToolName(subject); ok {
		v.icon, v.title = icons.Plug, m.SettingsAlwaysAllowMcpTool(tool, server)
	}
	return v
}

func (v *grantView) setPath(verb func(string) string, path string, icon *ui.SVG) {
	path = strings.TrimSpace(path)
	name := filepath.Base(path)
	if name == "." || name == string(filepath.Separator) {
		name = path
	}
	v.kind, v.icon, v.title = grantFile, icon, verb(name)
	v.detail, v.full = middleEllipsis(kit.ShortenHomePath(path), alwaysAllowPathRunes), path
}

// splitMCPToolName 拆出 mcp__<服务>__<工具> 限定名里的服务与工具；带哈希后缀的超长名拆不出时原样显示。
func splitMCPToolName(name string) (server, tool string, ok bool) {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return "", "", false
	}
	server, tool, ok = strings.Cut(rest, "__")
	return server, tool, ok && server != "" && tool != ""
}

func middleEllipsis(text string, limit int) string {
	runes := []rune(text)
	if limit < 5 || len(runes) <= limit {
		return text
	}
	head := (limit - 1) / 2
	tail := limit - 1 - head
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}

// alwaysAllowOwnerNamer 说明一条授权给了谁；插件目录只在第一次用到时查。
// 因为用户分不清核心与内置工具这两种叫法，所以 Plume 自带的能力统一叫「Plume」；
// MCP 授权实际给的是外部服务器，所以写出服务器名，插件则用插件目录里的显示名。
// 命名空间是落盘在 always_allow.json 里的协议值（见 approval.PluginTools、ext.PluginMCP），不会改名。
func (a *view) alwaysAllowOwnerNamer(m locales.Messages) func(agent.AlwaysAllowGrant) string {
	var names map[string]string
	return func(g agent.AlwaysAllowGrant) string {
		ns := g.Plugin
		switch ns {
		case "", "plume.tools":
			return m.SettingsAlwaysAllowCore()
		case "plume.mcp":
			if server, _, ok := splitMCPToolName(strings.TrimSpace(g.Subject)); ok {
				return m.SettingsAlwaysAllowMcpServer(server)
			}
			return m.SettingsAlwaysAllowMcpOwner()
		}
		if names == nil {
			names = map[string]string{}
			for _, p := range a.pluginCatalog(m) {
				names[p.ID] = p.Name
				for _, e := range p.Engines {
					if p.Name != "" && e.DisplayName != "" {
						names[p.ID+"/"+e.EngineID] = p.Name + " · " + e.DisplayName
					}
				}
			}
		}
		if name := names[ns]; name != "" {
			return name
		}
		if pid, eid, ok := strings.Cut(ns, "/"); ok && names[pid] != "" {
			return names[pid] + " · " + eid
		}
		return ns
	}
}

func (a *view) alwaysAllowGrants() []agent.AlwaysAllowGrant {
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.AlwaysAllow == nil {
		return nil
	}
	return a.app.RT.Data.AlwaysAllow.List()
}

func (a *view) changeAlwaysAllow(apply func(*agent.AlwaysAllowStore) error) {
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.AlwaysAllow == nil {
		return
	}
	if err := apply(a.app.RT.Data.AlwaysAllow); err != nil {
		a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
	a.app.SyncSettingsSignals()
	a.app.Signals.Notify(kit.DomainSettings)
}

// buildAlwaysAllowRow 在常规页只放一行摘要：记住了几项、点「管理」打开完整清单。
func (a *view) buildAlwaysAllowRow(m locales.Messages) {
	ss := a.app.SettingsSignals()
	count := func() int {
		_ = ss.AlwaysAllowRev.Get()
		return len(a.alwaysAllowGrants())
	}
	table.ReactiveSettingRowWithIcon(icons.Lock, m.SettingsAlwaysAllowTitle, func() string {
		if n := count(); n > 0 {
			return m.SettingsAlwaysAllowCount(n)
		}
		return m.SettingsAlwaysAllowEmpty()
	}, func() {
		ui.Show(func() bool { return count() > 0 }, func() {
			action.Button(action.ButtonSpec{
				Key:     "set-always-allow-manage",
				Label:   m.SettingsAlwaysAllowManage,
				Tone:    action.ToneOutline,
				Size:    action.SizeSM,
				OnClick: func() { a.host.alwaysAllowDialog().open.Set(true) },
			})
		})
	})
}

// buildAlwaysAllowOverlays 挂载管理弹窗与「全部撤销」确认框，由设置子浮层总入口在常规页打开时调用。
func (a *view) buildAlwaysAllowOverlays(m locales.Messages) {
	dlg := a.host.alwaysAllowDialog()
	ui.Show(dlg.open.Get, func() {
		a.buildAlwaysAllowDialog(m, dlg)
	})
	ui.Show(func() bool { return dlg.open.Get() && dlg.confirm.Get() }, func() {
		ss := a.app.SettingsSignals()
		ui.DynamicOn(ss.AlwaysAllowRev.Get, func(uint64) {
			r := theme.Reader()
			overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
				BackdropKey:  "always-allow-clear-backdrop",
				DialogKey:    "always-allow-clear-confirm",
				Icon:         icons.Lock,
				IconColor:    r.Peek().Danger,
				Title:        m.SettingsAlwaysAllowClearTitle(len(a.alwaysAllowGrants())),
				Detail:       m.SettingsAlwaysAllowClearDetail(),
				CancelKey:    "always-allow-clear-cancel",
				CancelLabel:  m.CommonCancel,
				ConfirmKey:   "always-allow-clear-ok",
				ConfirmLabel: m.SettingsAlwaysAllowClear(),
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel:     func() { dlg.confirm.Set(false) },
				OnConfirm: func() {
					a.changeAlwaysAllow((*agent.AlwaysAllowStore).Clear)
					a.host.closeAlwaysAllow()
				},
			})
		})
	})
}

func (a *view) buildAlwaysAllowDialog(m locales.Messages, dlg *alwaysAllowDialog) {
	ss := a.app.SettingsSignals()
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	iconMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })
	query := ui.NewSignal("")
	total := func() int {
		_ = ss.AlwaysAllowRev.Get()
		return len(a.alwaysAllowGrants())
	}
	type listKey struct {
		rev   uint64
		query string
	}
	// 因为弹窗上下居中，列表一变矮整个弹窗就收拢，搜索框和下一行的「撤销」都会跟着挪位；
	// 所以在内容将要变少前（改搜索词、撤销一条）先记下列表此刻的高度当下限，弹窗开着期间只增不减。
	floor := ui.NewSignal(float32(0))
	var listView ui.Element
	holdHeight := func() {
		if h := listView.LayoutBounds().H; h > floor.Peek() {
			floor.Set(h)
		}
	}
	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "always-allow-backdrop",
		DialogKey:   "always-allow-dialog",
		Label:       m.SettingsAlwaysAllowTitle,
		Width:       560,
		BlockClose:  dlg.confirm.Peek,
		OnClose:     a.host.closeAlwaysAllow,
		Body: func() {
			ui.Column().Key("always-allow-shell").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space4)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Icon(icons.Lock).Style(s.Width(16), s.Height(16), s.TextColor(iconMuted), s.NoShrink(true))
						ui.Text(m.SettingsAlwaysAllowTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
					})
					ui.Text(m.SettingsAlwaysAllowDetail()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(inkMuted))
				})
				ui.Show(func() bool { return query.Get() != "" || total() >= alwaysAllowSearchMin }, func() {
					// 因为搜索框外框带 Grow(1)，直接放进纵向列会被撑高，所以套一层横向行，让它只横向铺满。
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
						form.SearchBox(form.SearchBoxSpec{
							BoxKey:      "always-allow-search",
							InputKey:    "always-allow-search-input",
							ClearKey:    "always-allow-search-clear",
							Query:       query,
							Label:       m.SettingsAlwaysAllowSearch(),
							Placeholder: m.SettingsAlwaysAllowSearch(),
							ClearLabel:  m.CommonClearSearch,
						})
					})
				})
				// 因为摘要写着记住了几项，弹窗却只露出一部分时用户不知道还能往下翻，
				// 所以窗口够高就把列表放到 560 高一次看完；放不下时常显滚动条并上下渐隐，提示还有内容。
				listView = layout.NativeScroll("always-allow-scroll", nil, layout.NativeScrollOptions{
					MinHeight: 96, MaxHeight: 560, Grow: true, Shrink: true, Label: m.SettingsAlwaysAllowTitle(),
					AlwaysShowBar:  true,
					EdgeFadeColor:  theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Float }),
					EdgeFadeHeight: 20,
				}, func() {
					ui.Column().Key("always-allow-list").Style(s.Width(s.Fill), s.MinHeight(func() s.Length { return s.Px(floor.Get()) })).Children(func() {
						ui.DynamicOn(func() listKey { return listKey{rev: ss.AlwaysAllowRev.Get(), query: query.Get()} }, func(k listKey) {
							a.buildAlwaysAllowList(m, k.query, holdHeight)
						})
					})
				})
				ui.Watch(query.Get, func(string, string) { holdHeight() })
				ui.Row().Key("always-allow-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Show(func() bool { return total() > 0 }, func() {
						action.Button(action.ButtonSpec{
							Key:     "always-allow-clear",
							Label:   m.SettingsAlwaysAllowClear,
							Tone:    action.ToneDangerOutline,
							Size:    action.SizeXL,
							OnClick: func() { dlg.confirm.Set(true) },
						})
					})
					ui.Spacer()
					overlay.DialogActionButton("always-allow-done", m.CommonDone(), overlay.DialogTonePrimary, false, a.host.closeAlwaysAllow)
				})
			})
		},
	})
}

func (a *view) buildAlwaysAllowList(m locales.Messages, query string, hold func()) {
	r := theme.Reader()
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	grants := a.alwaysAllowGrants()
	ownerName := a.alwaysAllowOwnerNamer(m)
	q := strings.ToLower(strings.TrimSpace(query))
	var groups [grantKinds][]grantView
	matched := 0
	// 因为 List 按记住的先后返回，而刚点过「以后不再问」的那条最可能要找，所以倒序把新的排前面。
	for i := len(grants) - 1; i >= 0; i-- {
		v := describeGrant(m, grants[i], ownerName(grants[i]))
		if q != "" && !v.matches(q) {
			continue
		}
		groups[v.kind] = append(groups[v.kind], v)
		matched++
	}
	if matched == 0 {
		empty := m.SettingsAlwaysAllowNone()
		if len(grants) > 0 {
			empty = m.SettingsAlwaysAllowNoMatch()
		}
		// 因为列表高度在搜索时被保住，所以空状态撑满这块区域并居中，不贴在顶上留一大片空白。
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Padding(theme.Space24, 0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(empty).Style(s.FontSize(theme.FontSmall), s.TextColor(inkMuted))
		})
		return
	}
	titles := [grantKinds]string{
		m.SettingsAlwaysAllowGroupSites(), m.SettingsAlwaysAllowGroupFiles(),
		m.SettingsAlwaysAllowGroupCommands(), m.SettingsAlwaysAllowGroupOther(),
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space16), s.Padding(theme.Space4, 0)).Children(func() {
		for kind, items := range groups {
			if len(items) == 0 {
				continue
			}
			ui.Column().Key("always-allow-group-"+strconv.Itoa(kind)).Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Padding(0, theme.Space4, theme.Space4, theme.Space4)).Children(func() {
					ui.Text(titles[kind]).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(inkMuted))
					ui.Text(strconv.Itoa(len(items))).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(inkFaint))
				})
				for i, v := range items {
					a.buildAlwaysAllowItem(m, "always-allow-item-"+strconv.Itoa(kind)+"-"+strconv.Itoa(i), v, hold)
				}
			})
		}
	})
}

func (a *view) buildAlwaysAllowItem(m locales.Messages, key string, v grantView, hold func()) {
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	iconMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12), s.Padding(theme.Space6, theme.Space4)).Children(func() {
		ui.Box().Style(
			s.Width(28), s.Height(28), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBtn), s.Background(cur.CardHover)) }),
		).Children(func() {
			ui.Icon(v.icon).Style(s.Width(15), s.Height(15), s.TextColor(iconMuted))
		})
		text := ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2))
		if v.full != "" {
			theme.AttachTooltip(text, v.full, theme.TooltipTop)
		}
		text.Children(func() {
			title := ui.Text(v.title).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"))
			if v.mono {
				title.Style(s.Font("monospace"), s.FontSize(theme.FontSmall))
			}
			// 因为归属（哪个插件拿到的授权）比位置更不能丢，所以位置可被挤省略，归属单独一段不收缩。
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				caption := s.Of(s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.SingleLine(true))
				if v.detail == "" {
					ui.Text(v.owner).Style(caption, s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
					return
				}
				ui.Text(v.detail).Style(caption, s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
				ui.Text(" · "+v.owner).Style(caption, s.NoShrink(true))
			})
		})
		grant := v.grant
		action.Button(action.ButtonSpec{
			Key:   key + "-revoke",
			Label: m.SettingsAlwaysAllowRevoke,
			Tone:  action.ToneGhost,
			Size:  action.SizeSM,
			OnClick: func() {
				hold()
				a.changeAlwaysAllow(func(store *agent.AlwaysAllowStore) error { return store.Revoke(grant) })
			},
		})
	})
}
