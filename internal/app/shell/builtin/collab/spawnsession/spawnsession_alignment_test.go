// spawnsession_alignment_test.go 验证与旧版 Electron 1:1 对齐的全部状态机分支、无框 24px FlowRow、420px 建议卡与暗黑/浅色视觉回归。
package spawnsession

import (
	"context"
	"encoding/json"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/tokens/theme"
)

func TestSpawnCardStreamingErrorOfferWithdrawnAndDismissStates(t *testing.T) {
	h := newUITestHarness(t, "")
	m := locales.In("zh-Hans")

	fallbackHits := 0
	streamingReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-stream", ToolName: domain.ToolSpawnSession,
		Partial: `{"initiation":"own_initiative","title":"流式标题进行`,
		Pending: true, Done: false,
	}
	errorReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-err", ToolName: domain.ToolSpawnSession,
		Done: true, IsError: true,
		BuildFallback: func() { fallbackHits++ },
	}
	offerAccDet, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-off-acc", Initiation: domain.InitiationOffer, Title: "独立迁移脚本",
		OriginSessionID: h.origin.ID, CreatedAt: h.plugin.Service().Now().UnixMilli(), Status: "accepted",
	})
	offerAccReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-off-acc", ToolName: domain.ToolSpawnSession,
		Details: offerAccDet, Done: true,
	}
	offerDecDet, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-off-dec", Initiation: domain.InitiationOffer, Title: "留在当前处理",
		OriginSessionID: h.origin.ID, CreatedAt: h.plugin.Service().Now().UnixMilli(), Status: "declined",
	})
	offerDecReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-off-dec", ToolName: domain.ToolSpawnSession,
		Details: offerDecDet, Done: true,
	}
	withdrawnDet, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-withdrawn", Initiation: domain.InitiationOwnInitiative, Title: "已被模型撤回",
		OriginSessionID: h.origin.ID, CreatedAt: h.plugin.Service().Now().UnixMilli(), Status: string(domain.ProposalPending),
	})
	h.plugin.Service().MarkWithdrawn("call-withdrawn")
	withdrawnReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-withdrawn", ToolName: domain.ToolSpawnSession,
		Details: withdrawnDet, Done: true,
	}
	dismissibleDet, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-dismiss-me", Initiation: domain.InitiationOwnInitiative, Title: "待收起建议",
		Summary: "点右上角叉号直接收起", Prompt: "do work",
		OriginSessionID: h.origin.ID, CreatedAt: h.plugin.Service().Now().UnixMilli(), Status: string(domain.ProposalPending),
	})
	dismissibleReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-dismiss-me", ToolName: domain.ToolSpawnSession,
		Details: dismissibleDet, Done: true,
	}

	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.6)
		p.Reduced = true
		ui.Column().Key("align-root").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(10), s.Background(p.Shell),
		).Children(func() {
			h.plugin.BuildToolCard(p, m, streamingReq)
			h.plugin.BuildToolCard(p, m, errorReq)
			h.plugin.BuildToolCard(p, m, offerAccReq)
			h.plugin.BuildToolCard(p, m, offerDecReq)
			h.plugin.BuildToolCard(p, m, withdrawnReq)
			h.plugin.BuildToolCard(p, m, dismissibleReq)
		})
	}, 760, 560)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if fallbackHits == 0 {
		t.Fatal("error tool call must delegate to req.BuildFallback")
	}
	for _, want := range []string{
		"建议新会话", "流式标题进行",
		"问过要不要另开会话", "独立迁移脚本", "另开会话",
		"留在当前处理", "就在这里做",
		"建议了新会话", "已被模型撤回", "已撤回",
		"待收起建议", "点右上角叉号直接收起", "开始",
	} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q in rendered UI, got %q", want, tester.Texts())
		}
	}

	// 验证建议卡最大宽度严格受限于 420px（在 760px 画布右侧 x=520 处应仍是背景色而非卡片色）。
	img := tester.Image()
	shellPx := img.RGBAAt(2, 2)
	if rightPx := img.RGBAAt(520, img.Bounds().Dy()-60); rightPx != shellPx {
		t.Fatalf("suggestion card must be capped at 420px, unexpected non-shell pixel at x=520: got=%v shell=%v", rightPx, shellPx)
	}

	// 点击右上角 X（「收起这条建议」）后，卡片缩成「建议了新会话 • 待收起建议 已收起」，「开始」按钮消失。
	if err := tester.Click("收起这条建议"); err != nil {
		t.Fatalf("click top-right dismiss X failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("已收起") || tester.HasText("点右上角叉号直接收起") || tester.HasText("开始") {
		t.Fatalf("dismissed card should collapse into Noted FlowRow with 已收起, got %q", tester.Texts())
	}
	if !h.plugin.Service().Dismissed().Has("call-dismiss-me") {
		t.Fatal("clicking top-right dismiss X must record call-dismiss-me in Dismissed store")
	}
	assertCleanReactive(t, tester)
}

func TestStartedFlowRowNoBorderNoRunningBadgeAndClearsFailedOnRead(t *testing.T) {
	h := newUITestHarness(t, "")
	m := locales.In("zh-Hans")

	child, err := h.app.RT.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		CWD: h.origin.CWD, Title: "统计 internal 原子包分布",
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: h.origin.ID, ToolCallID: "call-started-flow", ReportBack: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = append(h.app.Sessions, child)
	h.app.Views[child.ID] = &state.SessionView{Id: child.ID, Cancel: func() {}}
	det, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-started-flow", Initiation: domain.InitiationUserAsked,
		Title: child.Title, OriginSessionID: h.origin.ID,
		StartedSessionID: child.ID, Status: string(domain.ProposalStarted),
	})
	req := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-started-flow", ToolName: domain.ToolSpawnSession,
		Details: det, Done: true,
	}

	darkSig := ui.NewSignal(true)
	reducedSig := ui.NewSignal(false)
	revSig := ui.NewSignal[uint64](0)
	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			_ = revSig.Get()
			p := theme.Compute(darkSig.Get(), s.Hex("#339cff"), 0.6)
			p.Reduced = reducedSig.Get()
			ui.Column().Key("started-flow-root").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(p.Shell),
			).Children(func() {
				h.plugin.BuildToolCard(p, m, req)
			})
		})
	}, 680, 120)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 运行中：无「运行中」/「已完成」徽标，且右侧空白区（x=600, y=28）必须是纯底色（证明不是全宽带框卡片或矩形扫光块）。
	if !tester.HasText("新会话") || !tester.HasText("统计 internal 原子包分布") {
		t.Fatalf("expected Electron FlowRow text, got %q", tester.Texts())
	}
	if tester.HasText("运行中") || tester.HasText("进行中") || tester.HasText("已完成") || tester.HasText("已开启新会话") {
		t.Fatalf("running Started FlowRow must not display status badges or old prefix, got %q", tester.Texts())
	}
	img := tester.Image()
	shellPx := img.RGBAAt(2, 2)
	if rightPx := img.RGBAAt(600, 28); rightPx != shellPx {
		t.Fatalf("Started FlowRow must be fit-content borderless (no full-width card/shimmer box), got=%v shell=%v", rightPx, shellPx)
	}

	// 2. 失败未看（ActivityFailed）：行尾显示「没跑完」；查看后活动清零，行尾退回普通标题行。
	h.app.Views[child.ID].Cancel = nil
	if h.app.SessionList.Activity == nil {
		h.app.SessionList.Activity = map[string]state.SessionActivity{}
	}
	h.app.SessionList.Activity[child.ID] = state.ActivityFailed
	reducedSig.Set(true)
	revSig.Update(func(v uint64) uint64 { return v + 1 })
	tester.Frame()
	if !tester.HasText("没跑完") {
		t.Fatalf("failed unread spawned session must display 没跑完, got %q", tester.Texts())
	}

	h.app.SessionList.Activity[child.ID] = state.ActivityNone
	revSig.Update(func(v uint64) uint64 { return v + 1 })
	tester.Frame()
	if tester.HasText("没跑完") {
		t.Fatalf("once failed session is viewed (ActivityNone), 没跑完 must clear, got %q", tester.Texts())
	}

	// 3. 浅色主题切换零 panic。
	darkSig.Set(false)
	tester.Frame()
	if !tester.HasText("新会话") {
		t.Fatalf("light theme render failed, got %q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestElectronModelDefaultsAndSingleLineEnvRow(t *testing.T) {
	h := newUITestHarness(t, "")
	// 全局默认模型为 p/beta，而父会话 origin 使用 p/alpha：对齐 Electron PluginModelControls，卡片应显示默认模型 p/beta 而非父会话覆盖。
	h.app.Prefs.Model = "p/beta"
	h.app.Models[1].SupportsThinking = false

	m := locales.In("zh-Hans")
	detPending, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-def-mdl", Initiation: domain.InitiationOwnInitiative,
		Title: "默认模型验证", Summary: "未选时显示全局默认模型", Prompt: "run",
		OriginSessionID: h.origin.ID, CreatedAt: h.plugin.svc.Now().UnixMilli(), Status: string(domain.ProposalPending),
	})
	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.6)
		p.Reduced = true
		ui.Column().Key("def-mdl-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			h.plugin.BuildToolCard(p, m, stateplugins.ToolCardReq{
				SessionID: h.origin.ID, CallID: "call-def-mdl", ToolName: domain.ToolSpawnSession,
				Details: detPending, Done: true,
			})
		})
	}, 520, 240)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if !tester.HasText("Model Beta") || tester.HasText("Model Alpha") {
		t.Fatalf("Suggested card must default to global default model Model Beta (not parent Model Alpha), got %q", tester.Texts())
	}
	if !tester.HasText("关闭") {
		t.Fatalf("non-thinking default model should clamp displayed effort to 关闭, got %q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}
