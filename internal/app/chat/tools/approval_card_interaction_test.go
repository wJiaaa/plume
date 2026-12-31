// approval_card_interaction_test.go 验证工具审批卡四出口/三出口/两出口按钮裁剪、折叠拒绝原因输入、非工具来信两钮布局及弹出防误触键盘门控。
package tools

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestPeerInboxProtectedApprovalHidesFeedbackBox(t *testing.T) {
	a := &state.App{CurrentID: "s-peer-inbox"}
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-peer-inbox"
	respCh := make(chan agent.ApprovalDecision, 1)
	a.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind: statewf.RequestKindApproval,
		Req: agent.ApprovalRequest{
			ID:           "peer-letter:l-1",
			SessionID:    cp.SessionID,
			ToolName:     "peer_letter",
			Title:        "来自「前端窗格」的跨会话来信",
			Summary:      "请帮我确认接口字段",
			Reason:       "收件方需人工确认后放行",
			Detail:       "请帮我确认接口字段并更新测试",
			MustAskHuman: true,
			AllowAlways:  false,
		},
		RespCh:        respCh,
		AllowFeedback: false,
	})
	p := theme.Compute(false, s.Hex("#339cff"), 0)
	v := newView(a, &Host{})
	msgs := locales.In("zh-Hans")

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		v.buildApprovalBannerFor(cp)
	}, 720, 420)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	for _, forbidden := range []string{
		msgs.ApprovalDenyWithReason(),
		msgs.ApprovalAllowAlways(),
	} {
		if tt.HasText(forbidden) {
			t.Fatalf("非工具受保护来信卡不应显示 %q，texts=%q", forbidden, tt.Texts())
		}
	}
	denyRect, okDeny := tt.Find(msgs.ApprovalDeny())
	allowRect, okAllow := tt.Find(msgs.ApprovalAllowOnce())
	if !okDeny || !okAllow {
		t.Fatalf("来信审批卡应渲染两钮（拒绝 / 允许一次），texts=%q", tt.Texts())
	}
	if denyRect.X >= allowRect.X {
		t.Fatalf("拒绝按钮必须位于最左侧：deny=%+v allow=%+v", denyRect, allowRect)
	}
	if err := tt.Click(msgs.ApprovalAllowOnce()); err != nil {
		t.Fatalf("点击允许一次失败: %v", err)
	}
	select {
	case dec := <-respCh:
		if dec.Verdict != agent.VerdictAllowOnce {
			t.Fatalf("期望 VerdictAllowOnce，got=%+v", dec)
		}
	default:
		t.Fatal("点击允许一次后应立即写入审批通道")
	}
	assertCleanReactive(t, tt)
}

func TestApprovalCardFourExitButtonsAllowAlwaysAndFeedbackSubmit(t *testing.T) {
	msgs := locales.In("zh-Hans")
	t.Run("four_exits_and_feedback_deny_without_inline_scope_row", func(t *testing.T) {
		a := &state.App{CurrentID: "s-four-exit"}
		a.Prefs.SetReduceMotion("on")
		cp := a.EnsurePanes().Primary
		cp.SessionID = "s-four-exit"
		respCh := make(chan agent.ApprovalDecision, 1)
		EnqueueApproval(a, agent.ApprovalRequest{
			ID:          "ap-four-1",
			SessionID:   cp.SessionID,
			ToolName:    "write",
			Title:       "允许写入文件？",
			Detail:      "/tmp/ws/src/demo.go",
			Subject:     "write:/tmp/scope-only-dir",
			AllowAlways: true,
		}, respCh, time.Time{})
		p := theme.Compute(false, s.Hex("#339cff"), 0)
		v := newView(a, &Host{})

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			v.buildApprovalBannerFor(cp)
		}, 780, 440)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		// 验证两段式审批卡动作栏：[添加备注] [拒绝] [允许一次 | ▾]，长期授权收敛在分体下拉中且无内联作用域提示行。
		fbRect, okFB := tt.Find(msgs.ApprovalDenyWithReason())
		denyRect, okDeny := tt.Find(msgs.ApprovalDeny())
		onceRect, okOnce := tt.Find(msgs.ApprovalAllowOnce())
		moreRect, okMore := tt.Find(msgs.ApprovalMoreOptionsAria())
		if !okDeny || !okFB || !okOnce || !okMore {
			t.Fatalf("审批卡动作栏缺少按钮：fb=%v deny=%v once=%v more=%v texts=%q", okFB, okDeny, okOnce, okMore, tt.Texts())
		}
		if fbRect.X >= denyRect.X || denyRect.X >= onceRect.X || onceRect.X >= moreRect.X {
			t.Fatalf("按钮排布应为 [添加备注] [拒绝] [允许一次 | ▾]：fb=%+v deny=%+v once=%+v more=%+v", fbRect, denyRect, onceRect, moreRect)
		}
		if tt.HasText("/tmp/scope-only-dir") {
			t.Fatalf("按钮上方不应再渲染内联作用域提示行，texts=%q", tt.Texts())
		}
		// 展开分体下拉核验「以后不再问」可见，按 Esc 关闭菜单后点击「添加备注」走带反馈拒绝闭环。
		if err := tt.Click(msgs.ApprovalMoreOptionsAria()); err != nil {
			t.Fatalf("展开分体下拉失败: %v", err)
		}
		tt.Frame()
		if !tt.HasText(msgs.ApprovalAllowAlways()) {
			t.Fatalf("分体下拉内应显示 %q，texts=%q", msgs.ApprovalAllowAlways(), tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()

		// 展开「添加备注」输入框，输入引导意见并按 Enter 提交带反馈拒绝。
		if err := tt.Click(msgs.ApprovalDenyWithReason()); err != nil {
			t.Fatalf("点击添加备注失败: %v", err)
		}
		tt.Frame()
		tt.Type("请改用只读方式检查")
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()

		select {
		case dec := <-respCh:
			if dec.Verdict != agent.VerdictDeny || dec.Feedback != "请改用只读方式检查" {
				t.Fatalf("附原因回车应发送带反馈拒绝，got=%+v", dec)
			}
		default:
			t.Fatal("附原因输入框按 Enter 后应立即结算审批")
		}
		assertCleanReactive(t, tt)
	})

	t.Run("allow_once_only_trims_always_button_and_denies_cleanly", func(t *testing.T) {
		a := &state.App{CurrentID: "s-once-only"}
		a.Prefs.SetReduceMotion("on")
		cp := a.EnsurePanes().Primary
		cp.SessionID = "s-once-only"
		respCh := make(chan agent.ApprovalDecision, 1)
		EnqueueApproval(a, agent.ApprovalRequest{
			ID:          "ap-once-only",
			SessionID:   cp.SessionID,
			ToolName:    "bash",
			Title:       "允许运行命令？",
			Detail:      "go test ./...",
			Subject:     "bash:/tmp/ws:go test ./...",
			AllowAlways: false,
		}, respCh, time.Time{})
		p := theme.Compute(false, s.Hex("#339cff"), 0)
		v := newView(a, &Host{})

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			v.buildApprovalBannerFor(cp)
		}, 760, 420)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		if tt.HasText(msgs.ApprovalAllowAlways()) {
			t.Fatalf("AllowAlways=false 不应显示长期授权按钮，texts=%q", tt.Texts())
		}
		if !tt.HasText(msgs.ApprovalDenyWithReason()) {
			t.Fatalf("工具审批卡即使不允许长期授权仍应保留附原因出口，texts=%q", tt.Texts())
		}
		if err := tt.Click(msgs.ApprovalDeny()); err != nil {
			t.Fatalf("点击拒绝失败: %v", err)
		}
		select {
		case dec := <-respCh:
			if dec.Verdict != agent.VerdictDeny || dec.Feedback != "" {
				t.Fatalf("纯拒绝应发送空反馈 VerdictDeny，got=%+v", dec)
			}
		default:
			t.Fatal("点击拒绝应写入通道")
		}
		assertCleanReactive(t, tt)
	})
}

func TestApprovalCardPopupCooldownAndProtectedEnterFocusGuard(t *testing.T) {
	t.Run("normal_card_enforces_popup_cooldown", func(t *testing.T) {
		a := &state.App{CurrentID: "s-cool-1"}
		a.Prefs.SetReduceMotion("on")
		cp := a.EnsurePanes().Primary
		cp.SessionID = "s-cool-1"
		respCh := make(chan agent.ApprovalDecision, 1)
		EnqueueApproval(a, agent.ApprovalRequest{
			ID:        "ap-cool-1",
			SessionID: cp.SessionID,
			ToolName:  "bash",
			Title:     "允许运行测试？",
			Detail:    "go test ./...",
		}, respCh, time.Time{})
		p := theme.Compute(false, s.Hex("#339cff"), 0)
		v := newView(a, &Host{})
		var neutralBtn ui.Element

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				neutralBtn = ui.ButtonBase().Key("cool-neutral").Label("空白区").Style(s.Width(60), s.Height(24)).Children(func() {
					ui.Text("空白区")
				})
				v.buildApprovalBannerFor(cp)
			})
		}, 760, 420)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()
		neutralBtn.Focus()
		tt.Frame()

		if a.AgentRuntime.Approvals()[0].ShownAt.IsZero() {
			t.Fatal("审批卡首次展示必须记录 ShownAt")
		}
		// 弹出后 200ms 仍在 600ms 冷却期内：Enter、Esc 与 N 均不得误结算或误展开输入框。
		tt.Advance(200 * time.Millisecond)
		tt.Key(0, ui.KeyEnter)
		tt.Key(0, ui.KeyEscape)
		tt.Key(0, ui.KeyN)
		tt.Frame()
		if tt.HasText(locales.In("zh-Hans").ApprovalDenyReasonSubmit()) {
			t.Fatalf("冷却期内按 N 不应误展开拒绝说明输入框，texts=%q", tt.Texts())
		}
		select {
		case dec := <-respCh:
			t.Fatalf("冷却期内快捷键不应误结算，got=%+v", dec)
		default:
		}

		// 越过 600ms 冷却期后按 Enter 正常允许一次。
		tt.Advance(500 * time.Millisecond)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		select {
		case dec := <-respCh:
			if dec.Verdict != agent.VerdictAllowOnce {
				t.Fatalf("冷却后按 Enter 应允许一次，got=%+v", dec)
			}
		default:
			t.Fatal("冷却后按 Enter 应结算审批")
		}
		assertCleanReactive(t, tt)
	})

	t.Run("protected_card_forbids_unfocused_single_enter_allow", func(t *testing.T) {
		a := &state.App{CurrentID: "s-prot-1"}
		a.Prefs.SetReduceMotion("on")
		cp := a.EnsurePanes().Primary
		cp.SessionID = "s-prot-1"
		respCh := make(chan agent.ApprovalDecision, 1)
		EnqueueApproval(a, agent.ApprovalRequest{
			ID:              "ap-prot-1",
			SessionID:       cp.SessionID,
			ToolName:        "write",
			Title:           "修改受保护配置？",
			Detail:          ".plume/config.json",
			BypassNonExempt: true,
			AllowAlways:     false,
		}, respCh, time.Time{})
		p := theme.Compute(false, s.Hex("#339cff"), 0)
		v := newView(a, &Host{})
		var neutralBtn ui.Element

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				neutralBtn = ui.ButtonBase().Key("prot-neutral").Label("外部按钮").Style(s.Width(80), s.Height(24)).Children(func() {
					ui.Text("外部按钮")
				})
				v.buildApprovalBannerFor(cp)
			})
		}, 760, 440)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()
		neutralBtn.Focus()
		tt.Frame()

		if !tt.HasText(locales.In("zh-Hans").ApprovalProtectedFocusHint()) {
			t.Fatalf("受保护审批卡应显示聚焦确认提示，texts=%q", tt.Texts())
		}

		// 越过冷却期后，焦点在卡外时首次按 Enter 绝不直接放行，仅将焦点移入卡内按钮。
		tt.Advance(700 * time.Millisecond)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		select {
		case dec := <-respCh:
			t.Fatalf("受保护卡未聚焦时单次 Enter 严禁直接放行，got=%+v", dec)
		default:
		}
		if len(a.AgentRuntime.Approvals()) != 1 {
			t.Fatalf("首次 Enter 后受保护审批卡应仍保持挂起，len=%d", len(a.AgentRuntime.Approvals()))
		}

		// 此时焦点已落在卡内「允许一次」按钮，二次 Enter 才正式确认放行。
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		select {
		case dec := <-respCh:
			if dec.Verdict != agent.VerdictAllowOnce {
				t.Fatalf("聚焦卡内后二次 Enter 应确认放行，got=%+v", dec)
			}
		default:
			t.Fatal("聚焦卡内后二次 Enter 应结算受保护审批")
		}
		assertCleanReactive(t, tt)
	})
}

func TestApprovalSnippetCodeBoxFollowsLiveLocale(t *testing.T) {
	a := &state.App{CurrentID: "s-ap-loc"}
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-ap-loc"
	respCh := make(chan agent.ApprovalDecision, 1)
	EnqueueApproval(a, agent.ApprovalRequest{
		ID:        "ap-loc-bash",
		SessionID: cp.SessionID,
		ToolName:  "bash",
		Title:     "Run command?",
		Detail:    strings.Repeat("echo hello\n", 14),
	}, respCh, time.Time{})

	p := theme.Compute(false, s.Hex("#339cff"), 0)
	p.Reduced = true
	v := newView(a, &Host{})
	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(theme.StaticReader(p))
		v.buildApprovalBannerFor(cp)
	}, 760, 440)
	defer tt.Close()
	defer tt.SetLocale("")

	zhExpand := fmt.Sprintf(codeviewLabelsForLocale("zh-Hans").ExpandAllFmt, 14)
	enExpand := fmt.Sprintf(codeviewLabelsForLocale("en").ExpandAllFmt, 14)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(zhExpand) {
		t.Fatalf("中文态审批卡命令代码框缺少展开按钮 %q，texts=%v", zhExpand, tt.Texts())
	}

	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText(enExpand) {
		t.Fatalf("切至英文后审批卡命令代码框展开按钮未更新为 %q，texts=%v", enExpand, tt.Texts())
	}
	if tt.HasText(zhExpand) {
		t.Fatalf("切至英文后审批卡命令代码框仍残留中文按钮 %q，texts=%v", zhExpand, tt.Texts())
	}
	if rootBuilds != 1 {
		t.Fatalf("切语言不应触发审批卡根重建，rootBuilds=%d", rootBuilds)
	}
	assertCleanReactive(t, tt)
}

// 离开沙箱的申请可以记住；菜单里说清记住的是哪条命令、不受沙箱限制，不露内部主体的写法。
func TestEscalationCardOffersToRememberInPlainWords(t *testing.T) {
	a := &state.App{CurrentID: "s-esc"}
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-esc"
	respCh := make(chan agent.ApprovalDecision, 1)
	EnqueueApproval(a, agent.ApprovalRequest{
		ID: "ap-esc", SessionID: cp.SessionID, ToolName: "bash", Title: "申请离开沙箱运行命令？", Detail: "python3 build.py",
		Subject: approval.EscalatedBashGrantPrefix + "/work/demo:python3 build.py", IsEscalation: true, AllowAlways: true,
	}, respCh, time.Time{})
	p := theme.Compute(false, s.Hex("#339cff"), 0)
	v := newView(a, &Host{})
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		v.buildApprovalBannerFor(cp)
	}, 760, 440)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	msgs := locales.In("zh-Hans")
	if err := tt.Click(msgs.ApprovalMoreOptionsAria()); err != nil {
		t.Fatalf("提权卡应有更多选项：%v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "python3 build.py · "+msgs.SettingsAlwaysAllowOutsideSandbox()) || strings.Contains(texts, approval.EscalatedBashGrantPrefix) {
		t.Fatalf("菜单说明不对：%s", texts)
	}
	if err := tt.Click(msgs.ApprovalAllowAlways()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	select {
	case dec := <-respCh:
		if dec.Verdict != agent.VerdictAllowAlways {
			t.Fatalf("应按记住处理，实际 %+v", dec)
		}
	default:
		t.Fatal("点了以后不再问，审批应结算")
	}
	assertCleanReactive(t, tt)
}
