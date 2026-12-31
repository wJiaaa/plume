// settings_always_allow.go 渲染「以后不再问」永久授权：常规页「权限」分组里的摘要行，
// 与按网站、文件、命令、其他分组且可搜索的管理弹窗（「全部撤销」需二次确认）。
package dialog

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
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
	if h == nil {
		return nil
	}
	if h.alwaysAllow == nil {
		h.alwaysAllow = &alwaysAllowDialog{open: ui.NewSignal(false), confirm: ui.NewSignal(false)}
	}
	return h.alwaysAllow
}

// alwaysAllowOpen 响应式报告管理弹窗是否打开，供设置弹窗 Esc/外侧点击与主窗模态聚合共享。
func (h *Host) alwaysAllowOpen() bool {
	dlg := h.alwaysAllowDialog()
	return dlg != nil && dlg.open.Get()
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
func describeGrant(locale string, g agent.AlwaysAllowGrant, owner string) grantView {
	m := locales.In(locale)
	subject := strings.TrimSpace(g.Subject)
	v := grantView{grant: g, kind: grantOther, icon: icons.Lock, title: g.Subject, owner: owner}
	if origin, ok := strings.CutPrefix(subject, "browser:site:"); ok {
		host, detail := siteHost(origin)
		v.kind, v.icon = grantSite, icons.Globe
		v.title, v.detail, v.full = m.SettingsAlwaysAllowVisit(host), detail, origin
	} else if path, ok := strings.CutPrefix(subject, "browser:file:"); ok {
		v.setPath(m.SettingsAlwaysAllowOpen, localFilePath(path), icons.FileCode)
	} else if path, ok := strings.CutPrefix(subject, "read:"); ok {
		v.setPath(m.SettingsAlwaysAllowRead, path, icons.FileText)
	} else if path, ok := strings.CutPrefix(subject, "write:"); ok {
		v.setPath(m.SettingsAlwaysAllowWriteDir, path, icons.Pencil)
	} else if rest, ok := strings.CutPrefix(subject, "bash:"); ok {
		v.setCommand(m, rest)
	} else if rest, ok := strings.CutPrefix(subject, approval.EscalatedBashGrantPrefix); ok {
		v.setCommand(m, rest)
		v.detail = strings.Trim(v.detail+" · "+m.SettingsAlwaysAllowOutsideSandbox(), " ·")
	} else if site, ok := strings.CutPrefix(subject, "browser:eval:"); ok {
		// 浏览器插件按网页来源记授权（https://example.com），取不到地址时记成 current-tab。
		v.icon, v.full = icons.Code2, site
		if site == "current-tab" {
			v.title, v.full = m.SettingsAlwaysAllowRunScriptCurrentTab(), ""
		} else {
			host, detail := siteHost(site)
			v.title, v.detail = m.SettingsAlwaysAllowRunScript(host), detail
		}
	} else if server, tool, ok := splitMCPToolName(subject); ok {
		// 悬停给出完整工具名：服务名里带双下划线时这里会拆错，原名能让用户认出是哪个工具。
		v.icon, v.title, v.full = icons.Plug, m.SettingsAlwaysAllowMcpTool(tool, server), subject
	} else if utf8.RuneCountInString(subject) > alwaysAllowPathRunes {
		// 认不出的主题原样当标题，长到会被省略时悬停给出全文。
		v.full = subject
	}
	return v
}

func (v *grantView) setCommand(m locales.Messages, rest string) {
	rest = strings.TrimSpace(rest)
	v.kind, v.icon, v.mono = grantCommand, icons.SquareTerminal, true
	cwd, cmd, scoped := splitScopedBashSubject(rest)
	if !scoped {
		v.title, v.full = strings.Join(strings.Fields(rest), " "), rest
		return
	}
	v.title = strings.Join(strings.Fields(cmd), " ")
	v.detail = middleEllipsis(display.ShortPath(cwd, 0), alwaysAllowPathRunes)
	v.full = m.SettingsAlwaysAllowBashScoped(cwd, v.title)
}

// siteHost 取网页来源里给人看的主机名；不是 https 时把完整来源放进明细，免得用户把 http 站当成 https。
func siteHost(origin string) (host, detail string) {
	host = origin
	if u, err := url.Parse(origin); err == nil && u.Host != "" {
		host = u.Host
		if u.Scheme != "https" {
			detail = origin
		}
	}
	return host, detail
}

// localFilePath 把浏览器记下的本地网页地址还原成文件路径。浏览器插件原样记下用户给的地址，
// 可能是 file:// 链接：路径带百分号编码，Windows 的 file:///C:/… 还多一个前导斜杠，不还原就缩短不了家目录。
func localFilePath(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) < len("file://") || !strings.EqualFold(raw[:len("file://")], "file://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" {
		return raw[len("file://"):]
	}
	p := u.Path
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	// file://server/share/a.html 是 Windows 网络共享路径，主机名不能丢，否则会显示成本机的 \share\a.html。
	if host := u.Host; host != "" && !strings.EqualFold(host, "localhost") {
		p = "//" + host + p
	}
	return filepath.FromSlash(p)
}

func (v *grantView) setPath(verb func(string) string, path string, icon *ui.SVG) {
	path = strings.TrimSpace(path)
	name := filepath.Base(path)
	if name == "." || name == string(filepath.Separator) {
		name = path
	}
	v.kind, v.icon, v.title = grantFile, icon, verb(name)
	v.detail, v.full = middleEllipsis(display.ShortPath(path, 0), alwaysAllowPathRunes), path
}

// splitScopedBashSubject 拆解收敛后的 bash:<canonical-cwd>:<normalized-exact-command> 授权键；
// 兼容 Unix 根路径（/...）、Windows 盘符路径（C:\... 或 C:/...）与 UNC 共享路径（\\...）。
func splitScopedBashSubject(rest string) (cwd, cmd string, ok bool) {
	if rest == "" {
		return "", "", false
	}
	searchFrom := -1
	switch {
	case strings.HasPrefix(rest, "/"):
		searchFrom = 1
	case strings.HasPrefix(rest, `\\`):
		searchFrom = 2
	case len(rest) >= 4 && ((rest[0] >= 'A' && rest[0] <= 'Z') || (rest[0] >= 'a' && rest[0] <= 'z')) && rest[1] == ':' && (rest[2] == '\\' || rest[2] == '/'):
		searchFrom = 3
	default:
		return "", "", false
	}
	relIdx := strings.IndexByte(rest[searchFrom:], ':')
	if relIdx <= 0 {
		return "", "", false
	}
	splitIdx := searchFrom + relIdx
	cwd = strings.TrimSpace(rest[:splitIdx])
	cmd = strings.TrimSpace(rest[splitIdx+1:])
	if cwd == "" || cmd == "" {
		return "", "", false
	}
	return cwd, cmd, true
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

// alwaysAllowOwnerResolver 说明一条授权给了谁；按语言懒缓存插件目录显示名。
// 因为用户分不清核心与内置工具这两种叫法，所以 Plume 自带的能力统一叫「Plume」；
// MCP 授权实际给的是外部服务器，所以写出服务器名，插件则用插件目录里的显示名。
// 命名空间是落盘在 always_allow.json 里的协议值（见 approval.PluginTools、ext.PluginMCP），不会改名。
func (a *view) alwaysAllowOwnerResolver() func(locale string, g agent.AlwaysAllowGrant) string {
	var cachedLocale string
	var names map[string]string
	return func(locale string, g agent.AlwaysAllowGrant) string {
		m := locales.In(locale)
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
		if names == nil || cachedLocale != locale {
			cachedLocale = locale
			names = map[string]string{}
			for _, p := range a.pluginCatalog(locale) {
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

// changeAlwaysAllow 改动授权名单并刷新设置；写盘失败时弹错误提示并返回 false，调用方据此决定弹窗关不关。
func (a *view) changeAlwaysAllow(apply func(*agent.AlwaysAllowStore) error) bool {
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.AlwaysAllow == nil {
		return false
	}
	err := apply(a.app.RT.Data.AlwaysAllow)
	if err != nil {
		// 因为只抛系统错误原文时用户看不出撤销到底成没成，所以先说清没撤成、改动没保存，再附上原因。
		a.app.PushToast(ui.Toast{Title: locales.SettingsAlwaysAllowSaveFailed(err.Error()), Type: "error"})
	}
	a.app.Settings.BumpAlwaysAllowRev()
	return err == nil
}

// buildAlwaysAllowRow 在常规页只放一行摘要：记住了几项、点「管理」打开完整清单。
func (a *view) buildAlwaysAllowRow() {
	c := ui.Current()
	count := func() int {
		_ = a.app.Settings.WatchAlwaysAllowRev()
		return len(a.alwaysAllowGrants())
	}
	table.SettingRow(icons.Lock, locales.SettingsAlwaysAllowTitle, func() string {
		loc := locales.In(c.Locale())
		if n := count(); n > 0 {
			return loc.SettingsAlwaysAllowCount(n)
		}
		return loc.SettingsAlwaysAllowEmpty()
	}, func() {
		ui.Show(func() bool { return count() > 0 }, func() {
			action.Button(action.ButtonSpec{
				Key:     "set-always-allow-manage",
				Label:   locales.SettingsAlwaysAllowManage,
				Tone:    action.ToneOutline,
				Size:    action.SizeSM,
				OnClick: func() { a.host.alwaysAllowDialog().open.Set(true) },
			})
		})
	})
}

// buildAlwaysAllowOverlays 挂载管理弹窗与「全部撤销」确认框，由设置子浮层总入口在常规页打开时调用。
func (a *view) buildAlwaysAllowOverlays() {
	c := ui.Current()
	dlg := a.host.alwaysAllowDialog()
	count := func() int {
		_ = a.app.Settings.WatchAlwaysAllowRev()
		return len(a.alwaysAllowGrants())
	}
	// 确认框开着时名单被别处清空（如审批卡上撤销了最后一条），就收起确认框，不显示「撤销全部 0 项」，
	// 也免得管理弹窗一直被确认框拦着关不掉。
	ui.Watch(count, func(n, _ int) {
		if n == 0 && dlg.confirm.Peek() {
			dlg.confirm.Set(false)
		}
	})
	ui.Show(dlg.open.Get, func() {
		a.buildAlwaysAllowDialog(dlg)
	})
	ui.Show(func() bool { return dlg.open.Get() && dlg.confirm.Get() && count() > 0 }, func() {
		ui.DynamicOn(a.app.Settings.WatchAlwaysAllowRev, func(uint64) {
			countNow := len(a.alwaysAllowGrants())
			overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
				BackdropKey:  "always-allow-clear-backdrop",
				DialogKey:    "always-allow-clear-confirm",
				Icon:         icons.Lock,
				Title:        func() string { return locales.In(c.Locale()).SettingsAlwaysAllowClearTitle(countNow) },
				Detail:       locales.SettingsAlwaysAllowClearDetail,
				CancelKey:    "always-allow-clear-cancel",
				CancelLabel:  locales.CommonCancel,
				ConfirmKey:   "always-allow-clear-ok",
				ConfirmLabel: locales.SettingsAlwaysAllowClear,
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel:     func() { dlg.confirm.Set(false) },
				OnConfirm: func() {
					// 写盘失败时只收起确认框，管理弹窗留着：名单还在，用户能看到并重试。
					if a.changeAlwaysAllow((*agent.AlwaysAllowStore).Clear) {
						a.host.closeAlwaysAllow()
						return
					}
					dlg.confirm.Set(false)
				},
			})
		})
	})
}

func (a *view) buildAlwaysAllowDialog(dlg *alwaysAllowDialog) {
	r := theme.Reader()
	iconMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })
	query := ui.NewSignal("")
	total := func() int {
		_ = a.app.Settings.WatchAlwaysAllowRev()
		return len(a.alwaysAllowGrants())
	}
	type listKey struct {
		rev, plugins uint64
		query        string
	}
	// 因为弹窗上下居中，列表一变矮整个弹窗就收拢，搜索框和下一行的「撤销」都会跟着挪位；
	// 所以在内容将要变少前（改搜索词、撤销一条）先记下列表视口此刻的高度当下限，弹窗开着期间只增不减。
	// 下限取的是视口高度，不会撑出滚动条；窗口尺寸一变就作废重记，否则窗口拉矮后列表仍撑着旧高度，空状态会被挤出视口。
	floor := ui.NewSignal(float32(0))
	var listView ui.Element
	holdHeight := func() {
		if h := listView.LayoutBounds().H; h > floor.Peek() {
			floor.Set(h)
		}
	}
	ui.Watch(ui.Current().Size().Get, func(cur, prev ui.Size) {
		if prev != (ui.Size{}) && cur != prev {
			floor.Set(0)
		}
	})
	scroll := ui.NewScrollState()
	// 因为搜索框出现后列表能一次看完的条数不变，开着弹窗时撤到不满 6 条也留着它，免得弹窗突然收一截、按钮跳走。
	searchShown := false
	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "always-allow-backdrop",
		DialogKey:   "always-allow-dialog",
		Label:       locales.SettingsAlwaysAllowTitle,
		Width:       560,
		BlockClose:  dlg.confirm.Peek,
		OnClose:     a.host.closeAlwaysAllow,
		Body: func() {
			ui.Column().Key("always-allow-shell").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space4)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Icon(icons.Lock).Style(s.Width(16), s.Height(16), s.TextColor(iconMuted), s.NoShrink(true))
						ui.Text(locales.SettingsAlwaysAllowTitle).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
					})
					ui.Text(locales.SettingsAlwaysAllowDetail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(s.Palette.TextMuted))
				})
				ui.Show(func() bool {
					if query.Get() != "" || total() >= alwaysAllowSearchMin {
						searchShown = true
					}
					return searchShown
				}, func() {
					// 因为搜索框外框带 Grow(1)，直接放进纵向列会被撑高，所以套一层横向行，让它只横向铺满。
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
						form.SearchBox(form.SearchBoxSpec{
							BoxKey:      "always-allow-search",
							InputKey:    "always-allow-search-input",
							ClearKey:    "always-allow-search-clear",
							Query:       query,
							Label:       locales.SettingsAlwaysAllowSearch,
							Placeholder: locales.SettingsAlwaysAllowSearch,
							ClearLabel:  locales.CommonClearSearch,
						})
					})
				})
				// 因为摘要写着记住了几项，弹窗却只露出一部分时用户不知道还能往下翻，
				// 所以窗口够高就把列表放到 560 高一次看完；放不下时常显滚动条并上下渐隐，提示还有内容。
				listView = layout.NativeScroll("always-allow-scroll", scroll, layout.NativeScrollOptions{
					MinHeight: 96, MaxHeight: 560, Grow: true, Shrink: true,
					AlwaysShowBar:  true,
					EdgeFadeColor:  theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Float }),
					EdgeFadeHeight: 20,
					OnScrollElement: func(sc ui.Element) {
						sc.Label(locales.SettingsAlwaysAllowTitle)
					},
				}, func() {
					ui.Column().Key("always-allow-list").Style(s.Width(s.Fill), s.MinHeight(func() s.Length { return s.Px(floor.Get()) })).Children(func() {
						// 插件目录可能在弹窗打开后才加载完，归属名要跟着从命名空间换成显示名。
						ui.DynamicOn(func() listKey {
							return listKey{rev: a.app.Settings.WatchAlwaysAllowRev(), plugins: a.app.PluginsSignals().WatchCatalog(), query: query.Get()}
						}, func(k listKey) {
							a.buildAlwaysAllowList(k.query, holdHeight)
						})
					})
				})
				// 换搜索词时先保住高度，再回到列表顶部：滚到底后再搜，唯一的匹配项不能停在视口上方看不见。
				ui.Watch(query.Get, func(cur, prev string) {
					if cur == prev {
						return
					}
					holdHeight()
					scroll.ScrollTo(0, 0)
				})
				ui.Row().Key("always-allow-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Show(func() bool { return total() > 0 }, func() {
						action.Button(action.ButtonSpec{
							Key:     "always-allow-clear",
							Label:   locales.SettingsAlwaysAllowClear,
							Tone:    action.ToneDangerOutline,
							Size:    action.SizeXL,
							OnClick: func() { dlg.confirm.Set(true) },
						})
					})
					ui.Spacer()
					overlay.DialogActionButton("always-allow-done", locales.CommonDone, overlay.DialogTonePrimary, false, a.host.closeAlwaysAllow)
				})
			})
		},
	})
}

func (a *view) buildAlwaysAllowList(query string, hold func()) {
	c := ui.Current()
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	grants := a.alwaysAllowGrants()
	ownerName := a.alwaysAllowOwnerResolver()
	filterLoc := ui.Untrack(c.Locale)
	q := strings.ToLower(strings.TrimSpace(query))
	var groups [grantKinds][]grantView
	matched := 0
	// 因为 List 按记住的先后返回，而刚点过「以后不再问」的那条最可能要找，所以倒序把新的排前面。
	for i := len(grants) - 1; i >= 0; i-- {
		v := describeGrant(filterLoc, grants[i], ownerName(filterLoc, grants[i]))
		if q != "" && !v.matches(q) {
			continue
		}
		groups[v.kind] = append(groups[v.kind], v)
		matched++
	}
	if matched == 0 {
		hasGrants := len(grants) > 0
		// 因为列表高度在搜索时被保住，所以空状态撑满这块区域并居中，不贴在顶上留一大片空白。
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Padding(theme.Space24, 0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(func() string {
				loc := locales.In(c.Locale())
				if hasGrants {
					return loc.SettingsAlwaysAllowNoMatch()
				}
				return loc.SettingsAlwaysAllowNone()
			}).Style(s.FontSize(theme.FontSmall), s.TextColor(s.Palette.TextMuted))
		})
		return
	}
	titles := [grantKinds]func() string{
		locales.SettingsAlwaysAllowGroupSites, locales.SettingsAlwaysAllowGroupFiles,
		locales.SettingsAlwaysAllowGroupCommands, locales.SettingsAlwaysAllowGroupOther,
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space16), s.Padding(theme.Space4, 0)).Children(func() {
		for kind, items := range groups {
			if len(items) == 0 {
				continue
			}
			ui.Column().Key("always-allow-group-"+strconv.Itoa(kind)).Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Padding(0, theme.Space4, theme.Space4, theme.Space4)).Children(func() {
					ui.Text(titles[kind]).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.TextMuted))
					ui.Text(strconv.Itoa(len(items))).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(inkFaint))
				})
				// 行键取授权本身（插件 + 主题），撤销一条后下一条不会顶替它的键，串用悬停与提示状态。
				for _, v := range items {
					a.buildAlwaysAllowItem("always-allow-item-"+v.grant.Plugin+"\x00"+v.grant.Subject, v, ownerName, hold)
				}
			})
		}
	})
}

func (a *view) buildAlwaysAllowItem(key string, v grantView, ownerName func(string, agent.AlwaysAllowGrant) string, hold func()) {
	c := ui.Current()
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	iconMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })
	grant := v.grant
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12), s.Padding(theme.Space6, theme.Space4)).Children(func() {
		ui.Box().Style(
			s.Width(28), s.Height(28), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBtn), s.Background(cur.CardHover)) }),
		).Children(func() {
			ui.Icon(v.icon).Style(s.Width(15), s.Height(15), s.TextColor(iconMuted))
		})
		text := ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2))
		if v.full != "" {
			theme.AttachTooltip(text, func() string {
				return describeGrant(c.Locale(), grant, "").full
			}, theme.TooltipTop)
		}
		text.Children(func() {
			title := ui.Text(func() string {
				return describeGrant(c.Locale(), grant, "").title
			}).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"))
			if v.mono {
				title.Style(s.Font("monospace"), s.FontSize(theme.FontSmall))
			}
			// 因为归属（哪个插件拿到的授权）比位置更不能丢，所以位置可被挤省略，归属单独一段不收缩。
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				caption := s.Of(s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.SingleLine(true))
				if v.detail == "" {
					ui.Text(func() string {
						return ownerName(c.Locale(), grant)
					}).Style(caption, s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
					return
				}
				ui.Text(v.detail).Style(caption, s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
				// 超长的插件名或 MCP 服务名最多占六成宽，免得把位置挤没、顶到「撤销」按钮。
				ui.Text(func() string {
					return " · " + ownerName(c.Locale(), grant)
				}).Style(caption, s.NoShrink(true), s.MaxWidth(s.Percent(60)), s.Ellipsis("…"))
			})
		})
		action.Button(action.ButtonSpec{
			Key:   key + "-revoke",
			Label: locales.SettingsAlwaysAllowRevoke,
			Tone:  action.ToneGhost,
			Size:  action.SizeSM,
			OnClick: func() {
				hold()
				a.changeAlwaysAllow(func(store *agent.AlwaysAllowStore) error { return store.Revoke(grant) })
			},
		})
	})
}
