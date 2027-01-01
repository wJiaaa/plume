// interaction_policy_test.go 验证统一交互资格矩阵、单调生命周期状态机、受控原生动作点击期复核，
// 以及 choices 围栏与等价 MCP 辅助解析、英文与中英混合宪章语料下的解析一致性对照实验。
package workflow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestResolveInteractionPolicyMatrixAndRoleIntersection(t *testing.T) {
	// 1. 普通顶层非隔离非代管会话：开放 ask_user/choices/followup，开启 NativeUI 时开放 native_action，不开放 submit_plan。
	top := ResolveInteractionPolicy(InteractionPolicyInput{
		IsTopLevel:      true,
		NativeUIEnabled: true,
	})
	if !top.AllowAskUser || !top.AllowChoices || !top.AllowFollowup || !top.AllowNativeAction || top.AllowSubmitPlan {
		t.Fatalf("unexpected top-level policy: %+v", top)
	}

	// 2. 顶层计划模式：仅开放 ask_user 与 submit_plan，关闭 choices/followup/native_action。
	planPol := ResolveInteractionPolicy(InteractionPolicyInput{
		IsTopLevel:        true,
		PlanMode:          true,
		EffectiveReadOnly: true,
		NativeUIEnabled:   true,
	})
	if !planPol.AllowAskUser || !planPol.AllowSubmitPlan || planPol.AllowChoices || planPol.AllowFollowup || planPol.AllowNativeAction {
		t.Fatalf("unexpected plan mode policy: %+v", planPol)
	}

	// 3. 顶层代管会话沿用普通顶层交互资格；子会话 / 隔离会话 / 只读会话关闭 choices/followup/submit_plan/native_action。
	stewardTop := ResolveInteractionPolicy(InteractionPolicyInput{IsTopLevel: true, Stewarded: true, NativeUIEnabled: true})
	if !stewardTop.AllowAskUser || !stewardTop.AllowChoices || !stewardTop.AllowFollowup || !stewardTop.AllowNativeAction || stewardTop.AllowSubmitPlan {
		t.Fatalf("steward top-level session should preserve native top-level interactions, got %+v", stewardTop)
	}
	for _, tc := range []struct {
		name string
		in   InteractionPolicyInput
	}{
		{name: "child", in: InteractionPolicyInput{IsTopLevel: false, NativeUIEnabled: true}},
		{name: "isolated", in: InteractionPolicyInput{IsTopLevel: true, IsolatedContext: true, NativeUIEnabled: true}},
		{name: "readonly", in: InteractionPolicyInput{IsTopLevel: true, EffectiveReadOnly: true, NativeUIEnabled: true}},
	} {
		pol := ResolveInteractionPolicy(tc.in)
		if pol.AllowChoices || pol.AllowFollowup || pol.AllowSubmitPlan || pol.AllowNativeAction {
			t.Fatalf("%s must disable non-ask_user interactions, got %+v", tc.name, pol)
		}
	}

	// 4. 角色 Interactions 白名单仅执行单向交集收紧，不可越权放宽。
	restricted := ResolveInteractionPolicy(InteractionPolicyInput{
		IsTopLevel:      true,
		NativeUIEnabled: true,
		RoleAllowed:     []string{"followup", "submit_plan"},
	})
	if restricted.AllowAskUser || restricted.AllowChoices || restricted.AllowSubmitPlan || restricted.AllowNativeAction || !restricted.AllowFollowup {
		t.Fatalf("role intersection must tighten monotonically without unlocking submit_plan, got %+v", restricted)
	}

	noneAllowed := ResolveInteractionPolicy(InteractionPolicyInput{
		IsTopLevel:      true,
		NativeUIEnabled: true,
		RoleAllowed:     []string{"none"},
	})
	if noneAllowed.AllowAskUser || noneAllowed.AllowChoices || noneAllowed.AllowFollowup || noneAllowed.AllowSubmitPlan || noneAllowed.AllowNativeAction {
		t.Fatalf("role none must disable all interactions, got %+v", noneAllowed)
	}
}

func TestInteractionPolicyUnattendedDisablesAskUser(t *testing.T) {
	cases := []InteractionPolicyInput{
		{
			IsTopLevel:      true,
			NativeUIEnabled: true,
			Unattended:      true,
		},
		{
			IsTopLevel:      true,
			PlanMode:        true,
			NativeUIEnabled: true,
			Unattended:      true,
			RoleAllowed:     []string{"ask_user", "submit_plan", "choices", "followup", "native_action"},
		},
	}
	for i, in := range cases {
		pol := ResolveInteractionPolicy(in)
		if pol.AllowAskUser || pol.AllowChoices || pol.AllowFollowup || pol.AllowSubmitPlan || pol.AllowNativeAction {
			t.Fatalf("case #%d unattended policy must disable all interactions, got %+v", i, pol)
		}
	}
}

func TestInteractionLifecycleMonotonicTransitions(t *testing.T) {
	next, ok := TransitionInteraction(InteractionPending, InteractionResolved)
	if !ok || next != InteractionResolved {
		t.Fatalf("pending -> resolved failed: next=%q ok=%v", next, ok)
	}
	for _, target := range []InteractionState{InteractionPending, InteractionSuperseded, InteractionCancelled, InteractionExpired} {
		got, changed := TransitionInteraction(InteractionResolved, target)
		if changed || got != InteractionResolved {
			t.Fatalf("terminal state must not regress to %q: got=%q changed=%v", target, got, changed)
		}
	}
	// 空初态视作 pending。
	got, ok := TransitionInteraction("", InteractionExpired)
	if !ok || got != InteractionExpired {
		t.Fatalf("empty -> expired failed: got=%q ok=%v", got, ok)
	}
}

func TestNativeActionRegistryClickRevalidationAndIdempotency(t *testing.T) {
	reg := NewNativeActionRegistry()
	reg.Register(NativeActionPolicy{
		Action:           "panel.open_file",
		ReadOnly:         true,
		RequiresApproval: false,
	})
	reg.Register(NativeActionPolicy{
		Action:           "git.apply_patch",
		ReadOnly:         false,
		RequiresApproval: true,
	})

	prop := NativeActionProposal{
		ProposalID: "prop-1",
		Action:     "git.apply_patch",
		SessionID:  "sess-1",
		Epoch:      4,
	}

	// 1. 无真实用户点击手势必须拒绝（模型输出提案本身绝不授予执行权）。
	dec := reg.EvaluateClick(NativeActionCheckInput{
		Proposal: prop, CurrentSessionID: "sess-1", CurrentEpoch: 4, PermissionMode: "bypass", UserGesture: false,
	})
	if dec.Allowed || dec.Reason == "" {
		t.Fatalf("missing user gesture must be rejected: %+v", dec)
	}

	// 2. 过期 ContextEpoch 必须拒绝。
	dec = reg.EvaluateClick(NativeActionCheckInput{
		Proposal: prop, CurrentSessionID: "sess-1", CurrentEpoch: 5, PermissionMode: "bypass", UserGesture: true,
	})
	if dec.Allowed || !strings.Contains(dec.Reason, "epoch") {
		t.Fatalf("stale context epoch must be rejected: %+v", dec)
	}

	// 3. 跨会话点击必须拒绝。
	dec = reg.EvaluateClick(NativeActionCheckInput{
		Proposal: prop, CurrentSessionID: "sess-other", CurrentEpoch: 4, PermissionMode: "bypass", UserGesture: true,
	})
	if dec.Allowed {
		t.Fatalf("cross-session proposal must be rejected: %+v", dec)
	}

	// 4. 只读会话必须拦下写动作，但放行只读动作。
	dec = reg.EvaluateClick(NativeActionCheckInput{
		Proposal: prop, CurrentSessionID: "sess-1", CurrentEpoch: 4, EffectiveReadOnly: true, PermissionMode: "bypass", UserGesture: true,
	})
	if dec.Allowed {
		t.Fatalf("readonly session must reject write native action: %+v", dec)
	}
	roProp := NativeActionProposal{ProposalID: "prop-ro", Action: "panel.open_file", SessionID: "sess-1", Epoch: 4}
	dec = reg.EvaluateClick(NativeActionCheckInput{
		Proposal: roProp, CurrentSessionID: "sess-1", CurrentEpoch: 4, EffectiveReadOnly: true, PermissionMode: "ask", UserGesture: true,
	})
	if !dec.Allowed || dec.NeedsApproval {
		t.Fatalf("readonly allowlisted action should be allowed without approval: %+v", dec)
	}

	// 5. 高危写动作即便在 bypass 档仍强制要求二次审批确认；普通写动作仅在 bypass 下可免二次审批，且旧 "full" 不被视作 bypass。
	dec = reg.EvaluateClick(NativeActionCheckInput{
		Proposal: prop, CurrentSessionID: "sess-1", CurrentEpoch: 4, PermissionMode: "bypass", UserGesture: true,
	})
	if !dec.Allowed || !dec.NeedsApproval {
		t.Fatalf("destructive action must require explicit approval even in bypass mode: %+v", dec)
	}
	reg.Register(NativeActionPolicy{Action: "workspace.format", ReadOnly: false, RequiresApproval: false})
	fmtProp := NativeActionProposal{ProposalID: "prop-fmt", Action: "workspace.format", SessionID: "sess-1", Epoch: 4}
	dec = reg.EvaluateClick(NativeActionCheckInput{
		Proposal: fmtProp, CurrentSessionID: "sess-1", CurrentEpoch: 4, PermissionMode: "bypass", UserGesture: true,
	})
	if !dec.Allowed || dec.NeedsApproval {
		t.Fatalf("non-destructive write action in bypass mode should not require extra approval: %+v", dec)
	}
	dec = reg.EvaluateClick(NativeActionCheckInput{
		Proposal: fmtProp, CurrentSessionID: "sess-1", CurrentEpoch: 4, PermissionMode: "full", UserGesture: true,
	})
	if !dec.Allowed || !dec.NeedsApproval {
		t.Fatalf("legacy full string must not bypass approval: %+v", dec)
	}

	// 6. 幂等占坑：重复点击拒绝，释放后可重试。
	if !reg.ClaimIdempotent("prop-1") {
		t.Fatal("first ClaimIdempotent must succeed")
	}
	if reg.ClaimIdempotent("prop-1") {
		t.Fatal("duplicate ClaimIdempotent must be rejected")
	}
	reg.ReleaseIdempotent("prop-1")
	if !reg.ClaimIdempotent("prop-1") {
		t.Fatal("ClaimIdempotent after release must succeed")
	}
}

// TestChoiceFenceAndCharterParsingConsistency 对照验证 ```choices 围栏解析与结构化 MCP 辅助载荷的一致性，
// 以及英文宪章与中英混合宪章样本下尾部互斥与结构化 OutcomeReply 匹配的零漂移收敛。
func TestChoiceFenceAndCharterParsingConsistency(t *testing.T) {
	type helperPayload struct {
		Summary  string       `json:"summary"`
		Question string       `json:"question"`
		Options  []ChoiceItem `json:"options"`
	}
	corpus := []struct {
		name     string
		charter  string
		prolog   string
		payload  helperPayload
		trailing string
	}{
		{
			name:    "english_charter_with_recommended",
			charter: "english",
			prolog:  "We compared two rollout paths and changed no files yet.",
			payload: helperPayload{
				Summary:  "Two rollout options are analyzed.",
				Question: "Which rollout path should we execute?",
				Options: []ChoiceItem{
					{Label: "Canary first", Send: "Proceed with canary rollout.", Recommended: true},
					{Label: "Full rollout", Send: "Proceed with full rollout."},
				},
			},
		},
		{
			name:    "mixed_zh_en_charter_with_mutually_exclusive_followup",
			charter: "mixed",
			prolog:  "已完成架构差异分析，尚未改动任何生产代码。",
			payload: helperPayload{
				Summary:  "已完成两套方案评估。",
				Question: "下一步采用哪套方案？",
				Options: []ChoiceItem{
					{Label: "方案 A（渐进）", Send: "采用方案 A 渐进实施。", Recommended: true},
					{Label: "方案 B（重写）", Send: "采用方案 B 全量重写。"},
					{Label: "先补基准", Send: "先运行离线基准再决定。"},
				},
			},
			trailing: "\n\n:followup[帮我跑一次基准测试]",
		},
	}

	fenceMatched, helperMatched := 0, 0
	for i, tc := range corpus {
		rawJSON, err := json.Marshal(tc.payload)
		if err != nil {
			t.Fatalf("%s: marshal payload: %v", tc.name, err)
		}
		replyText := tc.prolog + "\n```choices\n" + string(rawJSON) + "\n```" + tc.trailing
		tail := ResolveReplyTail(replyText)
		if tail.Choices == nil {
			t.Fatalf("%s (%s): expected fenced choices parsed", tc.name, tc.charter)
		}
		if tail.Followup != "" {
			t.Fatalf("%s: choices and :followup must be mutually exclusive, got followup=%q", tc.name, tail.Followup)
		}
		if tc.trailing != "" && strings.Contains(tail.DisplayText, ":followup[") {
			t.Fatalf("%s: trailing :followup line must be stripped when choices card wins", tc.name)
		}

		// 对比等价结构化 MCP 辅助直出路径：归一化后的持久化 RecordInteractionCard 与解析结果必须 100% 一致。
		cardID := BuildChoiceCardIDForStep("sess-exp", tc.name)
		fenceCard := NewInteractionCard(cardID, *tail.Choices)
		helperBlock, ok := ParseChoicesBlock(string(rawJSON))
		if !ok {
			t.Fatalf("%s: helper payload failed ParseChoicesBlock", tc.name)
		}
		helperCard := NewInteractionCard(cardID, helperBlock)
		if fenceCard == nil || helperCard == nil || fenceCard.CardID != helperCard.CardID ||
			fenceCard.Question != helperCard.Question || len(fenceCard.Options) != len(helperCard.Options) {
			t.Fatalf("%s: fence vs helper card mismatch: fence=%+v helper=%+v", tc.name, fenceCard, helperCard)
		}
		for oi := range fenceCard.Options {
			if fenceCard.Options[oi] != helperCard.Options[oi] {
				t.Fatalf("%s: option[%d] mismatch: fence=%+v helper=%+v", tc.name, oi, fenceCard.Options[oi], helperCard.Options[oi])
			}
		}

		// 两者经持久化还原后再走 ResolveChoiceOutcome 必须产生完全一致的拾取结果。
		fBlock, _ := ChoicesBlockFromCard(fenceCard)
		hBlock, _ := ChoicesBlockFromCard(helperCard)
		pickIdx := i % len(fBlock.Items)
		replyTurn := []ChoiceFollowupTurn{{
			Text:         fBlock.Items[pickIdx].Send,
			OutcomeReply: &OutcomeReply{CardID: cardID, OptionID: fBlock.Items[pickIdx].OptionID},
		}}
		if out, got := ResolveChoiceOutcome(fBlock, replyTurn); out == ChoicePicked && got == pickIdx {
			fenceMatched++
		}
		if out, got := ResolveChoiceOutcome(hBlock, replyTurn); out == ChoicePicked && got == pickIdx {
			helperMatched++
		}
	}
	if fenceMatched != len(corpus) || helperMatched != len(corpus) {
		t.Fatalf("parity mismatch: fence=%d/%d helper=%d/%d", fenceMatched, len(corpus), helperMatched, len(corpus))
	}
	t.Logf("choice_consistency fence=%d/%d helper=%d/%d parity=100%%", fenceMatched, len(corpus), helperMatched, len(corpus))
}

func BenchmarkResolveReplyTailChoiceFence(b *testing.B) {
	sample := "We evaluated both migration paths.\n```choices\n" +
		`{"summary":"Two options ready.","question":"Which path?","options":[{"label":"Path A","send":"Take Path A","recommended":true},{"label":"Path B","send":"Take Path B"}]}` +
		"\n```\n\n:followup[run tests]"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		tail := ResolveReplyTail(sample)
		if tail.Choices == nil || tail.Followup != "" {
			b.Fatal("unexpected parse result")
		}
	}
}
