// left_hosts.go 实现 plume.ssh 的 RailPageSidebarContributor：以与 Plume 左侧主侧边栏同源的极简无框风格
// 渲染顶部「新建主机」胶囊、轻量融底搜索框、单行运维工具条及可折叠吸顶主机分组列表。
package ssh

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/edgefade"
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
func (p *Plugin) BuildRailPageSidebar(pal theme.Palette, m locales.Messages, req stateplugins.PageSidebarReq) {
	if !p.enabled.Load() || req.PageID != domain.RailPageID {
		return
	}
	p.ensureUISignals()
	p.ui.mounted.Store(true)

	kp := req.KeyPrefix
	reduced := req.ReducedMotion || pal.Reduced || p.reduceMotion()
	scroll := kit.EnsureScroll(&p.hostsScroll)
	if kp != "" {
		scroll = kit.EnsureScroll(&p.drawerScroll)
	}

	// 1. 顶部固定区：padTop=0 使「新建主机」胶囊与默认侧栏「新对话」保持 0px 垂直像素对齐，左右 10px 同轴。
	ui.Column().Key(kp+"ssh-sidebar-top").Style(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 10, 4, 10), s.Gap(6),
	).Children(func() {
		p.buildNewHostCapsule(pal, m, kp, reduced)
		p.buildSidebarSearchBox(pal, m, kp)
		p.buildSidebarOpsBar(pal, m, kp, reduced)
	})

	// 2. 中部可滚动加密主机列表（复用主侧栏同款吸顶毛玻璃底板、可折叠分组与悬停操作浮现动效）。
	scrollTopYSig := ui.NewSignal[float32](0)
	vibrancy := ui.Current().Vibrancy()
	isVibrant := func() bool {
		if kp != "" {
			return req.VibrantOuter
		}
		return vibrancy.Get()
	}
	applyStickyBg := func(el ui.Element) {
		alpha := anim.AnimateToOrJump(func() float32 {
			if !isVibrant() {
				return 0
			}
			if scroll != nil && scroll.Y() > 1 {
				if r := el.Bounds(); r.H > 0 && r.Y <= scrollTopYSig.Get()+14 {
					return 1
				}
			}
			return 0
		}, anim.HoverFadeAnimation(), func() bool { return reduced })
		el.Style(s.Dynamic(func() s.Attr {
			if !isVibrant() {
				return s.Background(req.StickyBg)
			}
			av := alpha.Get()
			if av <= 0.005 {
				return s.Attr{}
			}
			return s.Of(s.Radius(pal.RBtn), s.Background(pal.WindowBg.Alpha(theme.Lerp(0.84, 0.86, pal.DarkMix)*av)))
		}))
	}

	anim.NativeScroll(pal, kp+"ssh-hosts-scroll", scroll, anim.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    4,
		BottomInset: 4,
		OnScrollElement: func(sc ui.Element) {
			edgefade.AttachVerticalScroll(sc, scroll, 14, 22)
			ui.Watch(sc.Size().Get, func(sz, _ ui.Size) {
				if sz.Height > 0 {
					scrollTopYSig.Set(sc.Bounds().Y)
				}
			})
		},
	}, func() {
		ui.Column().Key(kp+"ssh-hosts-list").Style(s.Width(s.Fill), s.Padding(6, 10, 8, 10)).Children(func() {
			ui.Dynamic(func() {
				_ = p.watchHosts()
				if p.app != nil {
					_ = p.app.Signals.Watch(kit.DomainSidebar)
					_ = p.app.Signals.Watch(kit.DomainPlugins)
				}
				query := p.ui.hostSearch.Get()
				p.buildHostSections(pal, m, kp, query, applyStickyBg, reduced)
			})
		})
	})
}

func (p *Plugin) buildNewHostCapsule(pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	baseBg := pal.Ink.Alpha(theme.Lerp(0.045, 0.06, pal.DarkMix))
	hoverBg := pal.Ink.Alpha(theme.Lerp(0.08, 0.11, pal.DarkMix))
	row := ui.ButtonBase().Key(kp+"ssh-add-host-btn").Group().Style(
		s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Radius(pal.RBtn),
		s.Cursor(s.CursorPointer), s.Background(baseBg), s.TextColor(pal.Ink),
		s.Hover(s.Background(hoverBg)),
		s.Pressed(s.Background(pal.Elevated)),
		theme.PressMotionStateAttr(reduced),
		theme.HoverWithAttr(motion.ButtonTransitionSpec(), pal.Animating),
	).Label(m.SshHostsAdd())
	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			kit.AnimatedIconGroup(kp+"ssh-add-host-plus", icons.Plus, 15, pal.Ink, reduced)
			ui.Text(m.SshHostsAdd()).Style(
				s.FontSize(13.5), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true),
			)
		})
	})
	row.OnClick(func() {
		p.openNewHostModal("")
	})
}

func (p *Plugin) buildSidebarSearchBox(pal theme.Palette, m locales.Messages, kp string) {
	baseBg := pal.Ink.Alpha(theme.Lerp(0.035, 0.08, pal.DarkMix))
	hoverBg := pal.Ink.Alpha(theme.Lerp(0.05, 0.105, pal.DarkMix))
	focusBg := pal.Ink.Alpha(theme.Lerp(0.06, 0.12, pal.DarkMix))
	focusBorder := pal.Accent.Alpha(theme.Lerp(0.45, 0.55, pal.DarkMix))

	box := ui.Row().Key(kp+"ssh-host-search-box").Style(
		s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(6),
		s.Radius(pal.RBtn), s.Align(s.Center), s.Background(baseBg),
		s.BorderWidth(1), s.BorderColor(s.Transparent),
		s.Hover(s.Background(hoverBg)),
		s.FocusWithin(s.Background(focusBg), s.BorderColor(focusBorder)),
		theme.HoverAttr(pal.Animating),
	)
	box.Children(func() {
		ui.Icon(icons.Search).Style(s.Width(13.5), s.Height(13.5), s.TextColor(pal.InkFaint), s.NoShrink(true))
		ti := ui.TextInputBase(p.ui.hostSearch).
			Placeholder(m.SshHostsSearchPlaceholder()).
			OnChange(func() {
				p.hostSearch = p.ui.hostSearch.Peek()
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape && p.ui.hostSearch.Peek() != "" {
					k.SetText("")
					p.setHostSearch("")
					return true
				}
				return false
			})
		in := ti.Key(kp+"ssh-host-search-in").
			Label(m.SshHostsSearchPlaceholder()).
			Style(
				s.PlaceholderColor(pal.InkFaint), s.FontSize(12.5), s.TextColor(pal.Ink),
				s.Grow(1), s.MinWidth(0),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if kp == "" {
			in.Ref(&p.hostSearchEl)
		}
		ui.Show(func() bool { return p.ui.hostSearch.Get() != "" }, func() {
			kit.SidebarSmallIconButton(kp+"ssh-host-search-clr", m.CommonCancel(), m.CommonCancel(), icons.Close, false, pal, func() {
				p.setHostSearch("")
			}, nil)
		})
	})
}

func (p *Plugin) buildSidebarOpsBar(pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	ui.Row().Key(kp+"ssh-left-actions").Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
		p.buildSidebarOpsButton(pal, kp+"ssh-batch-open-btn", m.SshHostsBatch(), icons.Terminal, reduced, func() {
			p.openBatchModal()
		})
		p.buildSidebarOpsButton(pal, kp+"ssh-import-xlsx-btn", m.SshHostsImport(), icons.FileSpreadsheet, reduced, func() {
			p.openImportDialog(m)
		})
		action.IconButton(pal, action.IconSpec{
			Key:              kp + "ssh-export-tpl-btn",
			Icon:             icons.Download,
			Label:            m.SshHostsExportTemplate(),
			Tooltip:          m.SshHostsExportTemplate(),
			TooltipPlacement: theme.TooltipBottom,
			Size:             28,
			IconSize:         14,
			Radius:           pal.RBtn,
			ShrinkZero:       true,
			OnClick: func() {
				p.exportTemplateToDownloads(m)
			},
		})
	})
}

func (p *Plugin) buildSidebarOpsButton(pal theme.Palette, key, label string, icon *ui.SVG, reduced bool, onClick func()) {
	baseBg := pal.Ink.Alpha(theme.Lerp(0.025, 0.065, pal.DarkMix))
	btn := ui.ButtonBase().Key(key).Group().Style(
		s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 6), s.Radius(pal.RBtn),
		s.Cursor(s.CursorPointer), s.Background(baseBg), s.TextColor(pal.InkMuted),
		s.Hover(s.Background(pal.CardHover), s.TextColor(pal.Ink)),
		s.Pressed(s.Background(pal.Elevated), s.TextColor(pal.Ink)),
		theme.PressMotionStateAttr(reduced),
		theme.HoverWithAttr(motion.ButtonTransitionSpec(), pal.Animating),
	).Label(label)
	theme.AttachTooltip(btn, label, theme.TooltipBottom)
	btn.Children(func() {
		var inheritFg s.Color
		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			kit.AnimatedIconGroup(key+"-ic", icon, 13.5, inheritFg, reduced)
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(theme.WeightRegular), s.SingleLine(true), s.MinWidth(0))
		})
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

func (p *Plugin) buildHostSections(pal theme.Palette, m locales.Messages, kp, query string, applyStickyBg func(ui.Element), reduced bool) {
	st := p.Store()
	var hosts []domain.PublicHost
	if st != nil {
		hosts = st.ListPublic("", query)
	}
	if len(hosts) == 0 {
		msg := m.SshHostsEmpty()
		if strings.TrimSpace(query) != "" {
			msg = "未找到匹配的主机"
		}
		ui.Column().Key(kp+"ssh-sidebar-empty").Style(
			s.Width(s.Fill), s.Padding(24, 8), s.Align(s.Center),
		).Children(func() {
			ui.Text(msg).Style(s.FontSize(13), s.LineHeight(1.625), s.TextColor(pal.InkFaint))
		})
		return
	}

	sections := p.groupHostsForSidebar(hosts, query, m)
	for i, sec := range sections {
		cur := sec
		wrapAttrs := []s.Attr{s.Width(s.Fill)}
		if i > 0 {
			wrapAttrs = append(wrapAttrs, s.Padding(14, 0, 0, 0))
		}
		ui.Column().Key(kp + "ssh-sec-wrap-" + cur.Key).Style(wrapAttrs...).Children(func() {
			open := !cur.Collapsible || !p.isHostSectionCollapsed(cur.Key)
			p.buildHostSectionHeader(pal, m, kp, cur, open, applyStickyBg, reduced)
			anim.PlumeCollapse(kp+"ssh-col-"+cur.Key, open, reduced, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for _, item := range cur.Hosts {
						p.buildSidebarHostRow(pal, m, kp, item, reduced)
					}
				})
			})
		})
	}
}

func (p *Plugin) buildHostSectionHeader(
	pal theme.Palette,
	m locales.Messages,
	kp string,
	sec hostSection,
	open bool,
	applyStickyBg func(ui.Element),
	reduced bool,
) {
	key := kp + "ssh-sec-" + sec.Key
	wrap := ui.Box().Key("box-"+key).Style(
		s.Width(s.Fill), s.Position(s.Sticky), s.Top(0), s.ZIndex(20),
	)
	if applyStickyBg != nil {
		applyStickyBg(wrap)
	}
	hoveredSig := ui.NewSignal(false)
	wrap.OnHover(func(in bool) { hoveredSig.Set(in) })
	fgColor := func() s.Color {
		if hoveredSig.Get() {
			return pal.InkMuted
		}
		return pal.InkFaint
	}
	liveCount := p.connectedCountIn(sec.Hosts)
	canAdd := sec.Key != sshSecSearch

	wrap.Children(func() {
		renderContent := func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
				ui.Text(sec.Title).Style(
					s.FontSize(13), s.FontWeight(theme.WeightMedium),
					s.TextColor(fgColor), s.SingleLine(true), s.MinWidth(0),
				)
				if sec.Collapsible {
					anim.RotatingChevronReveal(open, hoveredSig, 12, pal.InkMuted, reduced)
				}
				ui.Spacer()
				if !open || liveCount > 0 {
					alpha := anim.AnimateToOrJump(func() float32 {
						if canAdd && hoveredSig.Get() {
							return 0
						}
						return 1
					}, anim.HoverFadeAnimation(), func() bool { return reduced })
					ui.Row().Key(key+"-summary").Style(
						s.Gap(4), s.Align(s.Center), ui.LiveOpacity(alpha),
					).Children(func() {
						if liveCount > 0 {
							ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(pal.Ok), s.NoShrink(true))
							ui.Text(fmt.Sprintf("%d/%d", liveCount, len(sec.Hosts))).Style(
								s.FontSize(11.5), s.TextColor(fgColor), s.SingleLine(true),
							)
						} else {
							ui.Text(strconv.Itoa(len(sec.Hosts))).Style(
								s.FontSize(11.5), s.TextColor(fgColor), s.SingleLine(true),
							)
						}
					})
				}
			})
		}
		if sec.Collapsible {
			hdr := ui.ButtonBase().Key(key).Style(
				s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Radius(pal.RBtn), s.Cursor(s.CursorPointer),
			).Label(sec.Title)
			hdr.Children(renderContent)
			hdr.OnClick(func() {
				p.toggleHostSectionCollapsed(sec.Key)
				p.notifyHosts()
			})
		} else {
			ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Align(s.Center)).Children(renderContent)
		}
		if canAdd {
			ui.Show(hoveredSig, func() {
				pal.Motion(
					ui.Row().Key(key+"-actions").Style(
						s.Position(s.Absolute), s.Right(6), s.Bottom(0), s.Height(28), s.Align(s.Center), s.Gap(2),
					),
					anim.HoverRevealTransition(),
				).Children(func() {
					kit.SidebarSmallIconButton(key+"-add", m.SshHostsAdd(), m.SshHostsAdd(), icons.Plus, false, pal, func() {
						p.openNewHostModal(sec.GroupToAdd)
					}, nil)
				})
			})
		}
	})
}
