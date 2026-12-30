// sidebar_row_style_test.go 验证原生卡片与外部标记的优先级、悬停和热停用。
package rail

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/sidebar/rail/sessioncards"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestSidebarRowStyleDecoratorRenderHoverAndHotDisable(t *testing.T) {
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	approvalTip := locales.In("zh-Hans").SidebarStatusApproval()

	var cards sessioncards.Tracker
	cards.OnTurnStarted("s-wait", now.Add(-103*time.Second))
	cards.OnApprovalChanged("s-wait", true, now)
	cards.OnTurnStarted("s-done", now.Add(-147*time.Second))
	cards.OnTurnFinished("s-done", true, now)
	cards.OnTurnStarted("s-run", now)
	mark := func(id, text string) pluginsurface.Surface {
		return pluginsurface.Surface{
			Owner:      "com.vendor.sync",
			Generation: "g1",
			SessionID:  id,
			Revision:   1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotSessionMark,
				ID:            "row:" + id,
				SessionMark: &uischema.SessionMarkSpec{
					Tone:              uischema.ToneInfo,
					PillText:          text,
					PillIcon:          "clock",
					PillTooltip:       "外部同步中",
					PillMono:          true,
					TrailingIcon:      "bell",
					TrailingTooltip:   id + "-bell",
					HideLeadingStatus: true,
					HideUpdatedAt:     true,
				},
			},
		}
	}
	surfState := pluginsurface.NewState(nil)
	marks := []pluginsurface.Surface{
		mark("s-wait", "WAIT"),
		mark("s-run", "RUN"),
		mark("s-done", "PR"),
		mark("s-ext", "SYNC"),
	}
	surfState.SetSurfaces(marks)

	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s-wait", Title: "待审批任务", MessageCount: 1, UpdatedAt: now.Add(-5 * time.Minute).UnixMilli()},
			{ID: "s-done", Title: "已完成任务", MessageCount: 1, UpdatedAt: now.Add(-10 * time.Minute).UnixMilli()},
			{ID: "s-ext", Title: "外部插件装饰会话", MessageCount: 1, UpdatedAt: now.Add(-15 * time.Minute).UnixMilli()},
			{ID: "s-run", Title: "运行中任务", MessageCount: 1, UpdatedAt: now.UnixMilli()},
			{ID: "s-idle", Title: "普通空闲会话", MessageCount: 1, UpdatedAt: now.Add(-20 * time.Minute).UnixMilli()},
		},
		Views:          map[string]*state.SessionView{"s-run": {Id: "s-run", Cancel: func() {}}},
		Prefs:          prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID:      "s-idle",
		SessionList:    sidebarsess.NewSessionListState(),
		PluginSurfaces: surfState,
	}

	h := &Host{Deps: Deps{
		SessionCardDecoration: cards.DecorationFor,
		Sessions: &sidebarsess.Host{Deps: sidebarsess.Deps{
			HasPendingApprovalForSession: func(sid string) bool { return sid == "s-wait" },
			WatchAnyOverlayOpen:          func() bool { return false },
		}},
		IsSessionHighlightedInSidebar: func(sid string) bool { return sid == a.CurrentID },
	}}
	nodes := []sidebarsess.SessionTreeNode{
		{Summary: a.Sessions[0]},
		{Summary: a.Sessions[1]},
		{Summary: a.Sessions[2]},
		{Summary: a.Sessions[3]},
		{Summary: a.Sessions[4]},
	}
	pal := theme.Compute(true, prefs.AccentPresets[0].Color, 0.5)
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(280), s.Height(360), s.Padding(8)).Children(func() {
			buildStaticSessionTreeNodes(a, h, "sess-", "", nodes, false, now)
		})
	}, 320, 400)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 待审批、已完成与外部第三方 session_mark 均正常渲染胶囊及尾部问号图标。
	if !tester.HasText("01:43") || !tester.HasText("02:27") || !tester.HasText("SYNC") {
		t.Fatalf("应渲染 01:43、02:27 与外部 SYNC 胶囊，实际文本=%q", tester.Texts())
	}
	if _, ok := tester.Find(approvalTip); !ok {
		t.Fatalf("待审批行应渲染带语义标签 %q 的尾部问号图标", approvalTip)
	}

	if !tester.HasText("PR") || tester.HasText("WAIT") || tester.HasText("RUN") {
		t.Fatalf("仅完成态应并列展示外部胶囊，实际文本=%q", tester.Texts())
	}
	if _, ok := tester.Find("s-done-bell"); !ok {
		t.Fatal("完成态不能覆盖外部尾标")
	}
	if _, ok := tester.Find(locales.In("zh-Hans").SidebarStatusRunning()); !ok {
		t.Fatal("运行中的原生指示器被外部标记隐藏")
	}

	// 2. 悬停在待审批会话行上时，胶囊自动隐藏让位给原生操作按钮，移开后恢复。
	waitRect, ok := tester.Find("待审批任务")
	if !ok {
		t.Fatal("未找到待审批任务行")
	}
	tester.MoveTo(ui.Point{X: waitRect.X + waitRect.W/2, Y: waitRect.Y + waitRect.H/2})
	tester.Frame()
	if tester.HasText("01:43") {
		t.Fatalf("悬停展示三按钮时应隐藏待审批胶囊避免叠字，实际文本=%q", tester.Texts())
	}
	tester.MoveTo(ui.Point{X: 310, Y: 390})
	tester.Frame()
	if !tester.HasText("01:43") {
		t.Fatalf("移开悬停后应恢复显示待审批胶囊 01:43，实际文本=%q", tester.Texts())
	}

	// 3. 隐藏耗时不影响审批图标、外部胶囊和完成绿框。
	a.Prefs.SetSessionCardsShowTimer(false)
	tester.Frame()
	if tester.HasText("01:43") || tester.HasText("02:27") || !tester.HasText("PR") {
		t.Fatalf("关闭耗时后装饰错误 %q", tester.Texts())
	}
	if _, ok := tester.Find(approvalTip); !ok {
		t.Fatal("关闭耗时不应隐藏审批图标")
	}
	a.Prefs.SetSessionCardsShowTimer(true)
	tester.Frame()
	if !tester.HasText("01:43") || !tester.HasText("02:27") {
		t.Fatal("重新显示耗时应读到原有计时")
	}

	a.Prefs.SetSessionCardsClearDoneOnView(false)
	cards.OnViewed("s-done")
	tester.Frame()
	if !tester.HasText("02:27") || !tester.HasText("PR") {
		t.Fatal("关闭查看后清除时，两枚胶囊应继续并列显示")
	}
	toneOnly := mark("s-done", "")
	toneOnly.Document.SessionMark = &uischema.SessionMarkSpec{Tone: uischema.ToneDanger}
	surfState.SetSurfaces([]pluginsurface.Surface{toneOnly})
	tester.Frame()
	if _, ok := tester.Find(toneOnly.Owner); !ok || !tester.HasText("02:27") {
		t.Fatal("仅设置行色的外部标记应以独立图标与完成卡片共存")
	}
	surfState.SetSurfaces(marks)
	// 实时双向切换「查看后清除完成绿框」：无需再次触发 OnViewed，已查看绿卡立即隐现。
	a.Prefs.SetSessionCardsClearDoneOnView(true)
	tester.Frame()
	if tester.HasText("02:27") || !tester.HasText("PR") || !tester.HasText("01:43") {
		t.Fatalf("开启查看后清除应立即隐藏已查看绿卡 %q", tester.Texts())
	}
	a.Prefs.SetSessionCardsClearDoneOnView(false)
	tester.Frame()
	if !tester.HasText("02:27") || !tester.HasText("PR") {
		t.Fatalf("关闭查看后清除应立即恢复已查看绿卡 %q", tester.Texts())
	}
	a.Prefs.SetSessionCardsClearDoneOnView(true)
	tester.Frame()
	if tester.HasText("02:27") || !tester.HasText("PR") {
		t.Fatalf("再次开启查看后清除应立即隐藏已查看绿卡 %q", tester.Texts())
	}
	// 归档隐藏与取消归档恢复实时生效。
	cards.OnArchived("s-wait", true)
	tester.Frame()
	if tester.HasText("01:43") {
		t.Fatalf("归档待审批会话应隐藏卡片胶囊 %q", tester.Texts())
	}
	cards.OnArchived("s-wait", false)
	tester.Frame()
	if !tester.HasText("01:43") {
		t.Fatalf("取消归档应立即恢复待审批卡片胶囊 %q", tester.Texts())
	}
	cards.OnDisabled()
	tester.Frame()
	if tester.HasText("01:43") || !tester.HasText("SYNC") || !tester.HasText("PR") || tester.HasText("RUN") {
		t.Fatalf("热停用应清除原生卡片并保护运行指示器 %q", tester.Texts())
	}
	surfState.SetSurfaces(nil)
	tester.Frame()
	if tester.HasText("PR") || tester.HasText("SYNC") {
		t.Fatalf("清空 session_mark 快照后不应再渲染插件胶囊，实际文本=%q", tester.Texts())
	}
	assertCleanRailSignals(t, tester)
}
