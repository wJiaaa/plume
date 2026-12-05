package cards

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type stubCollabCardPlugin struct {
	matchDelivery  bool
	matchTool      bool
	deliveryCalls  []stateplugins.DeliveryRowReq
	toolCardCalls  []stateplugins.ToolCardReq
	customDelivery string
	customTool     string
}

func (p *stubCollabCardPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-collab-cards",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubCollabCardPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubCollabCardPlugin) Deactivate(context.Context) error        { return nil }
func (p *stubCollabCardPlugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return p.matchTool && req.ToolName == "subagent_run"
}
func (p *stubCollabCardPlugin) BuildToolCard(c *ui.Context, pal theme.Palette, _ locales.Messages, req stateplugins.ToolCardReq) {
	p.toolCardCalls = append(p.toolCardCalls, req)
	ui.Box(c.Key("custom-tool-"+req.CallID)).FillWidth().Padding(6, 10).Background(pal.Card).Children(func() {
		ui.Text(c, p.customTool+":"+req.ToolName).FontSize(12.5).TextColor(pal.Ink)
	})
}
func (p *stubCollabCardPlugin) MatchDeliveryRow(req stateplugins.DeliveryRowReq) bool {
	return p.matchDelivery && req.DeliveryKind == "subagent_report"
}
func (p *stubCollabCardPlugin) BuildDeliveryRow(c *ui.Context, pal theme.Palette, _ locales.Messages, req stateplugins.DeliveryRowReq) {
	p.deliveryCalls = append(p.deliveryCalls, req)
	ui.Box(c.Key("custom-deliv-"+req.SourceSession)).FillWidth().Padding(6, 10).Background(pal.Card).Children(func() {
		ui.Text(c, p.customDelivery+":"+req.Summary).FontSize(12.5).TextColor(pal.Ink)
	})
}

func TestPeerLetterRowExpandAndJumpLightDark(t *testing.T) {
	dark := false
	var jumped []string

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.RGB(59, 130, 246), 1.0)
		m := locales.In(c.Locale())
		ui.Column(c).Fill().Padding(12).Children(func() {
			BuildPeerLetterRow(c, p, m, PeerLetterSpec{
				Key:           "letter-1",
				FromSessionID: "sess-backend",
				FromLabel:     "后端联调会话",
				Summary:       "接口字段已对齐",
				Body:          "已完成 v2 响应字段对齐，请前端验证列表分页参数。",
				Status:        "read",
				Reduced:       true,
				OnOpenSource:  func(sid string) { jumped = append(jumped, sid) },
			})
		})
	}, 480, 320)
	tester.SetLocale("zh-Hans")

	// 默认折叠：显示「来自 X」标题与单行摘要，不展开正文全文。
	tester.Frame()
	if !tester.HasText("来自 后端联调会话") || !tester.HasText("接口字段已对齐") {
		t.Fatalf("PeerLetterRow 折叠态应显示标题与摘要，实际=%q", tester.Texts())
	}
	if tester.HasText("请前端验证列表分页参数") {
		t.Fatalf("PeerLetterRow 默认折叠态不应直接展开正文，实际=%q", tester.Texts())
	}

	// 点击标题展开全文。
	if err := tester.Click("来自 后端联调会话"); err != nil {
		t.Fatalf("点击展开来信行失败: %v", err)
	}
	tester.Frame()
	if !tester.HasText("已完成 v2 响应字段对齐，请前端验证列表分页参数。") {
		t.Fatalf("展开后应展示完整正文，实际=%q", tester.Texts())
	}

	// 点击行尾 ArrowUpRight 按钮跳转来源会话。
	if err := tester.Click("前往来源会话"); err != nil {
		t.Fatalf("点击跳转来源按钮失败: %v", err)
	}
	if len(jumped) != 1 || jumped[0] != "sess-backend" {
		t.Fatalf("跳转回调应收到 sess-backend，实际 %v", jumped)
	}

	// 切换暗黑主题重新渲染零报错。
	dark = true
	tester.Frame()
	if !tester.HasText("来自 后端联调会话") {
		t.Fatalf("暗黑主题下 PeerLetterRow 应正常渲染，实际=%q", tester.Texts())
	}
}

func TestDeliveryRowFallbackPluginOverrideAndToolCardDispatch(t *testing.T) {
	reg := stateplugins.NewRegistry()
	plug := &stubCollabCardPlugin{
		matchDelivery:  false,
		matchTool:      true,
		customDelivery: "插件投递卡",
		customTool:     "插件工具卡",
	}
	if err := reg.Register(plug); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	var opened []string
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "sess-worker", Title: "代码审查分支"},
		},
		AgentRuntime: state.AgentRuntimeState{Plugins: reg},
	}
	a.Bus.OpenSession = func(sid string) { opened = append(opened, sid) }

	var toolMatched bool
	var toolUnmatched bool
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.RGB(59, 130, 246), 1.0)
		m := locales.In(c.Locale())
		ui.Column(c).Fill().Padding(12).Gap(8).Children(func() {
			BuildDeliveryRow(a, c, p, m, DeliveryRowSpec{
				Key:           "deliv-1",
				PaneID:        "primary",
				SessionID:     "sess-main",
				DeliveryKind:  "subagent_report",
				SourceSession: "sess-worker",
				Status:        "done",
				Summary:       "安全检查完成",
				Body:          "未发现越权漏洞，全部 12 项单测通过。",
				Reduced:       true,
			})
			toolMatched = TryBuildPluginToolCard(a, c, p, m, stateplugins.ToolCardReq{
				CallID:   "call-1",
				ToolName: "subagent_run",
				Input:    json.RawMessage(`{"task":"audit"}`),
			})
			toolUnmatched = TryBuildPluginToolCard(a, c, p, m, stateplugins.ToolCardReq{
				CallID:   "call-2",
				ToolName: "read_file",
			})
		})
	}, 520, 360)
	tester.SetLocale("zh-Hans")

	// 1. 插件未匹配投递行时回落通用「来自关联会话 · 标题」+ 跳转按钮；同时插件接管匹配的工具卡片。
	tester.Frame()
	if !tester.HasText("来自关联会话 · 安全检查完成") {
		t.Fatalf("未匹配插件时应渲染通用关联会话投递行，实际=%q", tester.Texts())
	}
	if !toolMatched || toolUnmatched || !tester.HasText("插件工具卡:subagent_run") {
		t.Fatalf("工具卡片派发异常：matched=%v unmatched=%v texts=%q", toolMatched, toolUnmatched, tester.Texts())
	}
	if err := tester.Click("打开关联会话"); err != nil {
		t.Fatalf("点击通用投递行跳转按钮失败: %v", err)
	}
	if len(opened) != 1 || opened[0] != "sess-worker" {
		t.Fatalf("点击跳转应打开 sess-worker，实际 %v", opened)
	}

	// 2. 开启插件 MatchDeliveryRow 后，整行交由插件自绘覆盖默认样式。
	plug.matchDelivery = true
	tester.Frame()
	if !tester.HasText("插件投递卡:安全检查完成") || tester.HasText("来自关联会话 · 安全检查完成") {
		t.Fatalf("命中 ChatCardContributor 时应由插件自绘投递行，实际=%q", tester.Texts())
	}
}

func TestHandedOffStripAndAnsweredByLightDark(t *testing.T) {
	dark := false
	var clicked []string
	items := []HandedOffItem{
		{
			SessionID:   "sess-sub-1",
			Title:       "前端样式核对",
			Status:      HandedOffRunning,
			CurrentStep: "正在检查暗黑模式对比度",
			Role:        "reviewer",
			Reduced:     true,
		},
		{
			SessionID:   "sess-sub-2",
			Title:       "数据库迁移校验",
			Status:      HandedOffWaiting,
			WaitingText: "等待你批准执行 sqlite3",
			Reduced:     true,
		},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.RGB(59, 130, 246), 1.0)
		m := locales.In(c.Locale())
		ui.Column(c).Fill().Padding(12).Gap(8).Children(func() {
			BuildHandedOffStrip(c, p, m, items, func(sid string) {
				clicked = append(clicked, sid)
			})
			BuildAnsweredBy(c, p, m, "架构评审员")
			BuildAnsweredBy(c, p, m, "   ")
		})
	}, 520, 320)
	tester.SetLocale("zh-Hans")

	// 浅色主题渲染与点击跳转。
	tester.Frame()
	for _, want := range []string{"前端样式核对", "正在检查暗黑模式对比度", "数据库迁移校验", "等待你批准执行 sqlite3", "由 架构评审员 代答"} {
		if !tester.HasText(want) {
			t.Fatalf("应渲染 %q，实际=%q", want, tester.Texts())
		}
	}
	if err := tester.Click("数据库迁移校验"); err != nil {
		t.Fatalf("点击 HandedOffStrip 行失败: %v", err)
	}
	if len(clicked) != 1 || clicked[0] != "sess-sub-2" {
		t.Fatalf("点击 HandedOffStrip 应触发 onOpen(sess-sub-2)，实际 %v", clicked)
	}

	// 深色主题同样正常渲染零 panic。
	dark = true
	tester.Frame()
	if !tester.HasText("由 架构评审员 代答") || !tester.HasText("前端样式核对") {
		t.Fatalf("深色主题下 HandedOffStrip/AnsweredBy 渲染异常，实际=%q", tester.Texts())
	}
}
