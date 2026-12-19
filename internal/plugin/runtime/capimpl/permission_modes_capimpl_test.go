// permission_modes_capimpl_test.go 覆盖插件能力在三档权限下的正向行为：完全访问不出卡直接执行，
// 帮我批准不出卡、普通操作放行、风险与红线自动拦下并把工具卡改成「已拦下」，拍档文件夹任何档位直接写。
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

// countingApprover 记录审批卡次数；三档正向用例里它一次都不该被调用。
func countingApprover(calls *atomic.Int32) agent.Approver {
	return func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		calls.Add(1)
		return agent.DecisionAllowOnce, nil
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

	// 1. 完全访问：写 Plume 数据目录、强制人审的确认、提权命令与读数据目录密钥的红线命令都直接执行，一张审批卡都不出。
	var fullCalls atomic.Int32
	runWithAgentToolContext(t, fx.scope, agent.PermissionFull, false, countingApprover(&fullCalls), nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)

		dataTarget := filepath.Join(fx.dataDir, "full-plugin.json")
		if err := commitNewFile(ctx, t, r, caller, tc, dataTarget, `{"full":true}`); err != nil {
			t.Fatalf("full DataDir commit should succeed: %v", err)
		}
		if got, err := os.ReadFile(dataTarget); err != nil || string(got) != `{"full":true}` {
			t.Fatalf("full DataDir commit not written: %q err=%v", got, err)
		}
		res, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "删除远端分支", ForceHuman: true, Reason: "插件要求人工确认",
		})
		if err != nil || res.Decision != pluginapi.ApproveDecisionAutoAllowed {
			t.Fatalf("full ForceHuman confirm should auto-allow: res=%+v err=%v", res, err)
		}
		if out, err := invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessEscalate, "echo plume-full-escalate"); err != nil || !strings.Contains(out.Stdout, "plume-full-escalate") {
			t.Fatalf("full process.escalate should run: out=%+v err=%v", out, err)
		}
		if out, err := invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessExec, secretsCat); err != nil || !strings.Contains(out.Stdout, `"token"`) {
			t.Fatalf("full red-line process.exec should run: out=%+v err=%v", out, err)
		}
	})
	if fullCalls.Load() != 0 {
		t.Fatalf("full must never show an approval card, got %d", fullCalls.Load())
	}

	// 2. 帮我批准：普通确认与普通提权直接执行；强制人审、有风险的提权、读数据目录密钥与写数据目录自动拦下，一张审批卡都不出。
	var autoCalls atomic.Int32
	runWithAgentToolContext(t, fx.scope, agent.PermissionAuto, false, countingApprover(&autoCalls), nil, func(ctx context.Context, tc *agent.ToolContext) {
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
			t.Fatalf("auto ForceHuman confirm must be blocked with reason: res=%+v err=%v", res, err)
		}

		if out, err := invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessEscalate, "echo plume-auto-escalate"); err != nil || !strings.Contains(out.Stdout, "plume-auto-escalate") {
			t.Fatalf("auto plain process.escalate should run: out=%+v err=%v", out, err)
		}
		_, err = invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessEscalate, forcePush)
		pe := assertPluginErrCode(t, err, pluginapi.CodePermissionDenied)
		wantPush := approval.EvaluateBash(tc.Scope, forcePush, approval.PermissionAuto, false, true, "")
		if !wantPush.Blocked || pe.Message != approval.BlockedMessage(wantPush.Reason) {
			t.Fatalf("auto force push escalate must be blocked with reason: msg=%q want=%+v", pe.Message, wantPush)
		}
		_, err = invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessExec, secretsCat)
		if pe := assertPluginErrCode(t, err, pluginapi.CodePermissionDenied); !strings.HasPrefix(pe.Message, locales.ToolSummaryBlocked("")) {
			t.Fatalf("auto red-line process.exec must be blocked: %q", pe.Message)
		}

		dataTarget := filepath.Join(fx.dataDir, "auto-plugin.json")
		assertPluginErrCode(t, commitNewFile(ctx, t, r, caller, tc, dataTarget, `{"auto":true}`), pluginapi.CodePermissionDenied)
		if _, err := os.Stat(dataTarget); !os.IsNotExist(err) {
			t.Fatalf("auto DataDir commit must not create file: err=%v", err)
		}
		wsTarget := filepath.Join(fx.ws, "auto-notes.txt")
		if err := commitNewFile(ctx, t, r, caller, tc, wsTarget, "auto-ok"); err != nil {
			t.Fatalf("auto workspace commit should succeed: %v", err)
		}
	})
	if autoCalls.Load() != 0 {
		t.Fatalf("auto must never show an approval card, got %d", autoCalls.Load())
	}
}

// permProbeTool 与 singleCallModel 发起的工具调用同名，执行体返回真实 ToolOutput，用来观察 RunSingleTool 对工具卡的改写。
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

// runPluginToolTurn 跑一轮真实对话，返回工具卡最终结果（含「帮我批准」拦下后的改写）。
func runPluginToolTurn(t *testing.T, scope workspace.Scope, perm agent.PermissionMode, approver agent.Approver, run func(ctx context.Context, tc *agent.ToolContext) agent.ToolOutput) llm.Content {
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

func TestPluginAutoBlockRewritesToolCard(t *testing.T) {
	fx := newApprovalFixture(t)
	caller := capgate.CallerIdentity{PluginID: "com.example.permcard", InstanceGen: 8}
	r := New(Config{DataDir: fx.dataDir})
	forcePush := "git push --force origin main"
	var calls atomic.Int32

	// 插件把能力调用的失败原样当工具错误返回；宿主须按「帮我批准」记下的原因把工具卡改成「已拦下：…」。
	confirmProbe := func(ctx context.Context, tc *agent.ToolContext) agent.ToolOutput {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)
		res, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "删除远端分支", ForceHuman: true, Reason: "插件要求人工确认",
		})
		if err != nil || !res.IsApproved() {
			return agent.ToolOutput{IsError: true, Content: "plugin failed: " + res.Reason}
		}
		return agent.ToolOutput{Content: "plugin ran"}
	}
	escalateProbe := func(ctx context.Context, tc *agent.ToolContext) agent.ToolOutput {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)
		if _, err := invokeExec(ctx, t, r, caller, tc, pluginapi.CapProcessEscalate, forcePush); err != nil {
			return agent.ToolOutput{IsError: true, Content: "plugin failed: " + err.Error()}
		}
		return agent.ToolOutput{Content: "plugin ran"}
	}

	// 1. 帮我批准：强制人审的插件确认被拦下，工具卡显示「已拦下：插件要求人工确认」。
	done := runPluginToolTurn(t, fx.scope, agent.PermissionAuto, countingApprover(&calls), confirmProbe)
	if !done.IsError || done.Status != "denied" || done.Summary != approval.BlockedSummary("插件要求人工确认") || done.Result != approval.BlockedMessage("插件要求人工确认") {
		t.Fatalf("auto blocked plugin confirm card unexpected: %+v", done)
	}

	// 2. 帮我批准：有风险的插件提权命令被拦下，工具卡显示风险原因。
	pushReason := approval.EvaluateBash(fx.scope, forcePush, approval.PermissionAuto, false, true, "").Reason
	done = runPluginToolTurn(t, fx.scope, agent.PermissionAuto, countingApprover(&calls), escalateProbe)
	if !done.IsError || done.Status != "denied" || done.Summary != approval.BlockedSummary(pushReason) || done.Result != approval.BlockedMessage(pushReason) {
		t.Fatalf("auto blocked plugin escalate card unexpected: %+v (reason %q)", done, pushReason)
	}

	// 3. 完全访问：同样的强制人审确认直接放行，工具照常完成。
	done = runPluginToolTurn(t, fx.scope, agent.PermissionFull, countingApprover(&calls), confirmProbe)
	if done.IsError || done.Status == "denied" || done.Result != "plugin ran" {
		t.Fatalf("full plugin confirm should run: %+v", done)
	}
	if calls.Load() != 0 {
		t.Fatalf("auto/full must never show an approval card, got %d", calls.Load())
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
	for _, perm := range []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull} {
		var calls atomic.Int32
		target := filepath.Join(botsRoot, "partner-1", "notes-"+string(perm)+".md")
		runWithAgentToolContext(t, scope, perm, false, countingApprover(&calls), nil, func(ctx context.Context, tc *agent.ToolContext) {
			r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
			defer r.UnbindCall(tc.CallID)
			if err := commitNewFile(ctx, t, r, caller, tc, target, "partner notes"); err != nil {
				t.Fatalf("%s partner folder commit should succeed: %v", perm, err)
			}
		})
		if got, err := os.ReadFile(target); err != nil || string(got) != "partner notes" {
			t.Fatalf("%s partner folder commit not written: %q err=%v", perm, got, err)
		}
		if calls.Load() != 0 {
			t.Fatalf("%s partner folder commit must not show an approval card, got %d", perm, calls.Load())
		}
	}
}
