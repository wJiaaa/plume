// scope_switcher.go 在插件页借用右侧面板时画面板顶栏左端的项目切换器：显示选中项目的名字、分支与未提交改动数，
// 点开列出作用域里的各个项目（同样带分支与改动数），选一个即把文件、git 与预览切到那个项目。
package frame

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// scopeProjectItem 是切换器里一个项目的显示数据；不是 git 仓库或状态还没读到时分支为空、改动数为 0。
type scopeProjectItem struct {
	dir, name, branch string
	changes           int
}

// scopeSwitcherSnap 是切换器的快照：作用域里的项目与选中的目录（空串是「全部项目」）；面板没借给插件页时为空。
// canAdd 表示页面给了「添加工作项目」。
type scopeSwitcherSnap struct {
	selected string
	items    []scopeProjectItem
	canAdd   bool
}

func (x scopeSwitcherSnap) equal(y scopeSwitcherSnap) bool {
	return x.selected == y.selected && x.canAdd == y.canAdd && slices.Equal(x.items, y.items)
}

func (x scopeSwitcherSnap) current() scopeProjectItem {
	if x.selected == "" {
		return scopeProjectItem{name: locales.In(locales.ActiveLocale()).PanelScopeAllProjects()}
	}
	for _, it := range x.items {
		if it.dir == x.selected {
			return it
		}
	}
	return scopeProjectItem{}
}

// scopeSwitcherSnapshot 读出借用面板的作用域；只在主窗口、且面板此刻正是这个作用域时才有内容。
func (c *Controller) scopeSwitcherSnapshot() scopeSwitcherSnap {
	sc := c.app.PanelScope()
	if sc == nil || c.app.WindowPopout() != nil || c.activeScope.SessionID != sc.Key {
		return scopeSwitcherSnap{}
	}
	out := scopeSwitcherSnap{selected: sc.Dir, items: make([]scopeProjectItem, 0, len(sc.Projects)), canAdd: sc.AddProject != nil}
	for _, p := range sc.Projects {
		it := scopeProjectItem{dir: p.Dir, name: scopeProjectName(p)}
		if st, ok := c.app.GitStatusFor(p.Dir); ok && st.IsRepo {
			it.branch = st.Branch
			if it.branch == "" {
				it.branch = st.Head
			}
			it.changes = len(st.Changes)
		}
		out.items = append(out.items, it)
	}
	return out
}

// scopeProjectName 是作用域项目给用户看的名字：页面没给名字时用目录名。
func scopeProjectName(p state.PanelScopeProject) string {
	if name := strings.TrimSpace(p.Name); name != "" {
		return name
	}
	return filepath.Base(p.Dir)
}

// subtitle 是菜单里项目名下面的一行：分支与改动数，都没有时写目录。
func (it scopeProjectItem) subtitle(m locales.Messages) string {
	var parts []string
	if it.branch != "" {
		parts = append(parts, it.branch)
	}
	if it.changes > 0 {
		parts = append(parts, m.WtSettingsStatusDirty(it.changes))
	}
	if len(parts) == 0 {
		return display.ShortPath(it.dir, 30)
	}
	return strings.Join(parts, " · ")
}

// scopeSwitcherMinWidth 是切换器最窄仅保留「文件夹图标 + 间距 + 下拉箭头」时的宽度：左 6 + 图标 12 + 间距 3 + 箭头 11 + 右 6。
const scopeSwitcherMinWidth float32 = 38

// scopeSwitcherNaturalWidth 按切换器实际排版字号与内边距估算自然宽度（上限 260），
// 供面板动画期间同帧推算标签滚动区可视宽，避免依赖滞后一帧的 scroll.Bounds().W。
func scopeSwitcherNaturalWidth(it scopeProjectItem, uiCtx *ui.Context) float32 {
	var fam, lang string
	if uiCtx != nil {
		fam = uiCtx.Theme().Font
		lang = uiCtx.Locale()
	}
	shapeW := func(txt string, size float32, weight int) float32 {
		if txt == "" {
			return 0
		}
		var w float32
		for _, g := range ui.Shape(txt, ui.Font{Family: fam, Size: size, Weight: weight, Lang: lang}) {
			w = max(w, g.X+g.Advance)
		}
		return w
	}
	total := float32(6 + 12 + 5 + 2 + 3 + 11 + 6)
	total += shapeW(it.name, 12.5, int(theme.WeightMedium))
	if it.branch != "" {
		total += 5 + 11 + 5 + shapeW(it.branch, 11.5, 400)
	}
	return min(float32(260), total)
}

// buildScopeProjectSwitcher 画项目切换器；面板没借给插件页、或作用域里没有项目时不占位。
func (c *Controller) buildScopeProjectSwitcher(minWidthFn func() float32) {
	snap := ui.NewMemoFunc(func() scopeSwitcherSnap {
		// git 状态刷新完通知的是输入区与浮层域，这里一起订阅，分支与改动数才会跟着变。
		_, _ = c.app.Signals.Watch(kit.DomainPanel), c.app.Signals.Watch(kit.DomainComposer)
		return c.scopeSwitcherSnapshot()
	}, scopeSwitcherSnap.equal)
	// 作用域里的项目一变就拉一次它们的 git 状态，切换器与菜单才有分支和改动数。
	ui.Watch(func() string {
		sn := snap.Get()
		dirs := make([]string, 0, len(sn.items))
		for _, it := range sn.items {
			dirs = append(dirs, it.dir)
		}
		return strings.Join(dirs, "\n")
	}, func(_, _ string) { c.refreshScopeGit(snap.Peek(), false) })
	ui.Show(func() bool { return len(snap.Get().items) > 0 }, func() { c.buildScopeProjectChip(snap, minWidthFn) })
}

// refreshScopeGit 刷新作用域里各项目的 git 状态；force 为假时跳过已有状态或正在刷新的目录。
func (c *Controller) refreshScopeGit(sn scopeSwitcherSnap, force bool) {
	if c.host == nil || c.host.Files == nil || c.host.Files.RefreshGitStatusFor == nil {
		return
	}
	for _, it := range sn.items {
		if _, ok := c.app.GitStatusFor(it.dir); force || !ok && !c.app.GitStatusBusyFor(it.dir) {
			c.host.Files.RefreshGitStatusFor(it.dir, false)
		}
	}
}

// selectScopeProject 把面板切到作用域里的项目 dir，已开的文件、git 与预览标签跟着换到新目录。
func (c *Controller) selectScopeProject(dir string) {
	if c.app.SelectPanelScopeProject(dir) {
		c.SyncOpenPanelsWorkspace(false)
		c.app.Signals.Notify(kit.DomainPanel)
	}
}

func (c *Controller) buildScopeProjectChip(snap *ui.Memo[scopeSwitcherSnap], minWidthFn func() float32) {
	pal := theme.Reader()
	open := ui.NewSignal(false)
	var anchor ui.Element
	cur := func() scopeProjectItem { return snap.Get().current() }
	muted := theme.ColorOf(pal, func(p theme.Palette) s.Color { return p.InkMuted })
	readMinW := func() s.Length {
		if minWidthFn != nil {
			return s.Px(minWidthFn())
		}
		return s.Px(0)
	}
	chip := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:   "panel-scope-project",
		Label: locales.ProjectPickerLabel,
		Tooltip: func() string {
			it := cur()
			if it.dir == "" {
				return it.name
			}
			short := kit.ShortenHomePath(it.dir)
			if it.name == "" {
				return short
			}
			return it.name + " · " + short
		},
		TooltipPlacement: theme.TooltipBottom,
		Tone:             primitive.ToneGhost,
		Radius:           primitive.RadiusSM,
		Height:           24,
		MaxWidth:         260,
		// 空间充足时依靠 panel-tabs-wrap 的高收缩权重（Shrink(1000)）保持切换器自然宽；
		// 当前标签放不下时由 minTabsW 顶起标签区，三端统一迫使切换器先连续收缩（先分支再项目名，最窄留图标与箭头）。
		ExtraStyle:  []s.Attr{s.MinWidth(readMinW), s.Shrink(1), s.Overflow(s.Clip)},
		Padding:     s.Padding(0, 6),
		Active:      open.Get,
		Expanded:    open.Get,
		HasExpanded: true,
		Ref:         &anchor,
		OnClick: func() {
			if !open.Peek() {
				c.refreshScopeGit(snap.Peek(), true)
			}
			open.Set(!open.Peek())
		},
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Gap(0), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Icon(icons.Folder).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(muted))
				// 文字与分支包进可缩至 0 的裁剪容器：内层自留左右边距，满宽与原 Gap(5) 像素一致；
				// 分支权重 1000 先于项目名收起，缩至 0 时仍完整保留文件夹图标与下拉箭头。
				ui.Box().Key("panel-scope-project-text").Style(
					s.MinWidth(0), s.Shrink(1), s.Overflow(s.Clip), s.Align(s.Center),
				).Children(func() {
					ui.Row().Style(s.Padding(0, 2, 0, 5), s.Gap(5), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
						ui.Text(func() string { return cur().name }).Style(
							s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1),
							s.TextColor(theme.ColorOf(pal, func(p theme.Palette) s.Color { return p.Ink })),
						)
						ui.Show(func() bool { return cur().branch != "" }, func() {
							ui.Box().Key("panel-scope-project-branch").Style(
								s.MinWidth(0), s.Shrink(1000), s.Overflow(s.Clip), s.Align(s.Center),
							).Children(func() {
								ui.Row().Style(s.Gap(5), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
									ui.Icon(icons.GitBranch).Style(s.Width(11), s.Height(11), s.NoShrink(true), s.TextColor(muted))
									ui.Text(func() string { return cur().branch }).Style(
										s.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1), s.TextColor(muted),
									)
								})
							})
						})
					})
				})
				ui.Box().Style(s.Width(3), s.NoShrink(true))
				action.DropdownChevron("panel-scope-project-chev", open.Get, 11, muted)
			})
		},
	})
	chip.Description(func() string {
		it := cur()
		if it.branch != "" {
			return it.name + " (" + it.branch + ")"
		}
		return it.name
	})
	overlay.PopoverHost(open.Get, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(overlay.PopoverSpec{
			Key:          "panel-scope-project-menu",
			Anchor:       anchor,
			Placement:    overlay.PlacementBottom,
			Align:        overlay.AlignStart,
			Width:        overlay.PopoverWidthWide,
			MaxHeight:    overlay.PopoverMaxHeight,
			Surface:      overlay.SurfaceMenu,
			Role:         ui.RoleMenu,
			Label:        locales.ProjectPickerLabel,
			HandleEscape: true,
			OnClose:      func() { open.Set(false) },
			Body: func(_ ui.Element) {
				// 菜单开着时分支或改动数变了也要更新列表，语言变化则由 MenuItemSpec 闭包原地响应式刷新。
				type scopeMenuKey struct {
					items  []scopeProjectItem
					canAdd bool
				}
				ui.DynamicOnFunc(func() scopeMenuKey {
					cur := snap.Get()
					return scopeMenuKey{items: cur.items, canAdd: cur.canAdd}
				}, func(_ scopeMenuKey) {
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:              "panel-scope-project-all",
						Icon:             icons.Layers,
						IconSize:         13,
						IconSlotWidth:    -1,
						Title:            locales.PanelScopeAllProjects,
						TitleWeight:      theme.WeightRegular,
						Selected:         func() bool { return snap.Get().selected == "" },
						ReserveCheckSlot: true,
						OnClick: func() {
							open.Set(false)
							c.selectScopeProject("")
						},
					})
					for i, raw := range snap.Peek().items {
						it := raw
						dir := it.dir
						shortDir := kit.ShortenHomePath(dir)
						overlay.MenuItem(overlay.MenuItemSpec{
							Key:              "panel-scope-project-" + strconv.Itoa(i),
							Icon:             icons.Folder,
							IconSize:         13,
							IconSlotWidth:    -1,
							Title:            func() string { return it.name },
							Subtitle:         func() string { return it.subtitle(locales.In(locales.ActiveLocale())) },
							TitleWeight:      theme.WeightRegular,
							Tooltip:          func() string { return shortDir },
							Selected:         func() bool { return snap.Get().selected == dir },
							ReserveCheckSlot: true,
							OnClick: func() {
								open.Set(false)
								c.selectScopeProject(dir)
							},
						})
					}
					if snap.Peek().canAdd {
						overlay.MenuItem(overlay.MenuItemSpec{
							Key:              "panel-scope-project-add",
							Icon:             icons.FolderPlus,
							IconSize:         13,
							IconSlotWidth:    -1,
							Title:            locales.PanelScopeAddProject,
							TitleWeight:      theme.WeightRegular,
							ReserveCheckSlot: true,
							OnClick: func() {
								open.Set(false)
								if sc := c.app.PanelScope(); sc != nil && sc.AddProject != nil {
									sc.AddProject()
								}
							},
						})
					}
				}, func(a, b scopeMenuKey) bool {
					return a.canAdd == b.canAdd && slices.Equal(a.items, b.items)
				})
			},
		})
	})
}
