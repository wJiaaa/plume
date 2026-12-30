// interaction_reactive_test.go 验证会话悬停卡原地淡出、会话行实时拖拽零覆盖层风暴与重命名弹窗响应式状态。
package sessions

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestHoverCardSameNodeFadeOutAndPreScrolledMountNoDismiss(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s1", Title: "会话一", MessageCount: 2, CreatedAt: now - 5000, UpdatedAt: now - 1000},
		},
		SessionList: NewSessionListState(),
	}
	h := &Host{WatchAnyOverlayOpen: func() bool { return false }}
	// 挂载前侧栏已发生滚动：首次挂载同步 LastScrollY 不得误判滚动位移而关闭悬停卡。
	h.ScrollState().Main().ScrollTo(0, 180)
	a.SessionList.HoverCard.ShownKind = statenav.HoverCardSession
	a.SessionList.HoverCard.ShownID = "s1"
	a.SessionList.HoverCard.ShownRect = ui.Rect{X: 10, Y: 40, W: 220, H: 32}
	a.SidebarSignals().ApplyHoverCard(
		a.SessionList.HoverCard.ShownKind,
		a.SessionList.HoverCard.ShownID,
		a.SessionList.HoverCard.ShownRect,
	)

	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = false

	tester := ui.NewTester(func() {
		ui.ButtonBase().Key("hover-trigger-leave").Style(s.Width(100), s.Height(28)).Label("离开悬停行").OnClick(func() {
			LeaveSidebarHoverCard(a, h, statenav.HoverCardSession, "s1")
		})
		BuildSidebarHoverCard(a, h, 40)
	}, 640, 480)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	if !tester.HasText("会话一") {
		t.Fatalf("已滚动侧栏挂载悬停卡时不得误关，texts=%v", tester.Texts())
	}

	// 离开悬停行（在窗口事件上下文内触发）：同一卡片节点应保持挂载以播放 160ms 淡出（LeavingSig=true），计时结束后再卸载。
	if err := tester.Click("离开悬停行"); err != nil {
		t.Fatalf("触发离开悬停行失败：%v", err)
	}
	tester.Frame()
	if !a.SessionList.HoverCard.Leaving || a.SessionList.HoverCard.LeavingSig == nil || !a.SessionList.HoverCard.LeavingSig.Peek() {
		t.Fatalf("离开悬停卡后应置位 LeavingSig 驱动淡出：leaving=%v sig=%v", a.SessionList.HoverCard.Leaving, a.SessionList.HoverCard.LeavingSig)
	}
	if !tester.HasText("会话一") {
		t.Fatalf("淡出期间原悬停卡节点必须保活不得瞬间卸载，texts=%v", tester.Texts())
	}

	tester.Advance(HoverCardLeaveDuration + 30*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownKind != statenav.HoverCardNone || tester.HasText("会话一") {
		t.Fatalf("淡出计时结束后悬停卡应卸载：kind=%v texts=%v", a.SessionList.HoverCard.ShownKind, tester.Texts())
	}
	assertCleanSessionSignals(t, tester)
}

func TestSessionDragUsesLiveBoundsAndDragYWithoutOverlayStorm(t *testing.T) {
	a := &state.App{
		SessionList: NewSessionListState(),
	}
	h := &Host{}
	// 故意保持 SessRects 为空，验证落点完全依托挂载期登记的 SessEls.Bounds()。
	h.ViewState().SetSessionFallbackRects(nil)

	type dragSignalSnap struct {
		drag     uint64
		menus    uint64
		projects uint64
		groups   uint64
		sessions uint64
	}
	var reorders [][2]int
	sb := a.SidebarSignals()
	signalNotifies := 0

	tester := ui.NewTester(func() {
		firstSig := true
		ui.Watch(func() dragSignalSnap {
			return dragSignalSnap{
				drag:     sb.WatchDrag(),
				menus:    sb.WatchMenus(),
				projects: sb.WatchProjects(),
				groups:   sb.WatchGroups(),
				sessions: sb.WatchSessions(),
			}
		}, func(_, _ dragSignalSnap) {
			if firstSig {
				firstSig = false
				return
			}
			signalNotifies++
		})
		ui.Column().Style(s.Width(220), s.Gap(4)).Children(func() {
			for i, item := range []struct{ id, title string }{{"s1", "会话一"}, {"s2", "会话二"}} {
				idx, id, title := i, item.id, item.title
				var row ui.Element
				row = ui.ButtonBase().Key("sess-drag-"+id).Style(s.Width(220), s.Height(32)).Label(title)
				BindSessionRowDrag(a, h, row, SessionRowDragSpec{
					ProjectID: "proj-1",
					SessionID: id,
					Title:     title,
					Index:     idx,
					RootIDs:   []string{"s1", "s2"},
					Shell:     func() ui.Element { return row },
					OnReorder: func(_ string, _ []string, from, to int) {
						reorders = append(reorders, [2]int{from, to})
					},
				})
			}
		})
	}, 260, 140)
	tester.Frame()

	el1, _ := h.ViewState().SessionEl("proj-1:s1")
	el2, _ := h.ViewState().SessionEl("proj-1:s2")
	if !el1.Valid() || !el2.Valid() {
		t.Fatalf("会话行挂载期应注册有效 SessEls：s1=%v s2=%v", el1.Valid(), el2.Valid())
	}
	if h.ViewState().SessionFallbackRectCount() != 0 {
		t.Fatalf("不得再写入 SessRects 缓存：count=%d", h.ViewState().SessionFallbackRectCount())
	}

	// 按下 row1 并跨过拖拽阈值启动拖拽（启动时必须触发真实侧栏拖拽信号）。
	tester.Press(ui.Point{X: 110, Y: 16}, 0)
	tester.MoveTo(ui.Point{X: 110, Y: 22})
	tester.Frame()
	if !a.SessionList.SessDrag.Started || a.SessionList.SessDrag.DragY == nil {
		t.Fatalf("越过拖拽阈值应启动拖拽并初始化 DragY：%+v", a.SessionList.SessDrag)
	}
	if signalNotifies == 0 {
		t.Fatal("启动拖拽必须触发真实侧栏信号通知（禁止永零假绿）")
	}
	notifiesAfterStart := signalNotifies

	// 连续逐像素移动：DragY 必须实时跟随，且侧栏/浮层信号零新增广播。
	for _, y := range []float32{24, 26, 28, 30} {
		tester.MoveTo(ui.Point{X: 110, Y: y})
		tester.Frame()
		if got := a.SessionList.SessDrag.DragY.Peek(); got != y {
			t.Fatalf("DragY 未跟手更新：want=%.1f got=%.1f", y, got)
		}
	}
	if signalNotifies != notifiesAfterStart {
		t.Fatalf("拖动像素期间不得每像素广播侧栏/浮层信号：before=%d after=%d", notifiesAfterStart, signalNotifies)
	}

	// 继续拖过第二行中线并松手，依赖 SessEls.Bounds() 完成重排。
	tester.MoveTo(ui.Point{X: 110, Y: 60})
	tester.Frame()
	tester.Release(ui.Point{X: 110, Y: 60})
	tester.Frame()
	if len(reorders) != 1 || reorders[0] != [2]int{0, 1} {
		t.Fatalf("基于 SessEls.Bounds() 拖拽重排失败：reorders=%v", reorders)
	}
	if a.SessionList.SessDrag.Active || a.SessionList.SessDrag.Started {
		t.Fatalf("松手后 SessDrag 应彻底清零：%+v", a.SessionList.SessDrag)
	}
	assertCleanSessionSignals(t, tester)
}

func TestRenameDialogReactiveSavingAndErrText(t *testing.T) {
	st := &statenav.SessionRenameState{SessionID: "s1", Draft: "旧标题"}
	a := &state.App{
		SessionList: NewSessionListState(),
	}
	a.SessionList.Rename = st
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		BuildSessionRenameDialog(a)
	}, 640, 480)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	fieldLabel := locales.In("zh-Hans").SessionRenameFieldLabel()
	saveLabel := locales.In("zh-Hans").CommonSave()
	accIn, ok := tester.AccessByRole(ui.RoleTextField, fieldLabel)
	if !ok || accIn.Disabled {
		t.Fatalf("初始态重命名输入框应可用：ok=%v disabled=%v", ok, accIn.Disabled)
	}

	// Saving=true 时输入框与保存按钮必须响应式进入禁用态。
	st.Saving = true
	a.SidebarSignals().BumpMenus()
	tester.Frame()
	accIn, _ = tester.AccessByRole(ui.RoleTextField, fieldLabel)
	accSave, okSave := tester.AccessByRole(ui.RoleButton, saveLabel)
	if !accIn.Disabled || !okSave || !accSave.Disabled {
		t.Fatalf("Saving=true 时输入框与保存按钮应即时禁用：inDisabled=%v saveOK=%v saveDisabled=%v", accIn.Disabled, okSave, accSave.Disabled)
	}

	// 恢复可用并写入 ErrText：错误文案即时显示、输入框恢复可编辑。
	st.Saving = false
	st.ErrText = "标题不可重复"
	a.SidebarSignals().BumpMenus()
	tester.Frame()
	accIn, _ = tester.AccessByRole(ui.RoleTextField, fieldLabel)
	if accIn.Disabled || !tester.HasText("标题不可重复") {
		t.Fatalf("ErrText 更新后应恢复编辑并展示错误信息：disabled=%v texts=%v", accIn.Disabled, tester.Texts())
	}
	assertCleanSessionSignals(t, tester)
}
