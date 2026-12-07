// left_hosts.go 实现 plume.ssh 的 RailPageSidebarContributor：以与 Plume 左侧主侧边栏同源的极简无框风格
// 渲染顶部「新建主机」胶囊、轻量融底搜索框、单行运维工具条及可折叠吸顶主机分组列表。
package ssh

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	sshSecPinned    = "__pinned__"
	sshSecUngrouped = "__ungrouped__"
	sshSecSearch    = "__search__"
)

type hostSection struct {
	Key         string
	Title       string
	GroupToAdd  string
	Collapsible bool
	Hosts       []domain.PublicHost
}

// HasRailPageSidebar 报告 plume.ssh 为其独立页提供自定义左侧主侧边栏。
func (p *Plugin) HasRailPageSidebar(pageID string) bool {
	return p.enabled.Load() && pageID == domain.RailPageID
}

// BuildRailPageSidebar 在宿主左侧主侧栏主体区（顶部导航胶囊栏下方、底部系统栏上方）渲染同风格加密主机库。
func (p *Plugin) BuildRailPageSidebar(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.PageSidebarReq) {
	if c == nil || !p.enabled.Load() || req.PageID != domain.RailPageID {
		return
	}
	kp := req.KeyPrefix
	reduced := req.ReducedMotion || (p.app != nil && p.app.ReduceMotion(c))
	scroll := &p.hostsScroll
	if kp != "" {
		scroll = &p.drawerScroll
	}

	// 1. 顶部固定区：padTop=0 使「新建主机」胶囊与默认侧栏「新对话」保持 0px 垂直像素对齐，左右 10px 同轴。
	ui.Column(c.Key(kp+"ssh-sidebar-top")).FillWidth().Shrink(0).Padding(0, 10, 4, 10).Gap(6).Children(func() {
		p.buildNewHostCapsule(c, pal, m, kp, reduced)
		p.buildSidebarSearchBox(c, pal, m, kp)
		p.buildSidebarOpsBar(c, pal, m, kp, reduced)
	})

	// 2. 中部可滚动加密主机列表（复用主侧栏同款吸顶毛玻璃底板、可折叠分组与悬停操作浮现动效）。
	var scrollTopY float32
	applyStickyBg := func(el ui.Element) {
		if !req.VibrantOuter {
			el.Background(req.StickyBg)
			return
		}
		pinned := false
		if scroll != nil && scroll.Y > 1 {
			if r := el.Bounds(); r.H > 0 && r.Y <= scrollTopY+14 {
				pinned = true
			}
		}
		target := float32(0)
		if pinned {
			target = 1
		}
		alpha := anim.AnimateToOrJump(el, "ssh-sticky-pin-bg", target, anim.HoverFadeAnimation(), reduced)
		if alpha > 0.005 {
			el.Radius(pal.RBtn).Background(pal.WindowBg.Alpha(theme.Lerp(0.84, 0.86, pal.DarkMix) * alpha))
		}
	}

	anim.NativeScroll(c, pal, kp+"ssh-hosts-scroll", scroll, anim.NativeScrollOptions{
		Reduced:         reduced,
		TopInset:        4,
		BottomInset:     4,
		OnScrollElement: func(sc ui.Element) { scrollTopY = sc.Bounds().Y },
	}, func() {
		ui.Column(c.Key(kp+"ssh-hosts-list")).FillWidth().Padding(6, 10, 8, 10).Children(func() {
			p.buildHostSections(c, pal, m, kp, applyStickyBg, reduced)
		})
	})
}

func (p *Plugin) buildNewHostCapsule(c *ui.Context, pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	row := ui.ButtonBase(c.Key(kp+"ssh-add-host-btn")).FillWidth().Height(32).Padding(0, 10).Radius(pal.RBtn).
		Cursor(ui.CursorPointer).Label(m.SshHostsAdd())
	bg := pal.Ink.Alpha(theme.Lerp(0.045, 0.06, pal.DarkMix))
	if row.Pressed() {
		bg = pal.Elevated
	} else if row.Hovered() {
		bg = pal.Ink.Alpha(theme.Lerp(0.08, 0.11, pal.DarkMix))
	}
	pal.Hover(row.Background(bg).TextColor(pal.Ink))
	theme.ApplyPressMotion(row, row.Pressed(), reduced)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			kit.AnimatedIcon(c, kp+"ssh-add-host-plus", icons.Plus, 15, pal.Ink, row.Hovered(), reduced)
			ui.Text(c, m.SshHostsAdd()).FontSize(13.5).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine()
		})
	})
	row.OnClick(func() {
		p.openNewHostModal("")
		c.Invalidate()
	})
}

func (p *Plugin) buildSidebarSearchBox(c *ui.Context, pal theme.Palette, m locales.Messages, kp string) {
	box := ui.Row(c.Key(kp+"ssh-host-search-box")).FillWidth().Height(30).Padding(0, 8).Gap(6).
		Radius(pal.RBtn).AlignItems(ui.Center)
	focused := p.hostSearchH.Focused(c)
	bg := pal.Ink.Alpha(theme.Lerp(0.035, 0.08, pal.DarkMix))
	if focused {
		bg = pal.Ink.Alpha(theme.Lerp(0.06, 0.12, pal.DarkMix))
		box.Border(1, pal.Accent.Alpha(theme.Lerp(0.45, 0.55, pal.DarkMix)))
	} else if box.Hovered() {
		bg = pal.Ink.Alpha(theme.Lerp(0.05, 0.105, pal.DarkMix))
	}
	pal.Hover(box.Background(bg))
	box.Children(func() {
		ui.Icon(c, icons.Search).Size(13.5, 13.5).TextColor(pal.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key(kp+"ssh-host-search-in"), &p.hostSearch).
			Label(m.SshHostsSearchPlaceholder()).Placeholder(m.SshHostsSearchPlaceholder()).PlaceholderColor(pal.InkFaint).
			FontSize(12.5).TextColor(pal.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if kp == "" {
			in.Bind(&p.hostSearchH)
		}
		if in.Shortcut(0, ui.KeyEscape) && p.hostSearch != "" {
			p.hostSearch = ""
			c.Invalidate()
		}
		if p.hostSearch != "" {
			kit.SidebarSmallIconButton(c, kp+"ssh-host-search-clr", m.CommonCancel(), m.CommonCancel(), icons.Close, false, pal, func() {
				p.hostSearch = ""
				c.Invalidate()
			}, nil)
		}
	})
}

func (p *Plugin) buildSidebarOpsBar(c *ui.Context, pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	ui.Row(c.Key(kp + "ssh-left-actions")).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
		p.buildSidebarOpsButton(c, pal, kp+"ssh-batch-open-btn", m.SshHostsBatch(), icons.Terminal, reduced, func() {
			p.openBatchModal()
			c.Invalidate()
		})
		p.buildSidebarOpsButton(c, pal, kp+"ssh-import-xlsx-btn", m.SshHostsImport(), icons.FileSpreadsheet, reduced, func() {
			p.openImportDialog(c, m)
		})
		expBtn := ui.ButtonBase(c.Key(kp+"ssh-export-tpl-btn")).Size(28, 28).Radius(pal.RBtn).Center().Shrink(0).
			Cursor(ui.CursorPointer).Label(m.SshHostsExportTemplate())
		theme.AttachTooltip(c, expBtn, m.SshHostsExportTemplate(), theme.TooltipBottom)
		bg, fg := ui.Transparent, pal.Icon
		if expBtn.Pressed() {
			bg, fg = pal.Elevated, pal.Ink
		} else if expBtn.Hovered() {
			bg, fg = pal.CardHover, pal.Ink
		}
		pal.Hover(expBtn.Background(bg))
		theme.ApplyPressMotion(expBtn, expBtn.Pressed(), reduced)
		expBtn.Children(func() {
			kit.AnimatedIcon(c, kp+"ssh-export-tpl-ic", icons.Download, 14, fg, expBtn.Hovered(), reduced)
		})
		expBtn.OnClick(func() {
			p.exportTemplateToDownloads(m)
		})
	})
}

func (p *Plugin) buildSidebarOpsButton(c *ui.Context, pal theme.Palette, key, label string, icon *ui.SVG, reduced bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Grow(1).MinWidth(0).Height(28).Padding(0, 6).Radius(pal.RBtn).
		Cursor(ui.CursorPointer).Label(label)
	theme.AttachTooltip(c, btn, label, theme.TooltipBottom)
	bg, fg := pal.Ink.Alpha(theme.Lerp(0.025, 0.065, pal.DarkMix)), pal.InkMuted
	if btn.Pressed() {
		bg, fg = pal.Elevated, pal.Ink
	} else if btn.Hovered() {
		bg, fg = pal.CardHover, pal.Ink
	}
	pal.Hover(btn.Background(bg).TextColor(fg))
	theme.ApplyPressMotion(btn, btn.Pressed(), reduced)
	btn.Children(func() {
		ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			kit.AnimatedIcon(c, key+"-ic", icon, 13.5, fg, btn.Hovered(), reduced)
			ui.Text(c, label).FontSize(12).FontWeight(theme.WeightRegular).TextColor(fg).SingleLine().MinWidth(0)
		})
	})
	btn.OnClick(onClick)
}

func (p *Plugin) buildHostSections(c *ui.Context, pal theme.Palette, m locales.Messages, kp string, applyStickyBg func(ui.Element), reduced bool) {
	st := p.Store()
	var hosts []domain.PublicHost
	if st != nil {
		hosts = st.ListPublic("", p.hostSearch)
	}
	if len(hosts) == 0 {
		msg := m.SshHostsEmpty()
		if strings.TrimSpace(p.hostSearch) != "" {
			msg = "未找到匹配的主机"
		}
		ui.Column(c.Key(kp+"ssh-sidebar-empty")).FillWidth().Padding(24, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, msg).FontSize(13).LineHeight(1.625).TextColor(pal.InkFaint)
		})
		return
	}

	sections := p.groupHostsForSidebar(hosts, m)
	for i, sec := range sections {
		cur := sec
		wrap := ui.Column(c.Key(kp + "ssh-sec-wrap-" + cur.Key)).FillWidth()
		if i > 0 {
			wrap.Padding(14, 0, 0, 0)
		}
		wrap.Children(func() {
			open := !cur.Collapsible || !p.isHostSectionCollapsed(cur.Key)
			p.buildHostSectionHeader(c, pal, m, kp, cur, open, applyStickyBg, reduced)
			anim.PlumeCollapse(c, kp+"ssh-col-"+cur.Key, open, reduced, func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for _, item := range cur.Hosts {
						p.buildSidebarHostRow(c, pal, m, kp, item, reduced)
					}
				})
			})
		})
	}
}

func (p *Plugin) buildHostSectionHeader(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	kp string,
	sec hostSection,
	open bool,
	applyStickyBg func(ui.Element),
	reduced bool,
) {
	key := kp + "ssh-sec-" + sec.Key
	wrap := ui.Box(c.Key("box-" + key)).FillWidth().Sticky().Top(0).ZIndex(20)
	if applyStickyBg != nil {
		applyStickyBg(wrap)
	}
	hovered := wrap.Hovered()
	fg := pal.InkFaint
	if hovered {
		fg = pal.InkMuted
	}
	liveCount := p.connectedCountIn(sec.Hosts)
	canAdd := sec.Key != sshSecSearch

	wrap.Children(func() {
		renderContent := func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, sec.Title).FontSize(13).FontWeight(500).TextColor(fg).SingleLine().MinWidth(0)
				if sec.Collapsible {
					anim.RotatingChevronReveal(c, open, hovered, 12, fg, reduced)
				}
				ui.Spacer(c)
				if !open || liveCount > 0 {
					summaryAlpha := float32(1)
					if canAdd && hovered {
						summaryAlpha = 0
					}
					summaryBox := ui.Row(c.Key(key + "-summary")).Gap(4).AlignItems(ui.Center)
					alpha := anim.AnimateToOrJump(summaryBox, "alpha", summaryAlpha, anim.HoverFadeAnimation(), reduced)
					summaryBox.Opacity(alpha).Children(func() {
						if liveCount > 0 {
							ui.Box(c).Size(6, 6).Radius(3).Background(pal.Ok).Shrink(0)
							ui.Text(c, fmt.Sprintf("%d/%d", liveCount, len(sec.Hosts))).FontSize(11.5).TextColor(fg).SingleLine()
						} else {
							ui.Text(c, strconv.Itoa(len(sec.Hosts))).FontSize(11.5).TextColor(fg).SingleLine()
						}
					})
				}
			})
		}
		if sec.Collapsible {
			hdr := ui.ButtonBase(c.Key(key)).FillWidth().Height(28).Padding(0, 8).Radius(pal.RBtn).
				Cursor(ui.CursorPointer).Label(sec.Title)
			hdr.Children(renderContent)
			hdr.OnClick(func() {
				p.toggleHostSectionCollapsed(sec.Key)
				c.Invalidate()
			})
		} else {
			ui.Row(c.Key(key)).FillWidth().Height(28).Padding(0, 8).AlignItems(ui.Center).Children(renderContent)
		}
		if canAdd && hovered {
			pal.Motion(
				ui.Row(c.Key(key+"-actions")).Absolute().Right(6).Bottom(0).Height(28).AlignItems(ui.Center).Gap(2),
				anim.HoverRevealTransition(),
			).Children(func() {
				kit.SidebarSmallIconButton(c, key+"-add", m.SshHostsAdd(), m.SshHostsAdd(), icons.Plus, false, pal, func() {
					p.openNewHostModal(sec.GroupToAdd)
					c.Invalidate()
				}, nil)
			})
		}
	})
}
