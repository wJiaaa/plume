// plugin_card_stability_test.go 验证无关会话消息广播不得重建对话流中的插件工具卡外壳。
package transcript

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

type countingCardSlots struct {
	builds atomic.Int32
}

func (*countingCardSlots) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return req.ToolName == "task"
}
func (p *countingCardSlots) BuildToolCard(req stateplugins.ToolCardReq) {
	p.builds.Add(1)
	ui.Text("card-" + req.CallID)
}

func TestPluginToolCardsSurviveUnrelatedDomainChatBroadcasts(t *testing.T) {
	plug := &countingCardSlots{}
	a := &state.App{
		CurrentID: "parent-1",
	}
	cp := pane.NewChatPane("main", pane.ModeFull)
	cp.SessionID = "parent-1"
	sv := &state.SessionView{Id: "parent-1"}
	members := []statetranscript.ToolGroupMember{
		{Call: &statetranscript.ToolCallEntry{Id: "tc-1", Name: "task", Summary: "第 1 章"}},
		{Call: &statetranscript.ToolCallEntry{Id: "tc-2", Name: "task", Summary: "第 2 章"}},
		{Call: &statetranscript.ToolCallEntry{Id: "tc-3", Name: "task", Summary: "第 3 章"}},
		{Call: &statetranscript.ToolCallEntry{Id: "tc-4", Name: "task", Summary: "第 4 章"}},
	}

	pal := theme.Compute(false, style.Color{}, 0)
	v := newView(a, &Host{Deps: Deps{
		Cards: &CardsHost{
			MatchToolCard: plug.MatchToolCard,
			BuildToolCard: plug.BuildToolCard,
		},
	},
	})
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		v.buildToolGroupOrPluginCardsLiveFor(
			sv, cp, "grp-1",
			func() []statetranscript.ToolGroupMember { return members },
			func() bool { return false },
			func() float32 { return 720 },
		)
	}, 900, 480)
	tt.Frame()

	initial := plug.builds.Load()
	if initial != 4 {
		t.Fatalf("首帧应恰好构建 4 张插件卡，实际=%d", initial)
	}

	// 模拟后台 4 个子代理触发 200 次无关会话消息广播：本组 members 零变化，插件卡外壳重建次数必须为 0。
	for i := 0; i < 200; i++ {
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Frame()
	}
	if after := plug.builds.Load(); after != initial {
		t.Fatalf("无关会话消息广播绝不可销毁重建插件工具卡：builds=%d -> %d", initial, after)
	}

	// 当本组某成员确实完成终态跃迁（Done=true）时，签名应变化并及时刷新。
	members[0].Call.Done = true
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	if plug.builds.Load() <= initial {
		t.Fatalf("组内成员状态跃迁后插件卡片组应及时刷新：builds=%d", plug.builds.Load())
	}
}

func TestPluginToolCardsSurviveContinuousWidthResize(t *testing.T) {
	plug := &countingCardSlots{}
	a := &state.App{CurrentID: "parent-resize"}
	cp := pane.NewChatPane("main", pane.ModeFull)
	cp.SessionID = "parent-resize"
	sv := &state.SessionView{Id: "parent-resize"}
	members := []statetranscript.ToolGroupMember{
		{Call: &statetranscript.ToolCallEntry{Id: "tc-img-1", Name: "task", Done: true}},
	}

	widthSig := ui.NewSignal[float32](720)
	pal := theme.Compute(false, style.Color{}, 0)
	v := newView(a, &Host{Deps: Deps{
		Cards: &CardsHost{
			MatchToolCard: plug.MatchToolCard,
			BuildToolCard: plug.BuildToolCard,
		},
	},
	})
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		v.buildToolGroupOrPluginCardsLiveFor(
			sv, cp, "grp-resize",
			func() []statetranscript.ToolGroupMember { return members },
			func() bool { return false },
			widthSig.Get,
		)
	}, 900, 480)
	t.Cleanup(tt.Close)
	tt.Frame()

	initial := plug.builds.Load()
	if initial != 1 {
		t.Fatalf("首帧应恰好构建 1 张插件卡，实际=%d", initial)
	}

	// 模拟拖拽窗口/分割线时列宽连续逐像素变动：插件工具卡外壳绝不可卸载重建。
	for w := float32(718); w >= 320; w -= 10 {
		widthSig.Set(w)
		cp.SetStageW(w)
		a.BumpPanelGeom()
		tt.Frame()
	}
	for w := float32(330); w <= 760; w += 15 {
		widthSig.Set(w)
		cp.SetStageW(w)
		a.BumpPanelGeom()
		tt.Frame()
	}
	if after := plug.builds.Load(); after != initial {
		t.Fatalf("拖拽缩放宽度绝不可重建插件工具卡外壳：builds=%d -> %d", initial, after)
	}
	assertCleanReactive(t, tt)
}

func TestMixedPluginCardAndToolGroupVerticalSpacing(t *testing.T) {
	plug := &countingCardSlots{}
	a := &state.App{CurrentID: "parent-gap"}
	cp := pane.NewChatPane("main", pane.ModeFull)
	cp.SessionID = "parent-gap"
	sv := &state.SessionView{Id: "parent-gap"}
	members := []statetranscript.ToolGroupMember{
		{Call: &statetranscript.ToolCallEntry{Id: "tc-p1", Name: "task", Done: true}},
		{Call: &statetranscript.ToolCallEntry{Id: "tc-p2", Name: "task", Done: true}},
		{Call: &statetranscript.ToolCallEntry{Id: "tc-r1", Name: "read", Done: true, Summary: "a.go"}},
		{Call: &statetranscript.ToolCallEntry{Id: "tc-p3", Name: "task", Done: true}},
	}

	pal := theme.Compute(false, style.Color{}, 0)
	v := newView(a, &Host{Deps: Deps{
		Cards: &CardsHost{
			MatchToolCard: plug.MatchToolCard,
			BuildToolCard: plug.BuildToolCard,
		},
	},
	})
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		v.buildToolGroupOrPluginCardsLiveFor(
			sv, cp, "grp-gap",
			func() []statetranscript.ToolGroupMember { return members },
			func() bool { return false },
			func() float32 { return 720 },
		)
	}, 900, 480)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	p1, ok1 := tt.Find("card-tc-p1")
	p2, ok2 := tt.Find("card-tc-p2")
	p3, ok3 := tt.Find("card-tc-p3")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("应渲染全部 3 张插件卡：ok=(%v,%v,%v) texts=%q", ok1, ok2, ok3, tt.Texts())
	}
	// 连续同类单行插件卡保持紧凑（约 3px），不撑散协作列表。
	siblingGap := p2.Y - (p1.Y + p1.H)
	if siblingGap < 2 || siblingGap > 5 {
		t.Fatalf("连续同类插件卡间距应保持紧凑（约 3px），实际=%.1f p1=%+v p2=%+v", siblingGap, p1, p2)
	}
	// 插件卡 -> 普通工具胶囊 -> 插件卡之间两端均应保留 10px 块级间距（跨段总距离大于 工具行高 + 20px）。
	crossSpan := p3.Y - (p2.Y + p2.H)
	if crossSpan < 36 {
		t.Fatalf("插件卡与普通工具胶囊切换间距不足：crossSpan=%.1f p2=%+v p3=%+v texts=%q", crossSpan, p2, p3, tt.Texts())
	}
	assertCleanReactive(t, tt)
}
