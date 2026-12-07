// e2e_v21_codex_procstdio_test.go 提供 Codex 纯 Go 原生插件的跨层真实 OS 沙箱端到端闭环测试：
// 贯通真实 Go 宿主（Runtime）↔ 真实 OS 沙箱内 plugins/com.plumeai.codex ↔ 真实 procstdio ↔ Mock codex CLI，
// 验证模型/技能发现、原生设置页与侧栏配额表盘、上下文/MCP/图片透传、审批、插话、compact、title、ResetSession 及零残留进程。
package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/runtime/capext"
	pluginsandbox "plume/internal/plugin/sandbox"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	e2eV21CodexPluginID = "com.plumeai.codex"
	e2eV21CodexEngineID = "codex"
)

func buildE2EV21MockCodexScript(t *testing.T, nodeRealPath, pidsLogPath, traceLogPath string) []byte {
	t.Helper()
	pidsLit, _ := json.Marshal(pidsLogPath)
	traceLit, _ := json.Marshal(traceLogPath)
	body := fmt.Sprintf(`#!%s
"use strict";
const fs = require("fs");
const PIDS_LOG = %s;
const TRACE_LOG = %s;
try { fs.appendFileSync(PIDS_LOG, String(process.pid) + "\n"); } catch (_) {}
const trace = (rec) => { try { fs.appendFileSync(TRACE_LOG, JSON.stringify(rec) + "\n"); } catch (_) {} };
const args = process.argv.slice(2);
if (args.includes("--version")) {
  process.stdout.write("codex-cli 0.174.0\n");
  process.exit(0);
}
const send = (obj) => process.stdout.write(JSON.stringify(obj) + "\n");
const ok = (id, result) => send({ jsonrpc: "2.0", id, result });
const notif = (method, params) => send({ jsonrpc: "2.0", method, params });

let nextThr = 0;
let nextTurn = 0;
let pendingApprovalResolve = null;
let heldTurn = null;

async function handle(msg) {
  if (!msg || typeof msg !== "object") return;
  if (msg.id !== undefined && !msg.method) {
    if (pendingApprovalResolve) { const fn = pendingApprovalResolve; pendingApprovalResolve = null; fn(msg.result || {}); }
    return;
  }
  const { id, method, params = {} } = msg;
  if (method === "initialize") {
    return ok(id, { userAgent: "codex-app-server/0.174.0", codexHome: "/tmp/codex-home" });
  }
  if (method === "initialized") return;
  if (method === "model/list") {
    return ok(id, {
      data: [{
        id: "gpt-5-codex", model: "gpt-5-codex", displayName: "GPT-5 Codex",
        contextWindow: 200000, defaultReasoningEffort: "medium",
        supportedReasoningEfforts: ["low", "medium", "high"], inputModalities: ["text", "image"]
      }]
    });
  }
  if (method === "skills/list") {
    return ok(id, {
      data: [{ cwd: "/repo", skills: [{ name: "review-pr", description: "Review PR diff", enabled: true }] }]
    });
  }
  if (method === "account/rateLimits/read") {
    return ok(id, {
      rateLimits: {
        planType: "pro",
        primary: { usedPercent: 20, windowDurationMins: 300, resetsAt: Math.floor(Date.now() / 1000) + 3600 },
        secondary: { usedPercent: 35, windowDurationMins: 10080, resetsAt: Math.floor(Date.now() / 1000) + 86400 }
      }
    });
  }
  if (method === "thread/start") {
    nextThr++;
    const tid = params.ephemeral ? ("thr-eph-" + nextThr) : ("thr-" + nextThr);
    trace({ event: "thread/start", threadId: tid, ephemeral: !!params.ephemeral, devInstr: params.developerInstructions || "", hasMcp: !!(params.config && params.config["mcp_servers.plume"]) });
    return ok(id, { thread: { id: tid, model: params.model || "gpt-5-codex" } });
  }
  if (method === "thread/resume") {
    trace({ event: "thread/resume", threadId: params.threadId || "", devInstr: params.developerInstructions || "" });
    return ok(id, { thread: { id: params.threadId || "thr-1", model: params.model || "gpt-5-codex" } });
  }
  if (method === "thread/unsubscribe") {
    trace({ event: "thread/unsubscribe", threadId: params.threadId || "" });
    return ok(id, {});
  }
  if (method === "thread/compact/start") {
    const tid = params.threadId || "";
    trace({ event: "thread/compact/start", threadId: tid });
    ok(id, {});
    notif("thread/tokenUsage/updated", { threadId: tid, tokenUsage: { modelContextWindow: 200000, last: { totalTokens: 6400 } } });
    notif("thread/compacted", { threadId: tid, turnId: "cmp-1" });
    return;
  }
  if (method === "turn/start") {
    nextTurn++;
    const turnId = "ct-" + nextTurn;
    const tid = params.threadId || "thr-1";
    const inputs = Array.isArray(params.input) ? params.input : [];
    const text = (inputs.find((x) => x && x.type === "text") || {}).text || "";
    const hasImg = inputs.some((x) => x && (x.type === "image" || x.type === "localImage"));
    trace({ event: "turn/start", threadId: tid, turnId, text, hasImg });
    ok(id, { turn: { id: turnId } });
    notif("turn/started", { threadId: tid, turn: { id: turnId } });

    if (tid.startsWith("thr-eph-")) {
      notif("item/agentMessage/delta", { threadId: tid, turnId, itemId: "m-t", delta: "标题：「Codex 端到端闭环」" });
      notif("turn/completed", { threadId: tid, turn: { id: turnId, status: "completed" } });
      return;
    }
    if (text.includes("turn-approve")) {
      const approval = await new Promise((resolve) => {
        pendingApprovalResolve = resolve;
        send({
          jsonrpc: "2.0", id: "srv-cmd-1",
          method: "item/commandExecution/requestApproval",
          params: { threadId: tid, turnId, command: "ls -la", cwd: params.cwd || "/repo", reason: "inspect files" }
        });
      });
      notif("item/agentMessage/delta", { threadId: tid, turnId, itemId: "m-1", delta: "approved:" + String(approval.decision || "") + ":img=" + String(hasImg) });
      notif("turn/completed", { threadId: tid, turn: { id: turnId, status: "completed" } });
      return;
    }
    if (text.includes("turn-steer")) {
      heldTurn = { tid, turnId };
      notif("item/agentMessage/delta", { threadId: tid, turnId, itemId: "m-s", delta: "holding:" });
      return;
    }
    notif("item/agentMessage/delta", { threadId: tid, turnId, itemId: "m-g", delta: "reply:" + tid });
    notif("turn/completed", { threadId: tid, turn: { id: turnId, status: "completed" } });
    return;
  }
  if (method === "turn/steer") {
    const tid = params.threadId || (heldTurn && heldTurn.tid) || "thr-1";
    const turnId = params.expectedTurnId || (heldTurn && heldTurn.turnId) || "ct-1";
    const inputs = Array.isArray(params.input) ? params.input : [];
    const steerText = (inputs[0] && inputs[0].text) || "";
    ok(id, { turnId });
    notif("item/agentMessage/delta", { threadId: tid, turnId, itemId: "m-s", delta: "steered:" + steerText });
    notif("turn/completed", { threadId: tid, turn: { id: turnId, status: "completed" } });
    heldTurn = null;
    return;
  }
  if (id !== undefined) send({ jsonrpc: "2.0", id, error: { code: -32601, message: "method not found: " + String(method || "") } });
}

let buf = "";
process.stdin.setEncoding("utf8");
process.stdin.on("data", (c) => { buf += c; for (let i = buf.indexOf("\n"); i >= 0; i = buf.indexOf("\n")) { const l = buf.slice(0, i).trim(); buf = buf.slice(i + 1); if (l) try { void handle(JSON.parse(l)); } catch (_) {} } });
process.stdin.on("end", () => process.exit(0));
`, nodeRealPath, string(pidsLit), string(traceLit))
	return []byte(body)
}

func e2eV21CopyCodexPlugin(t *testing.T, dataDir string) string {
	t.Helper()
	wd, err := os.Getwd()
	e2eMust(t, err, "getwd")
	srcRoot := filepath.Join(filepath.Clean(filepath.Join(wd, "..", "..", "..")), "plugins", e2eV21CodexPluginID)
	if _, statErr := os.Stat(filepath.Join(srcRoot, "manifest.json")); errors.Is(statErr, os.ErrNotExist) {
		t.Skipf("bundled plugin %s not present at %s; skipping codex real sandbox E2E test", e2eV21CodexPluginID, srcRoot)
	}
	dstRoot := filepath.Join(dataDir, "local-plugins", e2eV21CodexPluginID)
	rawManifest, err := os.ReadFile(filepath.Join(srcRoot, "manifest.json"))
	e2eMust(t, err, "read codex manifest.json")
	manifest, err := pluginapi.ParseManifest(rawManifest)
	e2eMust(t, err, "parse codex manifest.json")

	target := runtime.GOOS + "-" + runtime.GOARCH
	artRel := "bin/" + target + "/plugin"
	if runtime.GOOS == "windows" {
		artRel += ".exe"
	}
	dstBin := filepath.Join(dstRoot, filepath.FromSlash(artRel))
	e2eMust(t, os.MkdirAll(filepath.Dir(dstBin), 0o700), "mkdir codex plugin bin dir")

	buildCmd := exec.Command("go", "build", "-o", dstBin, ".")
	buildCmd.Dir = srcRoot
	buildCmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, berr := buildCmd.CombinedOutput(); berr != nil {
		t.Fatalf("go build pure Go %s failed: %v\n%s", e2eV21CodexPluginID, berr, string(out))
	}
	binBytes, err := os.ReadFile(dstBin)
	e2eMust(t, err, "read built codex plugin binary")
	binSHA := e2eSHA256Hex(binBytes)

	manifest.Artifacts = map[string]pluginapi.Artifact{
		target: {Path: artRel, SHA256: binSHA, Size: int64(len(binBytes))},
	}
	updatedManifest, err := json.MarshalIndent(manifest, "", "  ")
	e2eMust(t, err, "marshal updated codex manifest")
	e2eWriteFile(t, filepath.Join(dstRoot, "manifest.json"), append(updatedManifest, '\n'), 0o600)
	return binSHA
}

func TestE2EV21CodexProcStdioRealSandboxFullFlow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock codex script runs on darwin/linux")
	}
	nodeSrc, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node binary not available in PATH: %v", err)
	}
	nodeSrcReal, err := filepath.EvalSymlinks(nodeSrc)
	e2eMust(t, err, "resolve host node path")

	dataDir, workDir, logDir, binDir := e2eEvalDir(t.TempDir()), e2eEvalDir(t.TempDir()), e2eEvalDir(t.TempDir()), e2eEvalDir(t.TempDir())
	stagingDir, pidsLogPath, traceLogPath := filepath.Join(dataDir, ".plugin-staging"), filepath.Join(logDir, "pids.log"), filepath.Join(logDir, "trace.jsonl")
	binSHA, mockCodexPath := e2eV21CopyCodexPlugin(t, dataDir), filepath.Join(binDir, "codex")
	e2eWriteFile(t, mockCodexPath, buildE2EV21MockCodexScript(t, nodeSrcReal, pidsLogPath, traceLogPath), 0o755)
	// 准备 media://_session/sample.png 供 media.rw 沙箱读图验证。
	e2eWriteFile(t, filepath.Join(dataDir, "session-media", "sample.png"), []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, 0o600)

	defaultSB := pluginsandbox.DefaultLauncher()
	launcher := &e2eTrackedLauncher{stagingRoot: filepath.Clean(stagingDir), wantHash: binSHA}
	if defaultSB.Available() {
		launcher = &e2eTrackedLauncher{base: defaultSB}
	}

	var (
		surfMu   sync.Mutex
		surfaces []pluginsurface.Surface
	)
	rt := NewWithConfig(pluginhost.Config{
		DataDir: dataDir, PluginRoots: DefaultPluginRoots(dataDir), StagingDir: stagingDir,
		Launcher: launcher, HostAPI: pluginapi.HostAPIRange,
	}, func(fn func()) { fn() })
	rt.Attach(func(items []pluginsurface.Surface) {
		surfMu.Lock()
		surfaces = append([]pluginsurface.Surface(nil), items...)
		surfMu.Unlock()
	})
	rt.BindExtendedCapabilities(capext.Deps{
		DataDir:  dataDir,
		MediaOps: e2eSessionMediaOps{sessionMediaDir: filepath.Join(dataDir, "session-media")},
	})
	t.Cleanup(func() { _ = rt.Close(context.Background()); launcher.assertZeroResidual(t) })

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync")
	if entry, ok := e2eFindEntry(rt, e2eV21CodexPluginID); !ok || !entry.LocalTrustPending || entry.Status != pluginhost.StatusDisabled {
		t.Fatalf("expected codex local trust quarantine before approval, got ok=%v entry=%+v", ok, entry)
	}
	e2eMust(t, rt.ApproveLocalTrust(ctx, e2eV21CodexPluginID, false), "ApproveLocalTrust codex")

	// 1. 配置 overridePath 指向 mock codex，挂载 native_settings 与 rail_meter 并校验模型、技能与配额。
	saveArgs, _ := json.Marshal(map[string]any{"overridePath": mockCodexPath})
	saveResp, err := rt.InvokeUIRPC(ctx, e2eV21CodexPluginID, pluginapi.UIRPCRequest{
		SurfaceID: "codex-settings", Method: "codex.saveSettings", Args: saveArgs,
	})
	e2eMust(t, err, "ui.rpc codex.saveSettings")
	var saveOut struct {
		OK bool `json:"ok"`
	}
	e2eMust(t, json.Unmarshal(saveResp.Result, &saveOut), "decode codex.saveSettings")
	if !saveOut.OK {
		t.Fatalf("codex saveSettings failed: %s", string(saveResp.Result))
	}

	_, err = rt.MountUI(ctx, e2eV21CodexPluginID, pluginapi.UIMountRequest{
		SurfaceID: "ext:com.plumeai.codex:codex-settings", SlotID: "codex-settings", Kind: pluginapi.UISlotNativeSettings,
	})
	e2eMust(t, err, "MountUI native_settings")
	_, err = rt.MountUI(ctx, e2eV21CodexPluginID, pluginapi.UIMountRequest{
		SurfaceID: "ext:com.plumeai.codex:codex-quota", SlotID: "codex-quota", Kind: pluginapi.UISlotRailMeter,
	})
	e2eMust(t, err, "MountUI rail_meter")
	_, err = rt.InvokeUIRPC(ctx, e2eV21CodexPluginID, pluginapi.UIRPCRequest{
		SurfaceID: "codex-settings", Method: "codex.readRateLimits", Args: json.RawMessage(`{}`),
	})
	e2eMust(t, err, "ui.rpc codex.readRateLimits")
	e2eWaitUntil(t, 5*time.Second, "codex native_settings and rail_meter published", func() bool {
		surfMu.Lock()
		defer surfMu.Unlock()
		var hasSettings, hasMeter bool
		for _, s := range surfaces {
			if s.Owner != e2eV21CodexPluginID || len(s.Document.Nodes) == 0 {
				continue
			}
			if s.Document.Slot == uischema.SlotNativeSettings {
				hasSettings = true
			}
			if s.Document.Slot == uischema.SlotRailMeter {
				hasMeter = true
			}
		}
		return hasSettings && hasMeter
	})

	provs := rt.EngineHub().ListEngineProviders(ctx)
	if len(provs) != 1 || provs[0].Route != llm.ProviderRoutePluginEngine || provs[0].ManagedBy != e2eV21CodexPluginID {
		t.Fatalf("unexpected codex providers: %+v", provs)
	}
	cmds := rt.EngineSlashCommands(provs[0].ID, provs[0].ManagedBy)
	if len(cmds) != 1 || cmds[0].Name != "review-pr" {
		t.Fatalf("expected codex skills/list command review-pr, got %+v", cmds)
	}

	// 2. 首轮：审批 + SystemPromptAppend + Briefing + MCPServers + media.rw 读图。
	var approvalCalled bool
	tc := &agent.ToolContext{
		SessionID: "sess-codex-e2e", TurnID: "turn-codex-1", CallID: "turn-codex-1", IsTopLevel: true,
		Scope: workspace.Scope{CWD: workDir}, Permission: agent.PermissionAuto,
	}
	tc.SetApprover(func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approvalCalled = true
		return agent.DecisionAllowOnce, nil
	})
	rt.BindTurnToolContext("turn-codex-1", tc)
	defer rt.UnbindTurnToolContext("turn-codex-1")

	out1, err := rt.RunEngineTurn(ctx, e2eV21CodexPluginID, EngineTurnInput{
		TurnID: "turn-codex-1", SessionID: "sess-codex-e2e", EngineID: e2eV21CodexEngineID,
		ModelID: "gpt-5-codex", Text: "turn-approve", CWD: workDir, PermissionMode: "auto",
		SystemPromptAppend: "Use concise Chinese.", Briefing: "[User] prior summary",
		MCPServers:  []EngineMCPServer{{Name: "plume", URL: "http://127.0.0.1:4123/mcp/s1", Headers: map[string]string{"Authorization": "Bearer secret"}}},
		Attachments: []EngineMediaRef{{Ref: "plume-media://_session/sample.png", MediaURI: "media://_session/sample.png", MIME: "image/png", Filename: "sample.png"}},
	}, nil)
	e2eMust(t, err, "RunEngineTurn turn 1")
	if !approvalCalled || !strings.Contains(out1.Text, "approved:accept:img=true") {
		t.Fatalf("unexpected turn 1 outcome: approval=%v out=%+v", approvalCalled, out1)
	}

	// 3. 次轮：运行中 SteerEngineTurn 实时插话。
	var (
		steerDoneCh = make(chan EngineTurnOutput, 1)
		steerErrCh  = make(chan error, 1)
		steerReady  = make(chan struct{})
		readyOnce   sync.Once
	)
	go func() {
		o, e := rt.RunEngineTurn(ctx, e2eV21CodexPluginID, EngineTurnInput{
			TurnID: "turn-codex-steer", SessionID: "sess-codex-e2e", EngineID: e2eV21CodexEngineID,
			ModelID: "gpt-5-codex", Text: "turn-steer", CWD: workDir, PermissionMode: "auto",
		}, func(ev EngineTurnEvent) {
			if ev.Kind == "text" && strings.Contains(ev.Text, "holding:") {
				readyOnce.Do(func() { close(steerReady) })
			}
		})
		if e != nil {
			steerErrCh <- e
			return
		}
		steerDoneCh <- o
	}()
	select {
	case <-steerReady:
	case <-ctx.Done():
		t.Fatal("timed out waiting for held codex turn")
	}
	accepted, msg, err := rt.SteerEngineTurn(ctx, e2eV21CodexPluginID, EngineTurnSteerInput{
		TurnID: "turn-codex-steer", SessionID: "sess-codex-e2e", EngineID: e2eV21CodexEngineID, Text: "pivot now",
	})
	e2eMust(t, err, "SteerEngineTurn")
	if !accepted {
		t.Fatalf("expected steer accepted=true, msg=%q", msg)
	}
	select {
	case e := <-steerErrCh:
		t.Fatalf("steered turn failed: %v", e)
	case o := <-steerDoneCh:
		if !strings.Contains(o.Text, "steered:pivot now") {
			t.Fatalf("expected steered text, got %+v", o)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for steered codex turn completion")
	}

	// 4. action="compact" 原生压缩。
	var sawCompact bool
	cmpOut, err := rt.RunEngineTurn(ctx, e2eV21CodexPluginID, EngineTurnInput{
		TurnID: "turn-codex-cmp", SessionID: "sess-codex-e2e", EngineID: e2eV21CodexEngineID,
		ModelID: "gpt-5-codex", Action: "compact", Text: "/compact", CWD: workDir, Continue: true,
	}, func(ev EngineTurnEvent) {
		if ev.Kind == "compaction" && ev.UsedTokens == 6400 && ev.WindowTokens == 200000 {
			sawCompact = true
		}
	})
	e2eMust(t, err, "RunEngineTurn compact")
	if !sawCompact || cmpOut.StopReason != "done" {
		t.Fatalf("expected compact event and done, saw=%v out=%+v", sawCompact, cmpOut)
	}

	// 5. action="title" 隔离 ephemeral 线程自动标题。
	var sawTitle string
	titleOut, err := rt.RunEngineTurn(ctx, e2eV21CodexPluginID, EngineTurnInput{
		TurnID: "turn-codex-title", SessionID: "sess-codex-e2e", EngineID: e2eV21CodexEngineID,
		ModelID: "gpt-5-codex", Action: "title", Text: "帮我完善 codex 插件", CWD: workDir, ReadOnly: true,
	}, func(ev EngineTurnEvent) {
		if ev.Kind == "session_title" {
			sawTitle = ev.Text
		}
	})
	e2eMust(t, err, "RunEngineTurn title")
	if sawTitle != "Codex 端到端闭环" || titleOut.Text != "Codex 端到端闭环" {
		t.Fatalf("unexpected title outcome: ev=%q out=%+v", sawTitle, titleOut)
	}

	// 6. ResetSession=true 强制开启新线程。
	resetOut, err := rt.RunEngineTurn(ctx, e2eV21CodexPluginID, EngineTurnInput{
		TurnID: "turn-codex-reset", SessionID: "sess-codex-e2e", EngineID: e2eV21CodexEngineID,
		ModelID: "gpt-5-codex", Text: "after reset", CWD: workDir, ResetSession: true,
	}, nil)
	e2eMust(t, err, "RunEngineTurn reset")
	if !strings.Contains(resetOut.Text, "reply:thr-") || strings.Contains(resetOut.Text, "reply:thr-1") {
		t.Fatalf("expected new thread after ResetSession, got %+v", resetOut)
	}

	// 7. 核对 trace 记录确保 developerInstructions、mcp_servers、ephemeral 与 compact 均准确落到 mock codex。
	rawTrace, err := os.ReadFile(traceLogPath)
	e2eMust(t, err, "read codex trace")
	traceStr := string(rawTrace)
	for _, needle := range []string{`"devInstr":"Use concise Chinese."`, `"hasMcp":true`, `"event":"thread/compact/start"`, `"ephemeral":true`, `"event":"thread/unsubscribe"`} {
		if !strings.Contains(traceStr, needle) {
			t.Fatalf("missing expected trace entry %s in:\n%s", needle, traceStr)
		}
	}

	// 8. 停用插件、关闭 Runtime 并验证 mock codex 与插件进程全部零残留。
	e2eMust(t, rt.SetPluginEnabled(ctx, e2eV21CodexPluginID, false), "SetPluginEnabled(false)")
	e2eWaitUntil(t, 5*time.Second, "codex procstdio active count zero after disable", func() bool {
		return rt.ProcStdio().ActiveCount(e2eV21CodexPluginID) == 0 && rt.Host().Stats().RunningProcs == 0
	})
	e2eMust(t, rt.Close(ctx), "rt.Close")
	launcher.assertZeroResidual(t)
	recordedPIDs := e2eV21ReadPIDs(t, pidsLogPath)
	if len(recordedPIDs) < 2 {
		t.Fatalf("expected at least 2 recorded mock codex PIDs (version + app-server), got %v", recordedPIDs)
	}
	for _, pid := range recordedPIDs {
		e2eWaitUntil(t, 5*time.Second, fmt.Sprintf("mock codex pid=%d OS exit", pid), func() bool {
			return !isDesktopTestPIDAlive(pid)
		})
	}
}
