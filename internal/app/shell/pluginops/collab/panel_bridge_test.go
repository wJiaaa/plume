package collab

import (
	"slices"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/ui/engines/pluginsurface"
)

// TestPanelScopeKeepsDeclaredSessionsAndChecksOwnershipAtUse 确认插件声明面板作用域时会话照单全收并记下插件，
// 用的时候才按会话列表只认插件自己的：刚开、还没进列表的会话进了列表就出现，不用等页面重新声明。
func TestPanelScopeKeepsDeclaredSessionsAndChecksOwnershipAtUse(t *testing.T) {
	a, _, _ := newCollabTestState(t, newCollabTestStore(t))
	a.ReplaceSessionList([]session.Summary{{ID: "gs-fox", Owner: "plume.bots"}, {ID: "user-chat"}})
	var declared []state.PanelScope
	h := New(Deps{App: a, Panels: PanelBridge{DeclarePageScope: func(_ string, sc state.PanelScope) { declared = append(declared, sc) }}})
	t.Cleanup(h.Close)
	kit := h.NativeHost(pluginsurface.View{PluginID: "plume.bots", SurfaceID: "bots"})
	if kit.PanelScope == nil {
		t.Fatal("插件页应能声明面板作用域")
	}
	kit.PanelScope(pluginsurface.PanelScope{Key: "g1", Sessions: []pluginsurface.PanelScopeSession{
		{ID: "gs-fox", Label: "小狐", Member: "小狐"},
		{ID: "ps-cat", Label: "小猫 · Plume", Member: "小猫", Dir: "/work/plume"},
		{ID: "user-chat", Label: "冒充", Member: "冒充"},
	}})
	if len(declared) != 1 {
		t.Fatalf("应声明一次作用域：got %d", len(declared))
	}
	sc := declared[0]
	if sc.Owner != "plume.bots" || len(sc.Sessions) != 3 || sc.Sessions[1] != (state.PanelScopeSession{ID: "ps-cat", Label: "小猫 · Plume", Member: "小猫", Dir: "/work/plume"}) {
		t.Fatalf("声明时应记下插件并保留全部会话（含还没进列表的）：%+v", sc)
	}

	a.SetPanelScope(&sc)
	owned := func() []string {
		var ids []string
		for _, s := range a.PanelScopeSessions() {
			ids = append(ids, s.ID)
		}
		return ids
	}
	if got := owned(); !slices.Equal(got, []string{"gs-fox"}) {
		t.Fatalf("用的时候只认插件自己、已进会话列表的会话：got %v", got)
	}
	a.InsertSessionSummary(session.Summary{ID: "ps-cat", Owner: "plume.bots"}, 0)
	if got := owned(); !slices.Equal(got, []string{"gs-fox", "ps-cat"}) {
		t.Fatalf("会话进了列表后不用重新声明就应算进来：got %v", got)
	}
}
