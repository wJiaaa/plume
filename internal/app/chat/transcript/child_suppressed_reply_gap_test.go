// child_suppressed_reply_gap_test.go 验证子会话末条回复被 FilterReplyText 去重抑制后，
// 不得在工具胶囊与回报卡片之间留下空分块行或空页脚撑出的大块空白，且需保留尾槽、兼容流式切抑制态与非抑制对照。
package transcript

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func buildLongMarkdownReport(sections int) string {
	var b strings.Builder
	b.WriteString("8 个子包、87 个手写生产文件、共 31632 行，无任何违规跨域导入。\n\n")
	for i := 1; i <= sections; i++ {
		fmt.Fprintf(&b, "### %d. 子包规模与边界核查\n\n", i)
		fmt.Fprintf(&b, "第 %d 节用于构造超过 ReplyChunkMinBytes 与 ReplyChunkMinBlocks 阈值的长篇结构化汇报内容，确保走入 PreparedDocument 多块虚拟化分支。\n\n", i)
		fmt.Fprintf(&b, "- 生产文件统计：包 %d 保持在硬红线之内，所有导入边界均符合单向分层要求。\n- 关键回归检查：确认被 FilterReplyText 抑制后不会残留空 ChunkTopGap 占位。\n\n", i)
	}
	return b.String()
}

func TestChildSuppressedLongReplyNoBlankGapAndToolToggleRestores(t *testing.T) {
	longReport := buildLongMarkdownReport(14)
	if len(longReport) < statetranscript.ReplyChunkMinBytes {
		t.Fatalf("前置：构造的长报告长度=%d，应 >= ReplyChunkMinBytes(%d)", len(longReport), statetranscript.ReplyChunkMinBytes)
	}

	makeChildMessages := func() []*statetranscript.ChatMessage {
		return []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Origin: "parent", Text: "请梳理 chat 域结构与红线余量", Done: true},
			{
				Id: 2, Seq: 1, Mine: false, Text: "现在我会为每个包统计数据，并列出所有文件。", Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "c1", Name: "bash", Done: true, Input: json.RawMessage(`{"command":"ls -la","description":"按目录统计文件数"}`), Result: "ok"},
					{Id: "c2", Name: "bash", Done: true, Input: json.RawMessage(`{"command":"wc -l","description":"按包统计生产代码行数"}`), Result: "ok"},
					{Id: "c3", Name: "bash", Done: true, Input: json.RawMessage(`{"command":"go list ./...","description":"检查违规跨边界导入"}`), Result: "ok"},
				},
			},
			{Id: 3, Seq: 2, Mine: false, Text: longReport, Done: true},
		}
	}

	// 场景 1 & 2：长报告走拆块并被 FilterReplyText 去重抑制后，工具胶囊与回报卡片之间不得出现空块黑洞，
	// 且点击展开工具组与再次收起后，卡片应精确回到紧贴位置。
	sv := &state.SessionView{Id: "child-long", Messages: makeChildMessages()}
	if doc := sv.Messages[2].SettledReplyDoc(); doc == nil || doc.ChunkCount() < 8 {
		t.Fatalf("前置：长报告应触发多块切分（>=8 块），got doc=%v", doc)
	}

	a := &state.App{
		CurrentID: "child-long",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Views:     map[string]*state.SessionView{"child-long": sv},
	}
	a.Prefs.SetReduceMotion("on")

	childPane := pane.NewChatPane("sub-long-pane", pane.ModeChild)
	childPane.SessionID = "child-long"
	var reportCardEl ui.Element
	childPane.Child = pane.ChildHooks{
		RenderFirstUserMsg: func(msgText string, _ int, _ float32) bool {
			ui.Text("任务简报：" + msgText).Style(s.FontSize(13))
			return true
		},
		RenderTurnFooter: func(_ float32) {
			ui.Column().Key("test-report-wrap").Style(s.Width(s.Fill), s.Padding(12, 0, 4, 0)).Children(func() {
				reportCardEl = ui.Column().Key("test-report-card").Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
					ui.Text("回报给主 Agent").Style(s.FontSize(12))
					ui.Text("汇总完成：无违规跨域导入。").Style(s.FontSize(13))
				})
			})
		},
		FilterReplyText: func(_ int, isLastReply bool, text string) string {
			if isLastReply && strings.TrimSpace(text) == strings.TrimSpace(longReport) {
				return ""
			}
			return text
		},
	}

	p := theme.Compute(true, s.Hex("#3b82f6"), 0)
	tt := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, nil, childPane)
	}, 760, 720)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	pillRect, ok := tt.Find("运行 3 个命令")
	if !ok {
		t.Fatalf("应渲染工具组胶囊「运行 3 个命令」，画面=%q", tt.Texts())
	}
	cardRect := reportCardEl.Bounds()
	if cardRect.H <= 0 {
		t.Fatalf("回报卡片应真实渲染并具备高度，got rect=%+v", cardRect)
	}
	gapCollapsed := cardRect.Y - (pillRect.Y + pillRect.H)
	if gapCollapsed < 4 || gapCollapsed > 28 {
		t.Fatalf("工具胶囊与回报卡片之间出现异常空洞：gap=%.1f DIP（pillBottom=%.1f, cardTop=%.1f），期望 4..28 DIP", gapCollapsed, pillRect.Y+pillRect.H, cardRect.Y)
	}

	// 展开工具组：回报卡片应被真实下推。
	tt.ClickAt(pillRect.Center())
	tt.Frame()
	tt.Frame()
	if !tt.HasText("按目录统计文件数") {
		t.Fatalf("点击工具组胶囊后应展开明细行，画面=%q", tt.Texts())
	}
	expandedCardRect := reportCardEl.Bounds()
	if expandedCardRect.Y <= cardRect.Y+60 {
		t.Fatalf("展开 3 条工具明细后回报卡片应明显下移：beforeY=%.1f, expandedY=%.1f", cardRect.Y, expandedCardRect.Y)
	}

	// 再次收起工具组：回报卡片应准确回到原始紧贴位置。
	pillRect2, ok := tt.Find("运行 3 个命令")
	if !ok {
		t.Fatalf("展开后仍应能定位工具组胶囊，画面=%q", tt.Texts())
	}
	tt.ClickAt(pillRect2.Center())
	tt.Frame()
	tt.Frame()
	restoredCardRect := reportCardEl.Bounds()
	if math.Abs(float64(restoredCardRect.Y-cardRect.Y)) > 2 {
		t.Fatalf("收起工具组后回报卡片未回到原紧贴位置：initY=%.1f, restoredY=%.1f", cardRect.Y, restoredCardRect.Y)
	}
	assertCleanReactive(t, tt)

	// 场景 6（配对阳性对照 & 缓存隔离）：同一 SessionView 在无 FilterReplyText 时应完整渲染长报告拆块，不受子会话过滤污染。
	plainPane := pane.NewChatPane("plain-long-pane", pane.ModeChild)
	plainPane.SessionID = "child-long"
	ttPlain := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, nil, plainPane)
	}, 760, 720)
	ttPlain.SetLocale("zh-Hans")
	ttPlain.Frame()
	ttPlain.Frame()
	if !ttPlain.HasText("8 个子包、87 个手写生产文件") {
		t.Fatalf("未设置 FilterReplyText 的窗格应正常显示完整长报告，不应受缓存污染，画面=%q", ttPlain.Texts())
	}
	assertCleanReactive(t, ttPlain)
}

func TestChildSuppressedShortReplyAndFooterLeaveZeroGhostRows(t *testing.T) {
	sv := &state.SessionView{
		Id: "child-short",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Origin: "parent", Text: "短任务", Done: true},
			{
				Id: 2, Seq: 1, Mine: false, Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "c1", Name: "bash", Done: true, Input: json.RawMessage(`{"command":"pwd","description":"检查当前目录"}`), Result: "/tmp"},
				},
			},
			// 工具组之后紧接一条会被 FilterReplyText 抑制的短回复，并在后面附带纯工具消息以触发独立 ItemFooter。
			{Id: 3, Seq: 2, Mine: false, Text: "已核查完毕，结论见报告。", Done: true},
			{
				Id: 4, Seq: 3, Mine: false, Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "c2", Name: "bash", Done: true, Input: json.RawMessage(`{"command":"ls","description":"核对输出列表"}`), Result: "ok"},
				},
			},
		},
	}

	a := &state.App{
		CurrentID: "child-short",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Views:     map[string]*state.SessionView{"child-short": sv},
	}
	a.Prefs.SetReduceMotion("on")

	childPane := pane.NewChatPane("sub-short-pane", pane.ModeChild)
	childPane.SessionID = "child-short"
	var reportCardEl ui.Element
	childPane.Child = pane.ChildHooks{
		RenderFirstUserMsg: func(msgText string, _ int, _ float32) bool {
			ui.Text("任务：" + msgText).Style(s.FontSize(13))
			return true
		},
		RenderTurnFooter: func(_ float32) {
			ui.Column().Key("short-report-wrap").Style(s.Width(s.Fill), s.Padding(12, 0, 4, 0)).Children(func() {
				reportCardEl = ui.Column().Key("short-report-card").Style(s.Width(s.Fill), s.Padding(8, 12)).Children(func() {
					ui.Text("回报给主 Agent").Style(s.FontSize(12))
				})
			})
		},
		FilterReplyText: func(msgID int, _ bool, text string) string {
			if msgID == 3 {
				return ""
			}
			return text
		},
	}

	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, nil, childPane)
	}, 720, 520)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	pillRect, ok := tt.Find("核对输出列表")
	if !ok {
		t.Fatalf("应渲染末尾工具胶囊「核对输出列表」，画面=%q", tt.Texts())
	}
	cardRect := reportCardEl.Bounds()
	gap := cardRect.Y - (pillRect.Y + pillRect.H)
	if gap < 10 || gap > 14 {
		t.Fatalf("独立 ItemFooter 被抑制后不应残留 6 DIP 空行：gap=%.1f DIP，期望紧贴 10..14 DIP（仅回报卡自身 12 DIP 顶距）", gap)
	}
	pill1Rect, ok := tt.Find("检查当前目录")
	if !ok {
		t.Fatalf("应渲染首个工具胶囊「检查当前目录」，画面=%q", tt.Texts())
	}
	betweenToolsGap := pillRect.Y - (pill1Rect.Y + pill1Rect.H)
	if betweenToolsGap < 8 || betweenToolsGap > 14 {
		t.Fatalf("两段工具组之间的被抑制短回复不应残留 12 DIP 空行：gap=%.1f DIP，期望 8..14 DIP", betweenToolsGap)
	}
	if tt.HasText("已核查完毕") {
		t.Fatalf("被抑制的短回复不应继续渲染在画面中，画面=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestChildSuppressedReplyPreservesEmbeddedTail(t *testing.T) {
	// 场景 4：被抑制的末条回复带有 LastStop 嵌入尾槽（HasTail=true）时，剔除该回复不得丢失停机尾行。
	svStop := &state.SessionView{
		Id:       "child-stop-tail",
		LastStop: &session.TurnStop{Reason: "aborted", Error: "任务被手动中止"},
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Origin: "parent", Text: "执行巡检", Done: true},
			{
				Id: 2, Seq: 1, Mine: false, Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "c1", Name: "bash", Done: true, Input: json.RawMessage(`{"command":"ls","description":"列出目录"}`), Result: "ok"},
				},
			},
			{Id: 3, Seq: 2, Mine: false, Text: "部分结论已写入报告", Done: true, Stopped: true},
		},
	}
	aStop := &state.App{
		CurrentID: "child-stop-tail",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Views:     map[string]*state.SessionView{"child-stop-tail": svStop},
	}
	aStop.Prefs.SetReduceMotion("on")
	paneStop := pane.NewChatPane("sub-stop-pane", pane.ModeChild)
	paneStop.SessionID = "child-stop-tail"
	paneStop.Child = pane.ChildHooks{
		RenderTurnFooter: func(_ float32) {
			ui.Text("未完成的回报").Style(s.FontSize(12))
		},
		FilterReplyText: func(_ int, isLastReply bool, text string) string {
			if isLastReply && text == "部分结论已写入报告" {
				return ""
			}
			return text
		},
	}
	vStop := newView(aStop, &Host{})
	vpStop := aStop.TranscriptViewportFor(paneStop, svStop)
	snap := vStop.computeTranscriptSnapWithCache(svStop, paneStop, vpStop, &ui.ScrollState{}, "child-stop-tail", svStop.UiKey(), true, time.Now(), 0, nil, viewport.TurnAnchorInputs{})
	hasReply3, cardIdx, tailIdx := false, -1, -1
	for i, it := range snap.items {
		if it.Kind == statetranscript.ItemReply && it.Msg != nil && it.Msg.Id == 3 {
			hasReply3 = true
		}
		if it.Kind == statetranscript.ItemConversationCard {
			cardIdx = i
		}
		if it.Kind == statetranscript.ItemTail || it.HasTail {
			tailIdx = i
		}
	}
	if hasReply3 {
		t.Fatalf("被抑制的末条回复应从 snap.items 中剔除，items=%+v", snap.items)
	}
	if cardIdx < 0 || tailIdx < 0 || cardIdx >= tailIdx {
		t.Fatalf("剔除被抑制回复后必须保留回报卡且停机尾槽排在回报卡之后：cardIdx=%d, tailIdx=%d, items=%+v", cardIdx, tailIdx, snap.items)
	}
}

func TestChildSuppressedStreamTransitionClearsReplyText(t *testing.T) {
	streamMsg := &statetranscript.ChatMessage{
		Id: 10, Seq: 1, Mine: false, Text: "流式阶段输出的正文结论", Done: false,
	}
	svStream := &state.SessionView{
		Id: "child-stream",
		Messages: []*statetranscript.ChatMessage{
			{Id: 9, Seq: 0, Mine: true, Origin: "parent", Text: "实时分析", Done: true},
			streamMsg,
		},
	}
	aStream := &state.App{
		CurrentID: "child-stream",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Views:     map[string]*state.SessionView{"child-stream": svStream},
	}
	aStream.Prefs.SetReduceMotion("off")
	suppressNow := false
	suppressSig := ui.NewSignal(false)
	paneStream := pane.NewChatPane("sub-stream-pane", pane.ModeChild)
	paneStream.SessionID = "child-stream"
	paneStream.Child = pane.ChildHooks{
		RenderTurnFooter: func(_ float32) {
			ui.Show(suppressSig.Get, func() {
				ui.Text("回报卡片：最终报告已就绪").Style(s.FontSize(13))
			})
		},
		FilterReplyText: func(_ int, isLastReply bool, text string) string {
			if suppressNow && isLastReply {
				return ""
			}
			return text
		},
	}
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(aStream, nil, paneStream)
	}, 720, 480)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("流式阶段输出的正文结论") {
		t.Fatalf("流式未完成时应正常显示正文，画面=%q", tt.Texts())
	}

	// 模拟子智能体完成并生成汇报卡片：同时标记 Done 与激活 FilterReplyText 抑制。
	streamMsg.Done = true
	streamMsg.SyncStream(false)
	suppressNow = true
	suppressSig.Set(true)
	aStream.ViewSignal("child-stream", aStream.Views["child-stream"]).BumpMessages()
	aStream.PluginsSignals().BumpUIMount()
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if tt.HasText("流式阶段输出的正文结论") {
		t.Fatalf("流式完成转抑制态后，旧正文不应继续残留重复显示，画面=%q", tt.Texts())
	}
	if !tt.HasText("回报卡片：最终报告已就绪") {
		t.Fatalf("完成后应正常显示回报卡片，画面=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)

	// 直接测试 buildReplySegmentFor 流式分支本身（不经 computeTranscriptSnap 卸载整行）：
	// 激活抑制后同样必须卸载 buildGrowingReply、零残留文本且零响应式异常。
	directMsg := &statetranscript.ChatMessage{Id: 20, Seq: 1, Mine: false, Text: "直连流式正文片段", Done: false}
	directSV := &state.SessionView{Id: "direct-stream", Messages: []*statetranscript.ChatMessage{directMsg}}
	aDirect := &state.App{CurrentID: "direct-stream", Prefs: prefs.NewStore(prefs.DefaultPreferences()), Views: map[string]*state.SessionView{"direct-stream": directSV}}
	aDirect.Prefs.SetReduceMotion("off")
	directSuppress := false
	directPane := pane.NewChatPane("direct-pane", pane.ModeChild)
	directPane.SessionID = "direct-stream"
	directPane.Child = pane.ChildHooks{
		FilterReplyText: func(_ int, isLastReply bool, text string) string {
			if directSuppress && isLastReply {
				return ""
			}
			return text
		},
	}
	revealedVal := false
	ttDirect := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		newView(aDirect, &Host{}).buildReplySegmentFor(directSV, directPane, nil, directMsg, nil, func(rev bool) {
			revealedVal = rev
		})
	}, 640, 320)
	ttDirect.SetLocale("zh-Hans")
	ttDirect.Frame()
	ttDirect.Advance(250 * time.Millisecond)
	ttDirect.Frame()
	if !ttDirect.HasText("直连流式正文片段") {
		t.Fatalf("直连流式未抑制前应显示正文，画面=%q", ttDirect.Texts())
	}
	directMsg.Done = true
	directMsg.SyncStream(false)
	directSuppress = true
	aDirect.PluginsSignals().BumpUIMount()
	ttDirect.Frame()
	ttDirect.Frame()
	if ttDirect.HasText("直连流式正文片段") {
		t.Fatalf("直连 buildReplySegmentFor 转抑制态后不应残留流式正文，画面=%q", ttDirect.Texts())
	}
	if !revealedVal {
		t.Fatal("直连流式转抑制态后 onReveal 应回调 true 以防尾行阻塞")
	}
	assertCleanReactive(t, ttDirect)
}
