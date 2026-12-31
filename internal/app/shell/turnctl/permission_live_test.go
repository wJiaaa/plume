// permission_live_test.go 验证长任务值守场景、Steward/子会话保留 bypass、父会话权限级联以及主聊天输入框直回 ask_user 语义。
package turnctl

import (
	"encoding/json"
	"testing"
	"time"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/project"
)

func TestPartnerCronAndStewardPreserveBypassForLongTasks(t *testing.T) {
	// 1. resolveTurnAttendance：仅 scheduled_wakeup / scheduled / plume.scheduled 归类为 AttendanceUnattended，
	//    peer/report 绝不误判为无人值守，子会话与有 Owner 拍档归类为 AttendanceDelegated。
	cases := []struct {
		name         string
		deliveryMeta *session.RecordDeliveryMeta
		launchMeta   turnLaunchMeta
		isChild      bool
		control      agent.ControlKind
		hasOwner     bool
		want         approval.Attendance
	}{
		{"scheduled_wakeup_delivery", &session.RecordDeliveryMeta{Kind: "scheduled_wakeup"}, turnLaunchMeta{}, false, agent.ControlHuman, false, approval.AttendanceUnattended},
		{"scheduled_origin", nil, turnLaunchMeta{origin: "scheduled"}, false, agent.ControlHuman, false, approval.AttendanceUnattended},
		{"scheduled_plugin", nil, turnLaunchMeta{fromPlugin: "plume.scheduled"}, false, agent.ControlHuman, false, approval.AttendanceUnattended},
		{"peer_letter_stays_interactive", nil, turnLaunchMeta{origin: "peer"}, false, agent.ControlHuman, false, approval.AttendanceInteractive},
		{"report_delivery_stays_interactive", &session.RecordDeliveryMeta{Kind: "plume.subagents"}, turnLaunchMeta{origin: "report"}, false, agent.ControlHuman, false, approval.AttendanceInteractive},
		{"child_session_delegated", nil, turnLaunchMeta{}, true, agent.ControlChild, false, approval.AttendanceDelegated},
		{"partner_owner_delegated", nil, turnLaunchMeta{}, false, agent.ControlHuman, true, approval.AttendanceDelegated},
		{"top_level_chat_interactive", nil, turnLaunchMeta{}, false, agent.ControlHuman, false, approval.AttendanceInteractive},
	}
	for _, tc := range cases {
		if got := resolveTurnAttendance(tc.deliveryMeta, tc.launchMeta, tc.isChild, tc.control, tc.hasOwner); got != tc.want {
			t.Fatalf("%s: resolveTurnAttendance = %v, want %v", tc.name, got, tc.want)
		}
	}

	// 2. Steward 激活与定时唤醒均绝不降级 bypass；Steward 仅把 MaxGrant 钳制为 GrantOnce。
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:    rt,
		Prefs: prefs.NewStore(prefs.Preferences{PermissionMode: string(approval.PermissionAuto)}),
		Sessions: []session.Summary{
			{ID: "parent-bypass", Title: "Parent"},
			{ID: "steward-bypass", Title: "Stewarded", Steward: "com.demo.st"},
			{ID: "partner-bot", ParentSessionID: "parent-bypass", Owner: "plume.bots"},
		},
		Views: map[string]*state.SessionView{
			"parent-bypass":  {Id: "parent-bypass"},
			"steward-bypass": {Id: "steward-bypass"},
			"partner-bot":    {Id: "partner-bot"},
		},
	}
	a.AgentRuntime.Workflow.BeginSessionPermChange("parent-bypass", approval.PermissionBypass, false)
	a.AgentRuntime.Workflow.BeginSessionPermChange("steward-bypass", approval.PermissionBypass, false)

	sc := sessionctl.New(a)
	tc := New(a, sc)

	// 2a. 定时唤醒（AttendanceUnattended）保留 bypass。
	snapCron := tc.captureTurnLaunchSnapshot(
		a.Views["parent-bypass"], nil, nil, "定时巡检", "", nil, false, false,
		pane.ComposerModel{Id: "p/m1"}, delivery.TurnCause{}, &session.RecordDeliveryMeta{Kind: "scheduled_wakeup"}, turnLaunchMeta{}, nil,
	)
	cronRes, _ := snapCron.livePerm.source(project.GlobalSnapshot{})("")
	if snapCron.attendanceSnap != approval.AttendanceUnattended || cronRes.Mode != approval.PermissionBypass {
		t.Fatalf("定时唤醒应保留 bypass 且标记 AttendanceUnattended，got att=%v res=%+v", snapCron.attendanceSnap, cronRes)
	}

	// 2b. Steward 托管长任务保留 bypass 且 MaxGrant 钳制为 GrantOnce。
	snapSteward := tc.captureTurnLaunchSnapshot(
		a.Views["steward-bypass"], nil, nil, "执行长任务", "", nil, false, false,
		pane.ComposerModel{Id: "p/m1"}, delivery.TurnCause{}, nil, turnLaunchMeta{}, nil,
	)
	stewardRes, _ := snapSteward.livePerm.source(project.GlobalSnapshot{})("")
	if stewardRes.Mode != approval.PermissionBypass || stewardRes.MaxGrant != approval.GrantOnce {
		t.Fatalf("Steward 激活绝不得降级 bypass，仅应钳制 MaxGrant=once，got=%+v", stewardRes)
	}

	// 2c. 拍档/子会话继承父会话 bypass 且标记 AttendanceDelegated。
	snapPartner := tc.captureTurnLaunchSnapshot(
		a.Views["partner-bot"], nil, nil, "拍档任务", "", nil, false, false,
		pane.ComposerModel{Id: "p/m1"}, delivery.TurnCause{}, nil, turnLaunchMeta{}, nil,
	)
	partnerRes, _ := snapPartner.livePerm.source(project.GlobalSnapshot{})("")
	if snapPartner.attendanceSnap != approval.AttendanceDelegated || partnerRes.Mode != approval.PermissionBypass {
		t.Fatalf("拍档子会话应继承父对话 bypass 且标记 AttendanceDelegated，got att=%v res=%+v", snapPartner.attendanceSnap, partnerRes)
	}
}

func TestParentPermissionChangeCascadesToFollowParentChild(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:    rt,
		Prefs: prefs.NewStore(prefs.Preferences{PermissionMode: string(approval.PermissionAuto)}),
		Sessions: []session.Summary{
			{ID: "parent-1"},
			{ID: "child-follow", ParentSessionID: "parent-1", Owner: "subagents"},
			{ID: "child-explicit", ParentSessionID: "parent-1", Owner: "subagents"},
			{ID: "peer-default"},
		},
		Views: map[string]*state.SessionView{
			"parent-1":       {Id: "parent-1"},
			"child-follow":   {Id: "child-follow"},
			"child-explicit": {Id: "child-explicit"},
			"peer-default":   {Id: "peer-default"},
		},
	}
	a.AgentRuntime.Workflow.BeginSessionPermChange("child-explicit", approval.PermissionAsk, false)

	sc := sessionctl.New(a)
	tc := New(a, sc)

	lpParent := newLivePermission(approval.PermissionInputs{DefaultMode: approval.PermissionAuto})
	lpFollow := newLivePermission(approval.PermissionInputs{DefaultMode: approval.PermissionAuto, ParentMode: approval.PermissionAuto})
	lpExplicit := newLivePermission(approval.PermissionInputs{DefaultMode: approval.PermissionAuto, ParentMode: approval.PermissionAuto, Choice: approval.PermissionAsk})
	lpPeer := newLivePermission(approval.PermissionInputs{DefaultMode: approval.PermissionAuto})
	tc.livePerms = map[string]*livePermission{
		"parent-1":       lpParent,
		"child-follow":   lpFollow,
		"child-explicit": lpExplicit,
		"peer-default":   lpPeer,
	}

	// 父对话升级为 bypass：运行中父对话与跟随父对话的子会话同步级联为 bypass；显式 ask 子会话与其他顶层会话不受影响。
	a.AgentRuntime.Workflow.BeginSessionPermChange("parent-1", approval.PermissionBypass, false)
	tc.ApplySessionPermissionChange("parent-1")

	if got, _ := lpParent.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionBypass {
		t.Fatalf("父对话运行态应升级为 bypass，got=%+v", got)
	}
	if got, _ := lpFollow.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionBypass {
		t.Fatalf("跟随父对话的运行中子会话应级联升级为 bypass，got=%+v", got)
	}
	if got, _ := lpExplicit.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionAsk {
		t.Fatalf("显式覆写为 ask 的子会话不得被父对话级联覆盖，got=%+v", got)
	}
	if got, _ := lpPeer.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionAuto {
		t.Fatalf("无关顶层会话不得受单会话切档影响，got=%+v", got)
	}

	// 全局默认切为 ask：仅刷新未显式覆写的跟随默认会话（peer-default），已显式设为 bypass 的 parent-1 不被冲掉。
	a.Prefs.SetPermissionMode(string(approval.PermissionAsk))
	tc.ApplyDefaultPermissionChange()
	if got, _ := lpPeer.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionAsk {
		t.Fatalf("跟随全局默认的 peer-default 应同步切为 ask，got=%+v", got)
	}
	if got, _ := lpParent.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionBypass {
		t.Fatalf("已显式选择 bypass 的 parent-1 不得被全局默认变更覆盖，got=%+v", got)
	}
}

func TestPlanExitClearsLiveReadOnlyBeforePermissionChange(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:       rt,
		Prefs:    prefs.NewStore(prefs.Preferences{PermissionMode: string(approval.PermissionAuto)}),
		Sessions: []session.Summary{{ID: "sess-plan"}},
		Views:    map[string]*state.SessionView{"sess-plan": {Id: "sess-plan"}},
	}
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.PlanModeBySess["sess-plan"] = true

	sc := sessionctl.New(a)
	tc := New(a, sc)
	lp := newLivePermission(approval.PermissionInputs{
		DefaultMode:  approval.PermissionAuto,
		Attendance:   approval.AttendanceInteractive,
		PlanReadOnly: true,
	})
	tc.livePerms = map[string]*livePermission{"sess-plan": lp}

	if got, _ := lp.source(project.GlobalSnapshot{})(""); !got.ReadOnly {
		t.Fatalf("计划模式激活期实时权限应保持 ReadOnly=true，got=%+v", got)
	}

	// 模拟 OnPlanApproved 退出计划模式并刷新实时快照后，再由 auto 放宽为 bypass：ReadOnly 必须保持 false，绝不回推只读触发误收紧取消。
	a.AgentRuntime.Workflow.PlanModeBySess["sess-plan"] = false
	tc.refreshLivePermissionSnapshot("sess-plan")
	if got, _ := lp.source(project.GlobalSnapshot{})(""); got.ReadOnly {
		t.Fatalf("退出计划模式刷新快照后 ReadOnly 应立即归零，got=%+v", got)
	}

	a.AgentRuntime.Workflow.BeginSessionPermChange("sess-plan", approval.PermissionBypass, false)
	tc.ApplySessionPermissionChange("sess-plan")
	if got, _ := lp.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionBypass || got.ReadOnly {
		t.Fatalf("退出计划模式后切档为 bypass 应生效且 ReadOnly=false，got=%+v", got)
	}
}

func TestComposerSubmitSettlesPendingQuestionExcludingOutcomeReply(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	rt.Agent = &agent.Kernel{}
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:        rt,
		CurrentID: "sess-main",
		Sessions: []session.Summary{
			{ID: "sess-main"},
			{ID: "child-sub", ParentSessionID: "sess-main", Owner: "subagents"},
		},
		Views: map[string]*state.SessionView{
			"sess-main": {Id: "sess-main"},
		},
	}
	a.EnsurePanes()
	a.ActivePane().SessionID = "sess-main"
	sc := sessionctl.New(a)
	tc := New(a, sc)

	enqueueAsk := func(id, sid string) chan workflow.HumanResponse {
		ch := make(chan workflow.HumanResponse, 1)
		a.AgentRuntime.EnqueueApproval(&state.PendingApproval{
			Kind:        statewf.RequestKindQuestion,
			Req:         agent.ApprovalRequest{ID: id, SessionID: sid, Title: "请确认"},
			HumanRespCh: ch,
		})
		return ch
	}

	// 1. 冒泡子会话提问不得被父窗格输入框直回误答。
	childCh := enqueueAsk("ask-child", "child-sub")
	outChild := tc.submitComposerWithCallback("父窗格文本", false, nil, nil)
	if outChild == composerSubmitAccepted {
		t.Fatal("仅有冒泡子会话提问时，父窗格纯文本提交不应按直回结算")
	}
	if len(childCh) != 0 {
		t.Fatal("子会话挂起提问绝不得被父窗格直回消费")
	}

	// 2. 挂起 choices OutcomeReply 时显式排除直回拦截。
	mainCh := enqueueAsk("ask-main", "sess-main")
	a.AgentRuntime.Workflow.SetPendingOutcomeReply("sess-main", &session.RecordOutcomeReply{CardID: "choice-1", OptionID: "opt-1"})
	_ = tc.submitComposerWithCallback("跳过直回", false, nil, nil)
	if len(mainCh) != 0 {
		t.Fatal("存在挂起 choices OutcomeReply 时绝不得误结算 ask_user")
	}
	a.AgentRuntime.Workflow.ClearPendingOutcomeReply("sess-main")

	// 3. later、斜杠/技能/文件前缀、带附件或引用均不触发直回结算。
	for _, tcCase := range []struct {
		name   string
		text   string
		later  bool
		attach bool
		quote  bool
	}{
		{"later", "稍后发送", true, false, false},
		{"slash", "/plan", false, false, false},
		{"skill", "$review", false, false, false},
		{"mention", "@foo.go", false, false, false},
		{"attachment", "带图回复", false, true, false},
		{"quote", "带引用回复", false, false, true},
	} {
		comp := a.ActivePane().EnsureComposer()
		comp.Attachments = nil
		comp.Quotes = nil
		if tcCase.attach {
			comp.Attachments = []pane.PendingAttachment{{Name: "shot.png"}}
		}
		if tcCase.quote {
			comp.Quotes = []pane.DraftQuote{{Id: "q-1", Text: "excerpt"}}
		}
		_ = tc.submitComposerWithCallback(tcCase.text, tcCase.later, nil, nil)
		if len(mainCh) != 0 {
			t.Fatalf("场景 %s 不得误拦截挂起 ask_user 卡片", tcCase.name)
		}
	}
	a.ActivePane().EnsureComposer().Attachments = nil
	a.ActivePane().EnsureComposer().Quotes = nil

	// 4. 顶层主窗格纯人类文本精确结算同会话队首 ask_user（AskOutcomeRepliedInChat），并清空草稿不启新轮。
	cleared := false
	accepted := false
	out := tc.submitComposerWithCallback("改用方案 B", false, func(s string) { cleared = s == "" }, func() { accepted = true })
	if out != composerSubmitAccepted || !cleared || !accepted {
		t.Fatalf("纯文本直回挂起 ask_user 应被受理并清空草稿：out=%v cleared=%v accepted=%v", out, cleared, accepted)
	}
	select {
	case resp := <-mainCh:
		var got workflow.AskUserReply
		if err := json.Unmarshal(resp.Payload, &got); err != nil {
			t.Fatalf("解码直回响应失败: %v", err)
		}
		if got.Outcome != workflow.AskOutcomeRepliedInChat || got.ChatMessage != "改用方案 B" {
			t.Fatalf("直回响应应为 AskOutcomeRepliedInChat + ChatMessage，got=%+v", got)
		}
	default:
		t.Fatal("主会话挂起 ask_user 应收到直回结算")
	}
	if len(childCh) != 0 {
		t.Fatal("仅应结算主会话 ask_user，子会话提问仍须保留")
	}
}

// TestPermissionChangeReachesDeeperDescendants 上层会话改权限时，隔着一层派生会话的在跑子会话也要跟着变；
// 中间一层单独设过权限时，上层的变化到不了它下面。
func TestPermissionChangeReachesDeeperDescendants(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	spawnedFrom := func(id string) *session.SpawnedFromInfo { return &session.SpawnedFromInfo{SessionID: id} }
	a := &state.App{
		RT:    rt,
		Prefs: prefs.NewStore(prefs.Preferences{PermissionMode: string(approval.PermissionBypass)}),
		Sessions: []session.Summary{
			{ID: "top"},
			{ID: "spawned", SpawnedFromMeta: spawnedFrom("top")},
			{ID: "grandchild", ParentSessionID: "spawned", Owner: "subagents"},
			{ID: "spawned-own", SpawnedFromMeta: spawnedFrom("top")},
			{ID: "grandchild-of-own", ParentSessionID: "spawned-own", Owner: "subagents"},
		},
	}
	a.AgentRuntime.Workflow.BeginSessionPermChange("spawned-own", approval.PermissionAuto, false)
	tc := New(a, sessionctl.New(a))
	follow := newLivePermission(approval.PermissionInputs{DefaultMode: approval.PermissionBypass, ParentMode: approval.PermissionBypass})
	shielded := newLivePermission(approval.PermissionInputs{DefaultMode: approval.PermissionBypass, ParentMode: approval.PermissionAuto})
	tc.livePerms = map[string]*livePermission{"grandchild": follow, "grandchild-of-own": shielded}

	a.AgentRuntime.Workflow.BeginSessionPermChange("top", approval.PermissionAsk, false)
	tc.ApplySessionPermissionChange("top")
	if got, _ := follow.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionAsk {
		t.Fatalf("隔一层派生的在跑子会话应跟着收紧，got=%+v", got)
	}
	if got, rev := shielded.source(project.GlobalSnapshot{})(""); got.Mode != approval.PermissionAuto || rev != 1 {
		t.Fatalf("中间一层单独设过权限时不应被改动，got=%+v rev=%d", got, rev)
	}
}
