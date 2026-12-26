// elicitation_float_card_test.go 验证 MCP Elicitation 共享统一浮卡槽位、卡内 TryAccept 校验拦截以及提交/拒绝/取消三出口一次性结算。
package tools

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestElicitationSharesSingleApprovalFloatSlotAndProbe(t *testing.T) {
	a := &state.App{CurrentID: "s-elicit-1"}
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-elicit-1"

	var settled []mcp.ElicitAnswer
	minPort := float64(1)
	maxPort := float64(65535)
	formState := stateext.NewElicitationForm(mcp.ElicitContext{
		SessionID:  cp.SessionID,
		ServerID:   "srv-db",
		ServerName: "Postgres MCP",
		Request: content.FormRequest{
			Message: "请补充数据库连接参数",
			Fields: []content.FormField{
				{Name: "host", Label: "主机地址", Type: "string", Required: true},
				{Name: "port", Label: "端口", Type: "integer", Minimum: &minPort, Maximum: &maxPort},
				{
					Name: "env", Label: "环境", Type: "string", Required: true,
					Options: []content.FormOption{{Value: "staging", Label: "预发"}, {Value: "prod", Label: "生产"}},
				},
				{Name: "tls", Label: "启用 TLS", Type: "boolean"},
			},
		},
	}, func(ans mcp.ElicitAnswer) error {
		settled = append(settled, ans)
		return nil
	})
	pa := &state.PendingApproval{
		Kind:   statewf.RequestKindElicitation,
		Req:    agent.ApprovalRequest{ID: "elicit-1", SessionID: cp.SessionID, Title: "Postgres MCP"},
		Elicit: formState,
	}
	a.AgentRuntime.Approvals = []*state.PendingApproval{pa}

	if !HasVisibleApprovalBannerFor(a, cp) {
		t.Fatal("Elicitation 共享统一浮卡槽位，HasVisibleApprovalBannerFor 必须为 true")
	}
	if got := ActiveHumanRequestKindForSession(a, cp.SessionID); got != statewf.RequestKindElicitation {
		t.Fatalf("ActiveHumanRequestKindForSession = %q, want %q", got, statewf.RequestKindElicitation)
	}
	if !HasActiveHumanCardForCurrent(a) {
		t.Fatal("展开态 Elicitation 应被 HasActiveHumanCardForCurrent 识别")
	}

	v := newView(a, &Host{})
	if !v.isProtectedRequestCard(pa) {
		t.Fatal("内置 Elicitation 表单卡必须禁止外部 request_card 插件接管")
	}

	p := kit.PlumePalette(false, s.Hex("#339cff"), 0)
	msgs := locales.In("zh-Hans")
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		v.buildApprovalBannerFor(cp)
	}, 760, 560)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 1. 必填项为空时点击「提交」：卡内 TryAccept 失败，卡片保持展开、不结算并展示红字校验提示。
	if err := tt.Click(msgs.ExtElicitSubmit()); err != nil {
		t.Fatalf("点击提交失败: %v (texts=%q)", err, tt.Texts())
	}
	tt.Frame()
	if len(settled) != 0 || len(a.AgentRuntime.Approvals) != 1 {
		t.Fatalf("校验失败时严禁结算队列项，settled=%d approvals=%d", len(settled), len(a.AgentRuntime.Approvals))
	}
	if !tt.HasText(msgs.ExtElicitValidationSummary()) || !tt.HasText(msgs.ExtElicitErrRequired()) {
		t.Fatalf("校验失败后应内联展示必填错误与汇总提示，texts=%q", tt.Texts())
	}

	// 2. 填入合法值并选择枚举与开关后再次提交：一次性结算并移出队列。
	formState.HandleFor("host").Focus()
	tt.Frame()
	tt.Type("db.internal")
	tt.Frame()
	if err := tt.Click("预发"); err != nil {
		t.Fatalf("选择环境枚举失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click(msgs.ExtElicitSubmit()); err != nil {
		t.Fatalf("填写后点击提交失败: %v", err)
	}
	tt.Frame()

	if len(settled) != 1 || settled[0].Action != mcp.ElicitAccept {
		t.Fatalf("合法提交应一次性结算为 ElicitAccept，got=%+v", settled)
	}
	if settled[0].Content["host"] != "db.internal" || settled[0].Content["env"] != "staging" {
		t.Fatalf("提交载荷不匹配，got=%+v", settled[0].Content)
	}
	if len(a.AgentRuntime.Approvals) != 0 {
		t.Fatalf("提交成功后应移出唯一审批队列，len=%d", len(a.AgentRuntime.Approvals))
	}
	assertCleanReactive(t, tt)
}

func TestElicitationDeclineAndCancelSettleOnce(t *testing.T) {
	cases := []struct {
		name       string
		button     func(locales.Messages) string
		wantAction mcp.ElicitAction
	}{
		{name: "decline", button: locales.Messages.ExtElicitDecline, wantAction: mcp.ElicitDecline},
		{name: "cancel", button: locales.Messages.ExtElicitCancel, wantAction: mcp.ElicitCancel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{CurrentID: "s-elicit-" + tc.name}
			a.Prefs.SetReduceMotion("on")
			cp := a.EnsurePanes().Primary
			cp.SessionID = a.CurrentID
			var got []mcp.ElicitAnswer
			f := stateext.NewElicitationForm(mcp.ElicitContext{
				SessionID:  cp.SessionID,
				ServerName: "GitHub MCP",
				Request:    content.FormRequest{Message: "需要补充凭据"},
			}, func(ans mcp.ElicitAnswer) error {
				got = append(got, ans)
				return nil
			})
			a.AgentRuntime.Approvals = []*state.PendingApproval{{
				Kind:   statewf.RequestKindElicitation,
				Req:    agent.ApprovalRequest{ID: "el-" + tc.name, SessionID: cp.SessionID},
				Elicit: f,
			}}
			p := kit.PlumePalette(false, s.Hex("#339cff"), 0)
			v := newView(a, &Host{})
			msgs := locales.In("zh-Hans")

			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(p))
				v.buildApprovalBannerFor(cp)
			}, 720, 420)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			tt.Frame()

			if err := tt.Click(tc.button(msgs)); err != nil {
				t.Fatalf("点击 %s 失败: %v", tc.name, err)
			}
			tt.Frame()
			if len(got) != 1 || got[0].Action != tc.wantAction || len(a.AgentRuntime.Approvals) != 0 {
				t.Fatalf("期望结算为 %q 并清队，got=%+v approvals=%d", tc.wantAction, got, len(a.AgentRuntime.Approvals))
			}
			assertCleanReactive(t, tt)
		})
	}
}
