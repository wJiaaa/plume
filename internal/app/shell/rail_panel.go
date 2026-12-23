// rail_panel.go 让插件独立页借用主对话的右侧面板：页面声明作用域（可切换的项目与相关会话）后，面板切到这个作用域、
// 摆在页面旁边，文件、git 与预览以选中项目的目录为根；离开页面或取消声明时切回当前对话，主对话的面板行为不变。
package shell

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// railPanelState 记录各插件独立页声明的面板作用域（页面 ID → 作用域，Key 已合成），以及当前已生效的作用域键。
type railPanelState struct {
	scopes  map[string]state.PanelScope
	applied string
}

// declareRailPanelScope 记录插件独立页 pageID 显示时右侧面板的作用域；scope.Key 为空表示取消借用。
// 已生效的作用域只是项目或会话变了时就地更新：没手动切过项目就跟着新的默认项目走，并把已开的文件、git 标签换到新目录。
func (a *app) declareRailPanelScope(pageID string, scope state.PanelScope) {
	pageID = strings.TrimSpace(pageID)
	if pageID == "" {
		return
	}
	if key := strings.TrimSpace(scope.Key); key != "" {
		scope.Key = state.PanelScopeKey(pageID, key)
	}
	prev, had := a.railPanel.scopes[pageID]
	if had && sameDeclaredScope(prev, scope) || !had && scope.Key == "" {
		return
	}
	if scope.Key == "" {
		delete(a.railPanel.scopes, pageID)
	} else {
		if a.railPanel.scopes == nil {
			a.railPanel.scopes = map[string]state.PanelScope{}
		}
		a.railPanel.scopes[pageID] = scope
		if scope.Key == a.railPanel.applied && a.RefreshPanelScope(scope) && a.panelCtrl != nil {
			a.panelCtrl.SyncOpenPanelsWorkspace(false)
		}
	}
	a.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
}

// sameDeclaredScope 比较两次声明是否相同；选中目录与手动标记是面板自己的状态，不在声明里。
func sameDeclaredScope(x, y state.PanelScope) bool {
	return x.Key == y.Key && x.Owner == y.Owner && x.Default == y.Default &&
		slices.Equal(x.Projects, y.Projects) && slices.Equal(x.Sessions, y.Sessions)
}

// railPanelFor 返回插件页 pageID 此刻已生效的面板作用域键：页面声明过、且面板已经切过去时才非空。
func (a *app) railPanelFor(pageID string) string {
	if sc, ok := a.railPanel.scopes[pageID]; pageID != "" && ok && sc.Key == a.railPanel.applied {
		return sc.Key
	}
	return ""
}

// watchRailPanelScope 让面板作用域跟着当前插件页声明的作用域走；切换放到下一拍执行，避开在响应式回调里改面板状态。
func (a *app) watchRailPanelScope(layoutMemo *ui.Memo[shellLayoutSnap]) {
	c := ui.Current()
	ui.Watch(func() string {
		a.watchDomains(kit.DomainLayout)
		ls := layoutMemo.Get()
		if ls.inExtensions || ls.railPageID == "" {
			return ""
		}
		return a.railPanel.scopes[ls.railPageID].Key
	}, func(next, _ string) {
		c.Post(func() { a.applyRailPanelScope(next) })
	})
}

// applyRailPanelScope 把面板切到作用域 key（空串即切回当前对话）：先保存旧作用域的标签布局；
// 新作用域每次都从页面给的默认项目开始，所以离开页面再回来会回到默认项目。切完按新目录同步已开的文件、git 标签。
func (a *app) applyRailPanelScope(key string) {
	var next *state.PanelScope
	for _, sc := range a.railPanel.scopes {
		if key != "" && sc.Key == key {
			next = &sc
			break
		}
	}
	if next == nil {
		key = ""
	}
	if a.panelCtrl == nil || key == a.railPanel.applied {
		return
	}
	a.panelCtrl.PersistScope(a.PanelSessionID())
	a.railPanel.applied = key
	a.SetPanelScope(next)
	a.panelCtrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: a.PanelSessionID()})
	a.panelCtrl.SyncOpenPanelsWorkspace(false)
	a.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
}

// followRailPanelToFile 在插件页借用面板时把面板切到包含 path 的项目（记为手动选择），
// 让随后打开的预览、文件树与 git 落在同一个项目里；文件不在作用域的项目里时不动。
func (a *app) followRailPanelToFile(path string) {
	if a.railPanel.applied == "" || a.panelCtrl == nil {
		return
	}
	if dir := a.PanelScopeProjectOf(path); dir != "" && a.SelectPanelScopeProject(dir) {
		a.panelCtrl.SyncOpenPanelsWorkspace(false)
		a.Signals.Notify(kit.DomainPanel)
	}
}

// buildRailPage 渲染插件独立页；页面借用了右侧面板时，在页面右边摆上主对话同一个面板，页面随面板开合让出宽度。
func (a *app) buildRailPage(palRes ui.Reader[theme.Palette], vs *shellViewState, railID string) {
	if a.extUI == nil || !a.extUI.HasRailPage(railID) {
		return
	}
	m := locales.In(ui.Untrack(ui.Current().Locale))
	// 因为内置原生页经 mountNativeView.box.Size() 响应式更新宽高、外置 HTML 页经 Fill/Grow 弹性铺满，
	// 所以不再按 frameInnerW/stageH 重建子树，防止拖窗或开关侧栏时反复重建页面。
	ui.Box().Key("plugin-rail-page-"+railID).Style(
		s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
		s.Background(theme.ColorOf(palRes, func(cur theme.Palette) s.Color { return cur.Shell })),
	).Children(func() { a.extUI.BuildRailPage(m, railID, 0, 0) })
	a.buildRailBorrowedPanel(vs)
}

func (a *app) buildRailBorrowedPanel(vs *shellViewState) {
	ui.Show(func() bool { return vs.layoutMemo.Get().railPanel }, func() {
		panelframe.BuildPanelLive(&a.panels.frame, panelframe.PanelLiveLayout{
			InnerPanelW:    func() float32 { return vs.geomMemo.Get().geom.TargetInnerW },
			PanelProgress:  vs.panelProgress,
			MaxProgress:    vs.maxProgress,
			InCardHeader:   vs.hasHeaderBar,
			Compact:        vs.narrowDrawer,
			ToggleRightPad: func() float32 { return vs.layoutMemo.Get().panelTogglePad },
		})
	})
}

type mainPageKey struct{ mode, railID string }

func (a *app) buildTSXRailStageMemos(pageMemo *ui.Memo[mainPageKey]) (*ui.Memo[string], *ui.Memo[mainPageKey]) {
	activeTSX := ui.NewMemo(func() string {
		pk := pageMemo.Get()
		if pk.mode == "rail" && a.extUI != nil && a.extUI.IsTSXRailPage(pk.railID) {
			return pk.railID
		}
		return ""
	})
	stageMemo := ui.NewMemo(func() mainPageKey {
		pk := pageMemo.Get()
		if pk.mode == "rail" && a.extUI != nil && a.extUI.IsTSXRailPage(pk.railID) {
			return mainPageKey{mode: "tsx-rail"}
		}
		return pk
	})
	return activeTSX, stageMemo
}

// buildTSXRailKeepAliveHost 以 MyGo Element.Hidden 有限保活外部 TSX 独立页：
// 切离时隐藏不销毁以保留草稿、筛选、开关与滚动现场，并由 PageKeepAlive 负责 LRU 上限与离页空闲卸载。
func (a *app) buildTSXRailKeepAliveHost(palRes ui.Reader[theme.Palette], activeTSXPage *ui.Memo[string]) {
	if a.extUI == nil {
		return
	}
	c := ui.Current()
	first := true
	ui.Watch(activeTSXPage.Get, func(next, _ string) {
		if first {
			first = false
			if next != "" && c != nil {
				c.Post(func() { a.extUI.SyncActiveTSXRailPage(next) })
			}
			return
		}
		a.extUI.SyncActiveTSXRailPage(next)
	})
	keptMemo := ui.NewMemoFunc(func() []string {
		return a.extUI.KeptTSXRailPages()
	}, slices.Equal)
	ui.Box().Key("tsx-rail-keepalive-host").Style(
		s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
	).Hidden(func() bool {
		return activeTSXPage.Get() == ""
	}).Children(func() {
		ui.For(keptMemo, func(id string) string { return id }, func(railID string) {
			ui.Box().Key("plugin-rail-page-"+railID).Style(
				s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
				s.Background(theme.ColorOf(palRes, func(cur theme.Palette) s.Color { return cur.Shell })),
			).Hidden(func() bool {
				return activeTSXPage.Get() != railID
			}).Children(func() {
				m := locales.In(ui.Untrack(ui.Current().Locale))
				a.extUI.BuildRailPage(m, railID, 0, 0)
			})
		})
	})
}
