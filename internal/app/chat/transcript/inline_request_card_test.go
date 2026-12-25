// inline_request_card_test.go 验证主对话底部内联请求卡（审批/提问/MCP 表单）的左对齐限宽、
// 稳态零抖动、分体主按钮下拉与红线保护、滚离暖琥珀回跳胶囊及空输入框上箭头聚焦闭环。
package transcript

import (
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertBoundsSteady(t *testing.T, label string, base, cur ui.Rect, frame int) {
	t.Helper()
	if math.Abs(float64(cur.X-base.X)) > 0.01 ||
		math.Abs(float64(cur.Y-base.Y)) > 0.01 ||
		math.Abs(float64(cur.W-base.W)) > 0.01 ||
		math.Abs(float64(cur.H-base.H)) > 0.01 {
		t.Fatalf("%s 第 %d 帧发生非预期抖动：base=%+v cur=%+v", label, frame, base, cur)
	}
}

func TestInlineRequestCardLayoutSplitMenuAndSteadyBounds(t *testing.T) {
	sv := makeMultiRoundView("sess-inline-steady", 8, false)
	a := newWiringTestApp()
	a.Prefs.ReduceMotion = "off"
	a.CurrentID = sv.Id
	a.Sessions = []session.Summary{{ID: sv.Id, Title: "内联请求卡稳态校验", CWD: "/tmp/proj"}}
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 1040
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	host := &Host{Composer: &composer.Host{Tools: &chattools.Host{}}}
	p := theme.Compute(true, s.RGB(59, 130, 246), 0.6)

	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, host, cp)
	}, 1040, 760)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	baseDockH := cp.EnsureComposerDockH().Peek()
	compRect := cp.Composer.ComposerHandle.Bounds()
	msgs := locales.In("zh-Hans")

	// 1. 工具审批卡（含长 Diff）：480px 左对齐内联落位、展开/收起完整变更、稳态 20 帧零抖动，并验证分体下拉「以后不再问」。
	var oldLines, newLines strings.Builder
	for range 36 {
		oldLines.WriteString("old line sample\n")
		newLines.WriteString("new line sample\n")
	}
	allowAlwaysCh := make(chan agent.ApprovalDecision, 1)
	chattools.EnqueueApproval(a, agent.ApprovalRequest{
		ID:          "inline-apr-1",
		SessionID:   sv.Id,
		ToolName:    "edit",
		Title:       "允许修改配置文件？",
		DiffPath:    "config.go",
		DiffOld:     oldLines.String(),
		DiffNew:     newLines.String(),
		AllowAlways: true,
	}, allowAlwaysCh, time.Now().Add(4*time.Minute))
	a.Signals.Notify(kit.DomainOverlays, kit.DomainChat)
	advanceFrames(tt, 18, 20*time.Millisecond)

	cardInfo, ok := tt.AccessByRole(ui.RoleDialog, msgs.ApprovalDialogLabel("允许修改配置文件？"))
	if !ok {
		t.Fatalf("应内联渲染审批卡，texts=%q", tt.Texts())
	}
	if math.Abs(float64(cardInfo.Bounds.X-compRect.X)) > 1.5 || math.Abs(float64(cardInfo.Bounds.W-480)) > 1.5 {
		t.Fatalf("内联审批卡应左对齐且限宽 480px：card=%+v composer=%+v", cardInfo.Bounds, compRect)
	}
	if got := cp.EnsureApprovalFloatH().Peek(); got != 0 {
		t.Fatalf("内联审批卡不应占用浮动槽高度：got=%.1f", got)
	}
	if eff := cp.EnsureEffDockH().Peek(); math.Abs(float64(eff-baseDockH)) > 1 {
		t.Fatalf("内联审批卡不应改变 EffDockH：eff=%.1f base=%.1f", eff, baseDockH)
	}

	// 稳态 20 帧（含中途触发 DomainPlugins / DomainOverlays）卡片位置和尺寸必须 0 抖动。
	steadyApproval := cardInfo.Bounds
	for f := range 20 {
		if f == 5 || f == 12 {
			a.Signals.Notify(kit.DomainPlugins, kit.DomainOverlays)
		}
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		cur, ok := tt.AccessByRole(ui.RoleDialog, msgs.ApprovalDialogLabel("允许修改配置文件？"))
		if !ok {
			t.Fatalf("稳态第 %d 帧审批卡丢失", f)
		}
		assertBoundsSteady(t, "内联审批卡稳态", steadyApproval, cur.Bounds, f)
	}

	// 验证长 Diff 就地展开与收起。
	if err := tt.Click(msgs.ApprovalDiffExpand()); err != nil {
		t.Fatalf("点击展开完整变更失败: %v", err)
	}
	advanceFrames(tt, 4, 16*time.Millisecond)
	expandedInfo, _ := tt.AccessByRole(ui.RoleDialog, msgs.ApprovalDialogLabel("允许修改配置文件？"))
	if expandedInfo.Bounds.H <= steadyApproval.H+100 {
		t.Fatalf("展开完整变更后卡片高度应明显增大：before=%.1f after=%.1f", steadyApproval.H, expandedInfo.Bounds.H)
	}
	if err := tt.Click(msgs.ApprovalDiffCollapse()); err != nil {
		t.Fatalf("点击收起完整变更失败: %v", err)
	}
	advanceFrames(tt, 4, 16*time.Millisecond)

	// 验证分体主按钮下拉提交 VerdictAllowAlways。
	if err := tt.Click(msgs.ApprovalMoreOptionsAria()); err != nil {
		t.Fatalf("展开分体下拉失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click(msgs.ApprovalAllowAlways()); err != nil {
		t.Fatalf("点击以后不再问失败: %v", err)
	}
	select {
	case dec := <-allowAlwaysCh:
		if dec.Verdict != agent.VerdictAllowAlways {
			t.Fatalf("期望 VerdictAllowAlways，got=%+v", dec)
		}
	default:
		t.Fatal("分体下拉点击以后不再问应立即发送审批结果")
	}
	advanceFrames(tt, 14, 20*time.Millisecond)

	// 2. 红线受保护审批卡：隐藏分体下拉入口，只保留单「允许一次」按钮。
	a.AgentRuntime.Approvals = []*state.PendingApproval{{
		AllowFeedback: true,
		Req: agent.ApprovalRequest{
			ID:           "inline-apr-redline",
			SessionID:    sv.Id,
			ToolName:     "bash",
			Title:        "执行敏感删除命令？",
			Detail:       "rm -rf /tmp/demo",
			MustAskHuman: true,
			AllowAlways:  true,
		},
		RespCh: make(chan agent.ApprovalDecision, 1),
	}}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainChat)
	advanceFrames(tt, 14, 20*time.Millisecond)
	if tt.HasText(msgs.ApprovalMoreOptionsAria()) || tt.HasText(msgs.ApprovalAllowAlways()) {
		t.Fatalf("红线保护卡不得出现长期授权下拉入口，texts=%q", tt.Texts())
	}

	// 3. MCP Elicitation 表单卡：480px 左对齐内联落位且稳态零抖动。
	elicitForm := stateext.NewElicitationForm(mcp.ElicitContext{
		SessionID:  sv.Id,
		ServerID:   "srv-1",
		ServerName: "deploy-mcp",
		Request: content.FormRequest{
			Message: "请填写目标环境标识",
			Fields: []content.FormField{{
				Name:     "env",
				Label:    "环境名称",
				Type:     "string",
				Required: true,
			}},
		},
	}, func(mcp.ElicitAnswer) error { return nil })
	a.AgentRuntime.Approvals = []*state.PendingApproval{{
		Kind:   statewf.RequestKindElicitation,
		Req:    agent.ApprovalRequest{ID: "inline-elicit-1", SessionID: sv.Id, Title: msgs.ExtElicitCardTitle()},
		Elicit: elicitForm,
	}}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainChat)
	advanceFrames(tt, 16, 20*time.Millisecond)

	elicitInfo, ok := tt.AccessByRole(ui.RoleDialog, msgs.ExtElicitCardTitle())
	if !ok {
		t.Fatalf("应内联渲染 MCP Elicitation 卡片，texts=%q", tt.Texts())
	}
	if math.Abs(float64(elicitInfo.Bounds.X-compRect.X)) > 1.5 || math.Abs(float64(elicitInfo.Bounds.W-480)) > 1.5 {
		t.Fatalf("内联 Elicitation 卡应左对齐且限宽 480px：card=%+v composer=%+v", elicitInfo.Bounds, compRect)
	}
	steadyElicit := elicitInfo.Bounds
	for f := range 12 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		cur, ok := tt.AccessByRole(ui.RoleDialog, msgs.ExtElicitCardTitle())
		if !ok {
			t.Fatalf("稳态第 %d 帧 Elicitation 卡丢失", f)
		}
		assertBoundsSteady(t, "内联 Elicitation 卡稳态", steadyElicit, cur.Bounds, f)
	}
	assertCleanReactive(t, tt)
}

func TestInlineRequestAwayPillScrollAndComposerUpFocus(t *testing.T) {
	sv := makeMultiRoundView("sess-inline-away", 16, false)
	a := newWiringTestApp()
	a.Prefs.ReduceMotion = "on"
	a.CurrentID = sv.Id
	a.Sessions = []session.Summary{{ID: sv.Id, Title: "滚离胶囊与键盘聚焦校验", CWD: "/tmp/proj"}}
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 1020
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	var resolved workflow.AskUserReply
	resolvedCount := 0
	host := &Host{
		Composer: &composer.Host{
			Tools: &chattools.Host{
				ResolveAskUser: func(reqID string, reply workflow.AskUserReply) {
					resolved = reply
					resolvedCount++
					a.AgentRuntime.Approvals = nil
					a.Signals.Notify(kit.DomainOverlays, kit.DomainChat)
				},
			},
		},
	}

	a.AgentRuntime.Approvals = []*state.PendingApproval{{
		Kind: statewf.RequestKindQuestion,
		Req:  agent.ApprovalRequest{ID: "inline-ask-1", SessionID: sv.Id, ToolName: "ask_user", Title: "选择执行策略"},
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				ID:               "q1",
				Question:         "这次你想采用哪个策略？",
				SelectionMode:    "single",
				AllowCustomInput: true,
				Options: []workflow.AskOption{
					{Label: "策略甲", Description: "速度优先"},
					{Label: "策略乙", Description: "稳妥优先"},
				},
			}},
		},
	}}

	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, host, cp)
	}, 1020, 720)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	msgs := locales.In("zh-Hans")
	compRect := cp.Composer.ComposerHandle.Bounds()
	askInfo, ok := tt.AccessByRole(ui.RoleDialog, msgs.AskUserCardTitle())
	if !ok {
		t.Fatalf("应内联渲染 ask_user 卡片，texts=%q", tt.Texts())
	}
	if math.Abs(float64(askInfo.Bounds.X-compRect.X)) > 1.5 || math.Abs(float64(askInfo.Bounds.W-512)) > 1.5 {
		t.Fatalf("内联 ask_user 卡应左对齐且限宽 512px：card=%+v composer=%+v", askInfo.Bounds, compRect)
	}

	// 1. 向上滚离底部超过 72px：应出现暖琥珀「等你回复」回跳胶囊。
	vp := &sv.TranscriptViewport
	tt.Wheel(ui.Point{X: 510, Y: 200}, 0, -340, true, 0)
	advanceFrames(tt, 6, 16*time.Millisecond)
	if !tt.HasText(msgs.AskUserAwayPill()) {
		t.Fatalf("滚离内联提问卡后底部应显示 %q 胶囊，texts=%q", msgs.AskUserAwayPill(), tt.Texts())
	}

	// 2. 点击「等你回复」：回到对话底部并把键盘焦点移入内联提问卡。
	if err := tt.Click(msgs.AskUserAwayPill()); err != nil {
		t.Fatalf("点击 %q 胶囊失败: %v", msgs.AskUserAwayPill(), err)
	}
	advanceFrames(tt, 8, 16*time.Millisecond)
	if !cp.InlineRequestHandle.Valid() || !cp.InlineRequestHandle.FocusWithin() {
		t.Fatalf("点击回跳胶囊后焦点应进入内联请求卡，valid=%v focusWithin=%v",
			cp.InlineRequestHandle.Valid(), cp.InlineRequestHandle.Valid() && cp.InlineRequestHandle.FocusWithin())
	}

	// 3. 聚焦空输入框并按 ↑ 键：应把焦点平滑交还给内联请求卡；按字母键 B 直接提交选项索引 1。
	cp.Composer.InputHandle.Focus()
	tt.Frame()
	if !cp.Composer.InputHandle.Focused() {
		t.Fatal("主输入框应已获焦")
	}
	tt.Key(0, ui.KeyUp)
	advanceFrames(tt, 4, 16*time.Millisecond)
	if !cp.InlineRequestHandle.FocusWithin() {
		t.Fatal("空输入框按 ↑ 应将焦点移入底部内联请求卡")
	}
	tt.Key(0, ui.KeyB)
	advanceFrames(tt, 4, 16*time.Millisecond)
	if resolvedCount != 1 || resolved.Outcome != workflow.AskOutcomeAnswered ||
		len(resolved.Answers) != 1 || len(resolved.Answers[0].Selected) != 1 || resolved.Answers[0].Selected[0] != 1 {
		t.Fatalf("按字母键 B 应单步直达提交选项索引 1，count=%d reply=%+v", resolvedCount, resolved)
	}
	if vp.ScrollState.MaxY() < 0 {
		t.Fatalf("无效滚动范围")
	}
	assertCleanReactive(t, tt)
}
