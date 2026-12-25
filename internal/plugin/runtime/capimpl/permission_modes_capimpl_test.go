// permission_modes_capimpl_test.go 覆盖插件能力在三档权限与交互/无人值守值守轴下的正向行为：
// 完全访问（bypass）直通非自保护红线（写 DataDir 仍须人审），帮我批准在交互态按需出卡、无人值守自动拦下，拍档临时目录三档直接写。
package capimpl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
	"plume/internal/plugin/harness"
	"plume/internal/plugin/host/capgate"
)

func countingApprover(calls *atomic.Int32) agent.Approver {
	return func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		calls.Add(1)
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	}
}

func invokeExec(ctx context.Context, t *testing.T, r *Router, caller capgate.CallerIdentity, tc *agent.ToolContext, capability pluginapi.Capability, cmd string) (execResult, error) {
	t.Helper()
	action := "exec"
	if capability == pluginapi.CapProcessEscalate {
		action = "escalate"
	}
	raw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: capability, Action: action, CallID: tc.CallID, SessionID: tc.SessionID,
		Payload: mustRaw(t, execRequest{Command: cmd}),
	})
	if err != nil {
		return execResult{}, err
	}
	var out execResult
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal execResult: %v raw=%s", err, raw)
	}
	return out, nil
}

func commitNewFile(ctx context.Context, t *testing.T, r *Router, caller capgate.CallerIdentity, tc *agent.ToolContext, path, content string) error {
	t.Helper()
	_, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: tc.CallID,
		Payload: mustRaw(t, FileCommitRequest{Path: path, Content: content, Create: true}),
	})
	return err
}

func TestPluginApprovalsFollowPermissionModes(t *testing.T) {
	fx := newApprovalFixture(t)
	caller := capgate.CallerIdentity{PluginID: "com.example.permmodes", InstanceGen: 7}
	r := New(Config{DataDir: fx.dataDir})
	secretsCat := "cat " + filepath.Join(fx.dataDir, "secrets.json")
	forcePush := "git push --force origin main"

	// 1. 完全访问（bypass）：ForceHuman 确认、提权命令与读数据目录密钥均直通不弹卡；
	// 唯独写入非临时区 Plume DataDir 命中 Scheme B BypassNonExempt，必须弹卡确认。
	var bypassCalls atomic.Int32
	runWithAgentToolContext(t, fx.scope, agent.PermissionBypass, false, countingApprover(&bypassCalls), nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)

		res, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "删除远端分支", ForceHuman: true, Reason: "插件要求人工确认",
		})
		if err != nil || res.Decision != pluginapi.ApproveDecisionAutoAllowed {
			t.Fatalf("bypass ForceHuman confirm should auto-allow: res=%+v err=%v", res, err)
		}
		if out, err := invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessEscalate, "echo plume-bypass-escalate"); err != nil || !strings.Contains(out.Stdout, "plume-bypass-escalate") {
			t.Fatalf("bypass process.escalate should run: out=%+v err=%v", out, err)
		}
		if out, err := invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessExec, secretsCat); err != nil || !strings.Contains(out.Stdout, `"token"`) {
			t.Fatalf("bypass red-line read process.exec should run: out=%+v err=%v", out, err)
		}
		if bypassCalls.Load() != 0 {
			t.Fatalf("bypass non-redline ops must trigger 0 approval cards, got %d", bypassCalls.Load())
		}

		dataTarget := filepath.Join(fx.dataDir, "bypass-plugin.json")
		if err := commitNewFile(ctx, t, r, caller, tc, dataTarget, `{"bypass":true}`); err != nil {
			t.Fatalf("approved bypass DataDir commit should succeed: %v", err)
		}
		if bypassCalls.Load() != 1 {
			t.Fatalf("bypass DataDir write must trigger 1 BypassNonExempt approval card, got %d", bypassCalls.Load())
		}
		if got, err := os.ReadFile(dataTarget); err != nil || string(got) != `{"bypass":true}` {
			t.Fatalf("approved DataDir commit not written: %q err=%v", got, err)
		}
	})

	// 2. 帮我批准 + 无人值守（Unattended）：普通确认与普通提权直接执行；强制人审、高危提权、读数据目录密钥与写数据目录自动拦下（0 弹卡）。
	var autoUnattCalls atomic.Int32
	runWithAgentToolContextAttendance(t, fx.scope, agent.PermissionAuto, approval.AttendanceUnattended, false, countingApprover(&autoUnattCalls), nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)

		res, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "整理导入顺序",
		})
		if err != nil || res.Decision != pluginapi.ApproveDecisionAutoAllowed {
			t.Fatalf("auto ordinary confirm should auto-allow: res=%+v err=%v", res, err)
		}
		res, err = invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "删除远端分支", ForceHuman: true, Reason: "插件要求人工确认",
		})
		if err != nil || res.Decision != pluginapi.ApproveDecisionPolicyDeny || res.Reason != approval.BlockedMessage("插件要求人工确认") {
			t.Fatalf("unattended auto ForceHuman confirm must be blocked with reason: res=%+v err=%v", res, err)
		}

		if out, err := invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessEscalate, "echo plume-auto-escalate"); err != nil || !strings.Contains(out.Stdout, "plume-auto-escalate") {
			t.Fatalf("auto plain process.escalate should run: out=%+v err=%v", out, err)
		}
		_, err = invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessEscalate, forcePush)
		pe := assertPluginErrCode(t, err, pluginapi.CodePermissionDenied)
		wantPush := approval.EvaluateBash(tc.Scope, forcePush, approval.PermissionAuto, false, true, "")
		if !wantPush.NeedAsk || pe.Message != approval.BlockedMessage(wantPush.Reason) {
			t.Fatalf("unattended auto force push escalate must be blocked with reason: msg=%q want=%+v", pe.Message, wantPush)
		}
		_, err = invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessExec, secretsCat)
		if pe := assertPluginErrCode(t, err, pluginapi.CodePermissionDenied); !strings.HasPrefix(pe.Message, locales.ToolSummaryBlocked("")) {
			t.Fatalf("unattended auto red-line process.exec must be blocked: %q", pe.Message)
		}

		dataTarget := filepath.Join(fx.dataDir, "auto-plugin.json")
		assertPluginErrCode(t, commitNewFile(ctx, t, r, caller, tc, dataTarget, `{"auto":true}`), pluginapi.CodePermissionDenied)
		if _, err := os.Stat(dataTarget); !os.IsNotExist(err) {
			t.Fatalf("unattended auto DataDir commit must not create file: err=%v", err)
		}
		wsTarget := filepath.Join(fx.ws, "auto-notes.txt")
		if err := commitNewFile(ctx, t, r, caller, tc, wsTarget, "auto-ok"); err != nil {
			t.Fatalf("auto workspace commit should succeed: %v", err)
		}
	})
	if autoUnattCalls.Load() != 0 {
		t.Fatalf("unattended auto must never show an approval card, got %d", autoUnattCalls.Load())
	}

	// 3. 帮我批准 + 交互值守（Interactive）：高危 ForceHuman 确认正常弹卡，人工批准后放行。
	var autoIntCalls atomic.Int32
	runWithAgentToolContext(t, fx.scope, agent.PermissionAuto, false, countingApprover(&autoIntCalls), nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)

		res, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "删除远端分支", ForceHuman: true, Reason: "插件要求人工确认",
		})
		if err != nil || res.Decision != pluginapi.ApproveDecisionAllowOnce || autoIntCalls.Load() != 1 {
			t.Fatalf("interactive auto ForceHuman confirm must prompt human card once, res=%+v calls=%d err=%v", res, autoIntCalls.Load(), err)
		}
	})
}

type permProbeTool struct {
	run func(ctx context.Context, tc *agent.ToolContext) agent.ToolOutput
}

func (permProbeTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: "capimpl_probe", Description: "permission probe"}
}
func (permProbeTool) ReadOnly() bool { return true }
func (p permProbeTool) Execute(ctx context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return p.run(ctx, tc)
}

func runPluginToolTurn(t *testing.T, scope workspace.Scope, perm agent.PermissionMode, attendance approval.Attendance, approver agent.Approver, run func(ctx context.Context, tc *agent.ToolContext) agent.ToolOutput) llm.Content {
	t.Helper()
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer store.Close()
	sess, err := store.CreateInProject(ctx, "proj-perm", scope.CWD)
	if err != nil {
		t.Fatalf("CreateInProject: %v", err)
	}
	reg := agent.NewRegistry()
	reg.RegisterTool(permProbeTool{run: run})
	var done llm.Content
	_, err = harness.NewDefaultHarness(agent.NewKernel(store, reg)).RunTurn(ctx, &singleCallModel{}, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "run probe",
		Scope:      scope,
		Permission: perm,
		Attendance: attendance,
		Approver:   approver,
	}, agent.TurnCallbacks{OnToolDone: func(_ llm.Content, res llm.Content) { done = res }})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if done.ToolUseID == "" {
		t.Fatal("probe tool result was not reported")
	}
	return done
}

func TestPluginUnattendedAutoBlockAndBypassTurn(t *testing.T) {
	fx := newApprovalFixture(t)
	caller := capgate.CallerIdentity{PluginID: "com.example.permcard", InstanceGen: 8}
	r := New(Config{DataDir: fx.dataDir})
	forcePush := "git push --force origin main"
	var calls atomic.Int32

	confirmProbe := func(ctx context.Context, tc *agent.ToolContext) agent.ToolOutput {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)
		res, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "删除远端分支", ForceHuman: true, Reason: "插件要求人工确认",
		})
		if err != nil || !res.IsApproved() {
			return agent.ToolOutput{IsError: true, Status: "denied", Content: res.Reason}
		}
		return agent.ToolOutput{Content: "plugin ran"}
	}
	escalateProbe := func(ctx context.Context, tc *agent.ToolContext) agent.ToolOutput {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)
		if _, err := invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessEscalate, forcePush); err != nil {
			return agent.ToolOutput{IsError: true, Status: "denied", Content: err.Error()}
		}
		return agent.ToolOutput{Content: "plugin ran"}
	}

	// 1. 帮我批准 + 无人值守：强制人审确认与高危提权均由审批闸门返回 SourceAutoBlocked 拦下。
	done := runPluginToolTurn(t, fx.scope, agent.PermissionAuto, approval.AttendanceUnattended, countingApprover(&calls), confirmProbe)
	if !done.IsError || done.Status != "denied" || done.Result != approval.BlockedMessage("插件要求人工确认") {
		t.Fatalf("unattended auto blocked plugin confirm unexpected: %+v", done)
	}

	pushReason := approval.EvaluateBash(fx.scope, forcePush, approval.PermissionAuto, false, true, "").Reason
	done = runPluginToolTurn(t, fx.scope, agent.PermissionAuto, approval.AttendanceUnattended, countingApprover(&calls), escalateProbe)
	if !done.IsError || done.Status != "denied" || !strings.Contains(done.Result, approval.BlockedMessage(pushReason)) {
		t.Fatalf("unattended auto blocked plugin escalate unexpected: %+v (reason %q)", done, pushReason)
	}

	// 2. 完全访问（bypass）：同样的强制人审确认直接放行，工具照常完成。
	done = runPluginToolTurn(t, fx.scope, agent.PermissionBypass, approval.AttendanceInteractive, countingApprover(&calls), confirmProbe)
	if done.IsError || done.Status == "denied" || done.Result != "plugin ran" {
		t.Fatalf("bypass plugin confirm should run: %+v", done)
	}
	if calls.Load() != 0 {
		t.Fatalf("unattended auto / bypass non-redline must trigger 0 cards, got %d", calls.Load())
	}
}

func TestPluginPartnerFolderWritesInEveryMode(t *testing.T) {
	fx := newApprovalFixture(t)
	caller := capgate.CallerIdentity{PluginID: "com.example.partner", InstanceGen: 9}
	r := New(Config{DataDir: fx.dataDir})
	botsRoot := filepath.Join(fx.dataDir, "bots")
	scope := fx.scope
	scope.ScratchDirs = append(append([]string{}, fx.scope.ScratchDirs...), botsRoot)

	// 拍档文件夹在 <DataDir>/bots 下但属于临时目录：三档都直接写，不问不拦。
	for _, perm := range []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionBypass} {
		var calls atomic.Int32
		target := filepath.Join(botsRoot, "partner-1", "notes-"+string(perm)+".md")
		runWithAgentToolContext(t, scope, perm, false, countingApprover(&calls), nil, func(ctx context.Context, tc *agent.ToolContext) {
			r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
			defer r.UnbindCall(tc.CallID)
			if err := commitNewFile(ctx, t, r, caller, tc, target, "partner notes"); err != nil {
				t.Fatalf("%s partner folder commit should succeed: %v", perm, err)
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != "partner notes" {
				t.Fatalf("%s partner folder commit not written: %q err=%v", perm, got, err)
			}
		})
		if calls.Load() != 0 {
			t.Fatalf("%s partner folder write must trigger 0 approvals, got %d", perm, calls.Load())
		}
	}
}
