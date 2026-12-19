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

func (x scopeSwitcherSnap) itemsKey() string {
	var b strings.Builder
	for _, it := range x.items {
		b.WriteString(it.dir + "\x00" + it.name + "\x00" + it.branch + "\x00" + strconv.Itoa(it.changes) + "\n")
	}
	return b.String()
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
		return shortScopePath(it.dir)
	}
	return strings.Join(parts, " · ")
}

// shortScopePath 是菜单里的项目路径：家目录写成 ~，太长时省略中间，保住开头和末尾的项目目录名。
func shortScopePath(dir string) string {
	const limit, head = 30, 12
	p := []rune(kit.ShortenHomePath(dir))
	if len(p) <= limit {
		return string(p)
	}
	return string(p[:head]) + "…" + string(p[len(p)-(limit-head-1):])
}

// buildScopeProjectSwitcher 画项目切换器；面板没借给插件页、或作用域里没有项目时不占位。
func (c *Controller) buildScopeProjectSwitcher() {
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
	ui.Show(func() bool { return len(snap.Get().items) > 0 }, func() { c.buildScopeProjectChip(snap) })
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

func (c *Controller) buildScopeProjectChip(snap *ui.Memo[scopeSwitcherSnap]) {
	pal := theme.Reader()
	open := ui.NewSignal(false)
	var anchor ui.Element
	cur := func() scopeProjectItem { return snap.Get().current() }
	muted := theme.ColorOf(pal, func(p theme.Palette) s.Color { return p.InkMuted })
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:              "panel-scope-project",
		Label:            locales.ProjectPickerLabel,
		Tooltip:          func() string { return kit.ShortenHomePath(cur().dir) },
		TooltipPlacement: theme.TooltipBottom,
		Tone:             primitive.ToneGhost,
		Radius:           primitive.RadiusSM,
		Height:           24,
		MaxWidth:         260,
		Padding:          s.Padding(0, 6),
		Active:           open.Get,
		Expanded:         open.Get,
		HasExpanded:      true,
		Ref:              &anchor,
		OnClick: func() {
			if !open.Peek() {
				c.refreshScopeGit(snap.Peek(), true)
			}
			open.Set(!open.Peek())
		},
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Gap(5), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Icon(icons.Folder).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(muted))
				ui.Text(func() string { return cur().name }).Style(
					s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.MinWidth(0),
					s.TextColor(theme.ColorOf(pal, func(p theme.Palette) s.Color { return p.Ink })),
				)
				ui.Show(func() bool { return cur().branch != "" }, func() {
					ui.Icon(icons.GitBranch).Style(s.Width(11), s.Height(11), s.NoShrink(true), s.TextColor(muted))
					ui.Text(func() string { return cur().branch }).Style(s.FontSize(11.5), s.SingleLine(true), s.MinWidth(0), s.TextColor(muted))
				})
				ui.Show(func() bool { return cur().changes > 0 }, func() {
					ui.Text(func() string { return strconv.Itoa(cur().changes) }).
						Tooltip(func() string { return locales.In(locales.ActiveLocale()).WtSettingsStatusDirty(cur().changes) }).
						Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.NoShrink(true),
							s.TextColor(theme.ColorOf(pal, func(p theme.Palette) s.Color { return p.Warning })))
				})
				action.DropdownChevron("panel-scope-project-chev", open.Get, 11, muted)
			})
		},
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
				// 菜单开着时分支、改动数或语言变了也要重画，所以把它们一起放进重建键。
				ui.DynamicOn(func() string { return locales.ActiveLocale() + "\x00" + snap.Get().itemsKey() }, func(string) {
					m := locales.In(locales.ActiveLocale())
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:              "panel-scope-project-all",
						Icon:             icons.Layers,
						IconSize:         13,
						IconSlotWidth:    -1,
						Title:            m.PanelScopeAllProjects(),
						TitleWeight:      theme.WeightRegular,
						Selected:         func() bool { return snap.Get().selected == "" },
						ReserveCheckSlot: true,
						OnClick: func() {
							open.Set(false)
							c.selectScopeProject("")
						},
					})
					for i, it := range snap.Peek().items {
						dir := it.dir
						overlay.MenuItem(overlay.MenuItemSpec{
							Key:              "panel-scope-project-" + strconv.Itoa(i),
							Icon:             icons.Folder,
							IconSize:         13,
							IconSlotWidth:    -1,
							Title:            it.name,
							Subtitle:         it.subtitle(m),
							TitleWeight:      theme.WeightRegular,
							Tooltip:          kit.ShortenHomePath(dir),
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
							Title:            m.PanelScopeAddProject(),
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
				})
			},
		})
	})
}
