// rail_panel.go 让插件独立页借用主对话的右侧面板：页面声明面板跟随哪个会话后，面板作用域切到那个会话、摆在页面旁边，
// 文件、git、终端都以那个会话的目录为根；离开页面或取消声明时切回当前对话，主对话的面板行为不变。
package shell

import (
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

// railPanelState 记录各插件独立页声明的面板会话（页面 ID → 会话 ID），以及当前已生效的那个会话。
type railPanelState struct {
	sessions map[string]string
	applied  string
}

// declareRailPanelSession 记录插件独立页 pageID 显示时右侧面板跟随的会话；sessionID 为空表示取消借用。
func (a *app) declareRailPanelSession(pageID, sessionID string) {
	pageID, sessionID = strings.TrimSpace(pageID), strings.TrimSpace(sessionID)
	if pageID == "" || a.railPanel.sessions[pageID] == sessionID {
		return
	}
	if sessionID == "" {
		delete(a.railPanel.sessions, pageID)
	} else {
		if a.railPanel.sessions == nil {
			a.railPanel.sessions = map[string]string{}
		}
		a.railPanel.sessions[pageID] = sessionID
	}
	a.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
}

// railPanelFor 返回插件页 pageID 此刻已生效的面板会话：页面声明过、且面板作用域已经切过去时才非空。
func (a *app) railPanelFor(pageID string) string {
	if sid := a.railPanel.sessions[pageID]; pageID != "" && sid != "" && sid == a.railPanel.applied {
		return sid
	}
	return ""
}

// watchRailPanelScope 让面板作用域跟着当前插件页声明的会话走；切换放到下一拍执行，避开在响应式回调里改面板状态。
func (a *app) watchRailPanelScope(layoutMemo *ui.Memo[shellLayoutSnap]) {
	c := ui.Current()
	ui.Watch(func() string {
		a.watchDomains(kit.DomainLayout)
		ls := layoutMemo.Get()
		if ls.inExtensions || ls.railPageID == "" {
			return ""
		}
		return a.railPanel.sessions[ls.railPageID]
	}, func(next, _ string) {
		c.Post(func() { a.applyRailPanelSession(next) })
	})
}

// applyRailPanelSession 把面板作用域切到 sid（空串即切回当前对话），先保存旧作用域的标签布局，切完按新会话目录同步已开的文件、git 标签。
func (a *app) applyRailPanelSession(sid string) {
	if a.panelCtrl == nil || sid == a.railPanel.applied {
		return
	}
	a.panelCtrl.PersistScope(a.PanelSessionID())
	a.railPanel.applied = sid
	a.SetPanelSessionOverride(sid)
	a.panelCtrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: a.PanelSessionID()})
	a.panelCtrl.SyncOpenPanelsWorkspace(false)
	a.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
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
	ui.Show(func() bool { return vs.layoutMemo.Get().railPanel }, func() {
		panelframe.BuildPanelLive(&a.App, &a.panels.frame, panelframe.PanelLiveLayout{
			InnerPanelW:   func() float32 { return vs.geomMemo.Get().geom.TargetInnerW },
			PanelProgress: vs.panelProgress, MaxProgress: vs.maxProgress,
			InCardHeader: vs.hasHeaderBar, Compact: vs.narrowDrawer,
			ToggleRightPad: func() float32 { return vs.layoutMemo.Get().panelTogglePad },
		})
	})
}
