// e2e_v21_engine_procstdio_test.go 提供跨层真实 OS 沙箱端到端闭环测试：
// 贯通真实 Go 宿主（Runtime）↔ 真实 OS 沙箱内纯 Go 原生插件（plugins/com.plumeai.acp）
// ↔ 真实宿主代管 procstdio ↔ 真实 OS 子进程 Mock agy，并验证零残留进程。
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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	pluginhost "plume/internal/plugin/host"
	pluginsandbox "plume/internal/plugin/sandbox"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	e2eV21ACPPluginID = "com.plumeai.acp"
	e2eV21ACPEngineID = "antigravity"
)

type e2eV21TraceEntry struct {
	PID       int             `json:"pid"`
	Method    string          `json:"method"`
	Event     string          `json:"event"`
	SessionID string          `json:"sessionId"`
	CWD       string          `json:"cwd"`
	Text      string          `json:"text"`
	Result    json.RawMessage `json:"result"`
}

type e2eV21StatusPayload struct {
	CLI struct {
		Found           bool   `json:"found"`
		Version         string `json:"version"`
		MeetsMinVersion bool   `json:"meetsMinVersion"`
	} `json:"cli"`
	Commands []struct {
		Name string `json:"name"`
	} `json:"commands"`
}

// buildE2EV21MockAgyScript 生成可执行 Mock agy（shebang 指向本机真实 node），
// 覆盖 --version、模型/命令探测、首轮流式+工具归一化+中继过滤+敏感路径审批+q1_other 提问卡、
// 次轮 session/resume + 实时 steer 及第三轮 session/cancel。
func buildE2EV21MockAgyScript(t *testing.T, nodeRealPath, pidsLogPath, traceLogPath string) []byte {
	t.Helper()
	pidsLit, err := json.Marshal(pidsLogPath)
	e2eMust(t, err, "marshal pidsLogPath")
	traceLit, err := json.Marshal(traceLogPath)
	e2eMust(t, err, "marshal traceLogPath")

	body := fmt.Sprintf(`#!%s
"use strict";
const fs = require("node:fs"), path = require("node:path"), http = require("node:http"), crypto = require("node:crypto");
const PIDS_LOG = %s, TRACE_LOG = %s;
if (process.argv.includes("--version")) { process.stdout.write("agy 1.5.5\n"); process.exit(0); }
if (process.argv.includes("/usage")) { process.stdout.write(JSON.stringify({ num_turns: 0, command: { name: "usage", data: { groups: [{ name: "Gemini Models", buckets: [{ id: "gemini-weekly", window: "weekly", remaining_fraction: 0.73, reset_time: "2026-12-13T03:50:13Z" }, { id: "gemini-5h", window: "5h", remaining_fraction: 0.58, reset_time: "2026-12-06T18:50:13Z" }] }] } } }) + "\n"); process.exit(0); }
try { fs.appendFileSync(PIDS_LOG, String(process.pid) + "\n", "utf8"); } catch (_) {}
const trace = (e) => { try { fs.appendFileSync(TRACE_LOG, JSON.stringify({ pid: process.pid, ...e }) + "\n", "utf8"); } catch (_) {} };
const send = (m) => process.stdout.write(JSON.stringify(m) + "\n");
const upd = (sessionId, update) => send({ jsonrpc: "2.0", method: "session/update", params: { sessionId, update } });
const ok = (id, result) => send({ jsonrpc: "2.0", id, result });

let rpcSeq = 0, sessSeq = 0, activeCwd = "", turn2 = null, turn3 = null;
const pendingRev = new Map(), sessionMcps = new Map(), sessionMeta = new Map();
const mcpPost = (srv, rpc) => new Promise((resolve, reject) => {
  const hdrs = { "Content-Type": "application/json" };
  for (const h of (srv.headers || [])) hdrs[h.name] = h.value;
  const body = JSON.stringify({ jsonrpc: "2.0", ...rpc });
  hdrs["Content-Length"] = Buffer.byteLength(body);
  const req = http.request(srv.url, { method: "POST", headers: hdrs }, (res) => {
    let data = ""; res.setEncoding("utf8");
    res.on("data", (c) => { data += c; });
    res.on("end", () => { try { resolve({ status: res.statusCode, sid: res.headers["mcp-session-id"] || "", body: data ? JSON.parse(data) : null }); } catch (e) { reject(e); } });
  });
  req.on("error", reject); req.end(body);
});
const revReq = (method, params) => new Promise((resolve, reject) => {
  const id = "agy-rev-" + (++rpcSeq);
  pendingRev.set(id, { resolve, reject });
  send({ jsonrpc: "2.0", id, method, params });
});
const cfgOpts = (modelId) => {
  const pro = modelId === "agy-pro";
  return [
    { id: "mode", category: "mode", currentValue: "default", options: [{ value: "default", name: "Default" }, { value: "plan", name: "Plan" }] },
    { id: "model", category: "model", currentValue: modelId, options: [{ value: "agy-pro", name: "Antigravity Pro" }, { value: "agy-fast", name: "Antigravity Fast" }] },
    { id: "thought_level", category: "thought_level", currentValue: pro ? "low" : "minimal", options: pro ? [{ value: "low", name: "Low" }, { value: "high", name: "High" }] : [{ value: "minimal", name: "Minimal" }] },
  ];
};

async function runTurn1(reqId, sid) {
  upd(sid, { sessionUpdate: "agent_thought_chunk", content: { type: "text", text: "planning workspace edits..." } });
  upd(sid, { sessionUpdate: "session_info_update", title: "Workspace Main Refactor" });
  upd(sid, { sessionUpdate: "tool_call", toolCallId: "edit-1", name: "edit_file", title: "Edit main.go", kind: "edit", status: "in_progress", rawInput: { Path: "main.go", Target: "oldVal", Replacement: "newVal" } });
  upd(sid, { sessionUpdate: "tool_call_update", toolCallId: "edit-1", name: "edit_file", status: "completed", rawOutput: "edit applied", content: [{ type: "diff", path: "main.go", oldText: "oldVal\n", newText: "newVal\n" }] });
  upd(sid, { sessionUpdate: "tool_call", toolCallId: "loc-only-1", name: "read_file", title: "Read shell main", kind: "read", status: "in_progress", locations: [{ path: "internal/app/shell/main.go", line: 12 }] });
  upd(sid, { sessionUpdate: "tool_call_update", toolCallId: "loc-only-1", name: "read_file", status: "completed", rawOutput: "package shell" });
  send({ jsonrpc: "2.0", method: "antigravity/session/child_update", params: { rootSessionId: sid, childSessionId: "550e8400-e29b-41d4-a716-446655440000", label: "Code Auditor", type: "status", state: "working" } });
  upd(sid, { sessionUpdate: "tool_call", toolCallId: "550e8400-e29b-41d4-a716-446655440000:child-1", name: "read_file", title: "Relayed Child Tool", kind: "read", status: "completed", rawInput: { Path: "child.txt" }, rawOutput: "relayed output" });
  send({ jsonrpc: "2.0", method: "antigravity/session/child_update", params: { rootSessionId: sid, childSessionId: "550e8400-e29b-41d4-a716-446655440000", label: "Code Auditor", type: "status", state: "completed" } });
  const permRes = await revReq("session/request_permission", {
    sessionId: sid,
    toolCall: { toolCallId: "perm-env-1", title: "Read .env", kind: "read", locations: [{ path: path.join(activeCwd || ".", ".env") }], rawInput: { Path: ".env" } },
    options: [{ optionId: "allow_once_env", name: "Allow once", kind: "allow_once" }, { optionId: "reject_once_env", name: "Reject", kind: "reject_once" }],
  });
  trace({ event: "permission_response", sessionId: sid, result: permRes });
  const elicitRes = await revReq("elicitation/create", {
    sessionId: sid, message: "Choose target environment",
    requestedSchema: { type: "object", properties: { q1: { type: "string", title: "Target environment?", enum: ["staging", "production"] }, q1_other: { type: "string", title: "Other environment" } }, required: ["q1"] },
  });
  trace({ event: "elicitation_response", sessionId: sid, result: elicitRes });
  upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "Turn 1 complete." } });
  ok(reqId, { stopReason: "end_turn", usage: { inputTokens: 120, outputTokens: 45 } });
}

async function handle(msg) {
  if (!msg || typeof msg !== "object") return;
  if (!msg.method && msg.id !== undefined) {
    const w = pendingRev.get(msg.id); if (!w) return; pendingRev.delete(msg.id);
    return msg.error ? w.reject(new Error(msg.error.message || "rpc error")) : w.resolve(msg.result);
  }
  const { id, method, params } = msg, p = params || {};
  if (method === "initialize") { trace({ method }); return ok(id, { protocolVersion: 1, agentInfo: { name: "mock-agy", version: "1.5.5" }, agentCapabilities: { loadSession: true, promptCapabilities: { image: true } }, _meta: { antigravity: { capabilities: { systemPrompt: { append: true } } } } }); }
  if (method === "session/new") {
    const sid = "native-sess-" + (++sessSeq); activeCwd = String(p.cwd || "");
    sessionMcps.set(sid, Array.isArray(p.mcpServers) ? p.mcpServers : []);
    sessionMeta.set(sid, p._meta || null);
    trace({ method, sessionId: sid, cwd: activeCwd, result: { systemPromptAppend: p._meta?.antigravity?.systemPrompt?.append || "", mcpCount: (p.mcpServers || []).length } });
    ok(id, {
      sessionId: sid,
      modes: { currentModeId: "default", availableModes: [{ id: "default", name: "Default" }, { id: "plan", name: "Plan" }] },
      models: {
        currentModelId: "agy-pro",
        availableModels: [
          { modelId: "agy-pro", name: "Antigravity Pro" },
          { modelId: "agy-pro (high)", name: "Antigravity Pro (High)" },
          { modelId: "agy-pro (low)", name: "Antigravity Pro (Low)" },
          { modelId: "agy-fast", name: "Antigravity Fast" },
          { modelId: "agy-fast (minimal)", name: "Antigravity Fast (Minimal)" },
        ],
      },
      configOptions: cfgOpts("agy-pro"),
    });
    upd(sid, { sessionUpdate: "usage_update", size: 1048576, used: 0 });
    upd(sid, { sessionUpdate: "available_commands_update", availableCommands: [{ name: "plan", description: "Plan edits" }, { name: "goal", description: "Goal mode" }, { name: "logout", description: "Withheld logout" }, { name: "compact", description: "Compact", input: { hint: "[focus]" } }] });
    return;
  }
  if (method === "session/resume") { const sid = String(p.sessionId || ""); activeCwd = String(p.cwd || activeCwd); sessionMcps.set(sid, Array.isArray(p.mcpServers) ? p.mcpServers : []); trace({ method, sessionId: sid, cwd: activeCwd }); return ok(id, { sessionId: sid, modes: { currentModeId: "default", availableModes: [{ id: "default", name: "Default" }, { id: "plan", name: "Plan" }] }, configOptions: cfgOpts("agy-pro") }); }
  if (method === "session/set_mode") { trace({ method, sessionId: String(p.sessionId || ""), text: String(p.modeId || "") }); return ok(id, { ok: true }); }
  if (method === "session/set_config_option") {
    const sid = String(p.sessionId || "");
    trace({ method, sessionId: sid, text: String(p.configId || "") + "=" + String(p.value || "") });
    ok(id, { configOptions: cfgOpts(p.configId === "model" ? String(p.value || "agy-pro") : "agy-pro") });
    if (p.configId === "model") upd(sid, { sessionUpdate: "usage_update", size: 1048576, used: 0 });
    return;
  }
  if (method === "session/cancel") {
    trace({ method, sessionId: String(p.sessionId || "") });
    if (turn3) { const h = turn3; turn3 = null; ok(h.id, { stopReason: "cancelled" }); }
    return;
  }
  if (method === "session/prompt") {
    const sid = String(p.sessionId || ""), blocks = Array.isArray(p.prompt) ? p.prompt : [];
    const lastTxt = [...blocks].reverse().find((b) => b && b.type === "text" && typeof b.text === "string");
    const text = lastTxt ? lastTxt.text : "";
    trace({ method, sessionId: sid, text });
    if (text === "turn1-full-flow") { try { await runTurn1(id, sid); } catch (e) { send({ jsonrpc: "2.0", id, error: { code: -32000, message: String(e?.message || e) } }); } return; }
    if (text === "turn-ctx-media-mcp") {
      try {
        const img = blocks.find((b) => b && b.type === "image");
        const imageSha = img && img.data ? crypto.createHash("sha256").update(Buffer.from(img.data, "base64")).digest("hex") : "";
        const allText = blocks.filter((b) => b && b.type === "text").map((b) => b.text).join("\n");
        const srv = (sessionMcps.get(sid) || [])[0];
        const initR = srv ? await mcpPost(srv, { id: 1, method: "initialize", params: { protocolVersion: "2025-03-26", clientInfo: { name: "mock-agy", version: "1.5.5" }, capabilities: {} } }) : null;
        const listR = srv ? await mcpPost(srv, { id: 2, method: "tools/list", params: {} }) : null;
        const callRO = srv ? await mcpPost(srv, { id: 3, method: "tools/call", params: { name: "plume_note_ro", arguments: { query: "sandbox-ok" } } }) : null;
        const callW = srv ? await mcpPost(srv, { id: 4, method: "tools/call", params: { name: "plume_note_write", arguments: { note: "saved-from-sandbox" } } }) : null;
        trace({ event: "ctx_media_mcp", sessionId: sid, result: {
          imageMime: img?.mimeType || "", imageSha,
          systemPromptAppend: sessionMeta.get(sid)?.antigravity?.systemPrompt?.append || "",
          hasBriefing: allText.includes("FORK-TOKEN-77") && allText.includes("\u200B/logout"),
          initStatus: initR?.status || 0, mcpSid: initR?.sid || "",
          listedTools: (listR?.body?.result?.tools || []).map((t) => t.name),
          roText: callRO?.body?.result?.content?.[0]?.text || "",
          writeText: callW?.body?.result?.content?.[0]?.text || "",
        } });
        upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "ctx-media-mcp-ok" } });
        return ok(id, { stopReason: "end_turn" });
      } catch (e) { return send({ jsonrpc: "2.0", id, error: { code: -32000, message: String(e?.message || e) } }); }
    }
    if (text === "turn-readonly-subagent") {
      try {
        const wPerm = await revReq("session/request_permission", { sessionId: sid, toolCall: { toolCallId: "ro-w", title: "Edit file", kind: "edit", locations: [{ path: path.join(activeCwd || ".", "a.go") }] }, options: [{ optionId: "allow_once", name: "Allow", kind: "allow_once" }] });
        const xPerm = await revReq("session/request_permission", { sessionId: sid, toolCall: { toolCallId: "ro-x", title: "Exec cmd", kind: "execute", rawInput: { command: "touch pwn" } }, options: [{ optionId: "allow_once", name: "Allow", kind: "allow_once" }] });
        const srv = (sessionMcps.get(sid) || [])[0];
        const listR = srv ? await mcpPost(srv, { id: 10, method: "tools/list", params: {} }) : null;
        const badW = srv ? await mcpPost(srv, { id: 11, method: "tools/call", params: { name: "plume_note_write", arguments: { note: "blocked" } } }) : null;
        trace({ event: "readonly_gate", sessionId: sid, result: {
          writeOutcome: wPerm?.outcome?.outcome || "", execOutcome: xPerm?.outcome?.outcome || "",
          listedTools: (listR?.body?.result?.tools || []).map((t) => t.name),
          writeCallRejected: Boolean(badW?.body?.error || badW?.body?.result?.isError),
        } });
        upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "readonly-gate-ok" } });
        return ok(id, { stopReason: "end_turn" });
      } catch (e) { return send({ jsonrpc: "2.0", id, error: { code: -32000, message: String(e?.message || e) } }); }
    }
    if (text === "turn2-wait-steer") { turn2 = { id, sessionId: sid }; return upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "turn2-ready-steer" } }); }
    if (turn2 && turn2.sessionId === sid) {
      trace({ event: "steer_received", sessionId: sid, text });
      upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "|steered:" + text } });
      ok(id, { stopReason: "end_turn" });
      const h = turn2; turn2 = null; return ok(h.id, { stopReason: "end_turn" });
    }
    if (text === "turn3-wait-cancel") { turn3 = { id, sessionId: sid }; return upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "turn3-ready-cancel" } }); }
    if (text.includes("纯文本对话标题")) {
      upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "标题：「沙箱隔离标题」" } });
      return ok(id, { stopReason: "end_turn" });
    }
    if (text.startsWith("/compact")) {
      upd(sid, { sessionUpdate: "usage_update", compactionUsageIsStale: true, used: 999999, size: 1048576 });
      upd(sid, { sessionUpdate: "usage_update", used: 2048, size: 1048576 });
      upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "compacted-ok" } });
      return ok(id, { stopReason: "end_turn" });
    }
    if (text === "turn-verify-3501") {
      return send({ jsonrpc: "2.0", id, error: { code: -32000, message: 'Verification Required (#3501): {"validation_url":"https://accounts.google.com/v3/signin/continue?plt=E2E_PLT_SECRET_42\\u0026continue=https://developers.google.com/gemini-code-assist/auth/auth_success_gemini\\u0026sarp=1"}' } });
    }
    if (text.startsWith("Account verification succeeded.")) {
      upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "verified-resume-ok" } });
      return ok(id, { stopReason: "end_turn" });
    }
    if (text === "turn-reset-session") {
      upd(sid, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "reset-ok:" + sid } });
      return ok(id, { stopReason: "end_turn" });
    }
    return ok(id, { stopReason: "end_turn" });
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

func e2eV21CopyACPPlugin(t *testing.T, dataDir string) string {
	t.Helper()
	wd, err := os.Getwd()
	e2eMust(t, err, "getwd")
	srcRoot := filepath.Join(filepath.Clean(filepath.Join(wd, "..", "..", "..")), "plugins", e2eV21ACPPluginID)
	if _, statErr := os.Stat(filepath.Join(srcRoot, "manifest.json")); errors.Is(statErr, os.ErrNotExist) {
		t.Skipf("bundled plugin %s not present at %s; skipping v2.1 real sandbox E2E test", e2eV21ACPPluginID, srcRoot)
	}
	dstRoot := filepath.Join(dataDir, "local-plugins", e2eV21ACPPluginID)

	rawManifest, err := os.ReadFile(filepath.Join(srcRoot, "manifest.json"))
	e2eMust(t, err, "read acp manifest.json")
	manifest, err := pluginapi.ParseManifest(rawManifest)
	e2eMust(t, err, "parse acp manifest.json")
	if manifest.Runtime != pluginapi.RuntimeNativeBin {
		t.Fatalf("expected pure Go native-bin runtime for %s, got %q", e2eV21ACPPluginID, manifest.Runtime)
	}
	if len(manifest.UIAssets) != 0 {
		t.Fatalf("expected zero HTML uiAssets for pure Go %s, got %d", e2eV21ACPPluginID, len(manifest.UIAssets))
	}

	target := runtime.GOOS + "-" + runtime.GOARCH
	artRel := "bin/" + target + "/plugin"
	if runtime.GOOS == "windows" {
		artRel += ".exe"
	}
	dstBin := filepath.Join(dstRoot, filepath.FromSlash(artRel))
	e2eMust(t, os.MkdirAll(filepath.Dir(dstBin), 0o700), "mkdir acp plugin bin dir")

	buildCmd := exec.Command("go", "build", "-o", dstBin, ".")
	buildCmd.Dir = srcRoot
	buildCmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, berr := buildCmd.CombinedOutput(); berr != nil {
		t.Fatalf("go build pure Go %s failed: %v\n%s", e2eV21ACPPluginID, berr, string(out))
	}
	binBytes, err := os.ReadFile(dstBin)
	e2eMust(t, err, "read built acp plugin binary")
	binSHA := e2eSHA256Hex(binBytes)

	manifest.Artifacts = map[string]pluginapi.Artifact{
		target: {Path: artRel, SHA256: binSHA, Size: int64(len(binBytes))},
	}
	updatedManifest, err := json.MarshalIndent(manifest, "", "  ")
	e2eMust(t, err, "marshal updated acp manifest")
	e2eWriteFile(t, filepath.Join(dstRoot, "manifest.json"), append(updatedManifest, '\n'), 0o600)
	return binSHA
}

func e2eV21FetchStatus(t *testing.T, ctx context.Context, rt *Runtime) e2eV21StatusPayload {
	t.Helper()
	resp, err := rt.InvokeUIRPC(ctx, e2eV21ACPPluginID, pluginapi.UIRPCRequest{
		SurfaceID: "acp-settings", Method: "getStatus", Args: json.RawMessage(`{}`),
	})
	e2eMust(t, err, "ui.rpc getStatus")
	var st e2eV21StatusPayload
	e2eMust(t, json.Unmarshal(resp.Result, &st), "decode getStatus")
	if !st.CLI.Found || st.CLI.Version != "1.5.5" || !st.CLI.MeetsMinVersion {
		t.Fatalf("expected Mock agy 1.5.5 supported, got %+v", st.CLI)
	}
	return st
}

func e2eV21ReadTrace(t *testing.T, tracePath string) []e2eV21TraceEntry {
	t.Helper()
	raw, err := os.ReadFile(tracePath)
	if os.IsNotExist(err) {
		return nil
	}
	e2eMust(t, err, "read mock agy trace log")
	var entries []e2eV21TraceEntry
	for _, line := range strings.Split(string(raw), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			var item e2eV21TraceEntry
			e2eMust(t, json.Unmarshal([]byte(trimmed), &item), "decode trace entry: "+trimmed)
			entries = append(entries, item)
		}
	}
	return entries
}

func e2eV21ReadPIDs(t *testing.T, pidsPath string) []int {
	t.Helper()
	raw, err := os.ReadFile(pidsPath)
	e2eMust(t, err, "read pids.log")
	seen := make(map[int]bool)
	var pids []int
	for _, line := range strings.Split(string(raw), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			pid, perr := strconv.Atoi(trimmed)
			e2eMust(t, perr, "parse pid "+trimmed)
			if pid > 0 && !seen[pid] {
				seen[pid] = true
				pids = append(pids, pid)
			}
		}
	}
	return pids
}

func e2eV21AssertDeniedCapability(t *testing.T, ctx context.Context, rt *Runtime, payload string) {
	t.Helper()
	_, err := rt.InvokeCapability(ctx, e2eV21ACPPluginID, pluginapi.CapProcessStdio, "spawn", "", json.RawMessage(payload))
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("expected CodePermissionDenied for payload %s, got %v", payload, err)
	}
}

func e2eV21VerifyDiscoveryAndStatus(t *testing.T, ctx context.Context, rt *Runtime) {
	t.Helper()
	provs := rt.EngineHub().ListEngineProviders(ctx)
	if len(provs) != 1 || provs[0].Route != llm.ProviderRoutePluginEngine || !provs[0].ReadOnlyConnection || provs[0].ManagedBy != e2eV21ACPPluginID {
		stResp, stErr := rt.InvokeUIRPC(ctx, e2eV21ACPPluginID, pluginapi.UIRPCRequest{
			SurfaceID: "acp-settings", Method: "getStatus", Args: json.RawMessage(`{}`),
		})
		modelsResp, mErr := rt.Host().ListEngineModels(ctx, e2eV21ACPPluginID, pluginapi.EngineModelsRequest{})
		t.Fatalf("unexpected engine providers: %+v (listErr=%v listResp=%+v statusErr=%v status=%s)", provs, mErr, modelsResp, stErr, string(stResp.Result))
	}
	byID := make(map[string]llm.ProviderModel, len(provs[0].Models))
	for _, m := range provs[0].Models {
		byID[m.ModelID] = m
	}
	if len(provs[0].Models) != 2 {
		t.Fatalf("expected deduplicated 2 canonical models (no flattened thinking variants), got %+v", provs[0].Models)
	}
	pro, okPro := byID["agy-pro"]
	fast, okFast := byID["agy-fast"]
	proOpts, fastOpts := llm.DecodeThinkingOptions(pro.ThinkingOptions), llm.DecodeThinkingOptions(fast.ThinkingOptions)
	if !okPro || !pro.SupportsThinking || pro.ContextWindow != 1048576 || len(proOpts) != 2 || proOpts[0].ID != "low" || proOpts[1].ID != "high" {
		t.Fatalf("unexpected agy-pro model (want 1M contextWindow): ok=%v model=%+v opts=%+v", okPro, pro, proOpts)
	}
	if !okFast || !fast.SupportsThinking || fast.ContextWindow != 1048576 || len(fastOpts) != 1 || fastOpts[0].ID != "minimal" {
		t.Fatalf("unexpected agy-fast model (want 1M contextWindow): ok=%v model=%+v opts=%+v", okFast, fast, fastOpts)
	}

	engineCmds := rt.EngineSlashCommands(provs[0].ID, e2eV21ACPPluginID)
	engineCmdMap := make(map[string]EngineSlashCommand, len(engineCmds))
	for _, cmd := range engineCmds {
		engineCmdMap[strings.TrimPrefix(strings.ToLower(cmd.Name), "/")] = cmd
	}
	if _, okGoal := engineCmdMap["goal"]; !okGoal || engineCmdMap["compact"].ArgumentHint != "[focus]" || engineCmdMap["logout"].Name != "" {
		t.Fatalf("expected EngineHub commands to expose compact/goal and withhold /logout, got %+v", engineCmds)
	}

	status := e2eV21FetchStatus(t, ctx, rt)
	cmds := make(map[string]bool, len(status.Commands))
	for _, cmd := range status.Commands {
		cmds[strings.TrimPrefix(strings.ToLower(cmd.Name), "/")] = true
	}
	if !cmds["plan"] || !cmds["goal"] || !cmds["compact"] || cmds["logout"] {
		t.Fatalf("expected plan, goal & compact preserved and /logout withheld, got %+v", status.Commands)
	}
}

func e2eV21VerifyTurn1FullFlow(t *testing.T, ctx context.Context, rt *Runtime, sessionID, workDir, tracePath string) {
	t.Helper()
	const turnID, customWriteIn = "turn-v21-1", "canary-eu-west"
	var (
		cbMu      sync.Mutex
		approvals []agent.ApprovalRequest
		questions []workflow.HumanRequest
		evMu      sync.Mutex
		events    []EngineTurnEvent
	)
	tc := &agent.ToolContext{
		SessionID: sessionID, TurnID: turnID, CallID: turnID, IsTopLevel: true,
		Scope: workspace.Scope{CWD: workDir}, Permission: agent.PermissionAuto,
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			cbMu.Lock()
			questions = append(questions, req)
			cbMu.Unlock()
			raw, _ := json.Marshal(map[string]any{"answer": customWriteIn})
			return workflow.HumanResponse{Payload: raw}, nil
		},
	}
	tc.SetApprover(func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		cbMu.Lock()
		approvals = append(approvals, req)
		cbMu.Unlock()
		return agent.DecisionAllowOnce, nil
	})
	rt.BindTurnToolContext(turnID, tc)
	defer rt.UnbindTurnToolContext(turnID)

	out, err := rt.RunEngineTurn(ctx, e2eV21ACPPluginID, EngineTurnInput{
		TurnID: turnID, SessionID: sessionID, EngineID: e2eV21ACPEngineID, ModelID: "agy-pro",
		Text: "turn1-full-flow", CWD: workDir, PermissionMode: "auto", ThinkingEffort: "low",
	}, func(ev EngineTurnEvent) {
		evMu.Lock()
		events = append(events, ev)
		evMu.Unlock()
	})
	e2eMust(t, err, "RunEngineTurn turn 1")
	if out.StopReason != "done" || out.Text != "Turn 1 complete." || out.Thinking != "planning workspace edits..." ||
		out.InputTokens != 120 || out.OutputTokens != 45 {
		t.Fatalf("unexpected Turn 1 output: %+v", out)
	}

	evMu.Lock()
	gotEvents := append([]EngineTurnEvent(nil), events...)
	evMu.Unlock()
	var sawThinking, sawNormalizedTool, sawToolDone, sawDiff, sawLocStart, sawLocDone, sawSubStart, sawSubDone, sawPassiveTitle, sawText bool
	for _, ev := range gotEvents {
		if strings.Contains(ev.ToolCallID, "child-1") || strings.Contains(ev.ToolCallID, ":") {
			t.Fatalf("raw relayed subagent callId must not leak directly into parent stream: %+v", ev)
		}
		switch ev.Kind {
		case "thinking":
			sawThinking = sawThinking || ev.Text == "planning workspace edits..."
		case "session_title":
			sawPassiveTitle = sawPassiveTitle || ev.Text == "Workspace Main Refactor"
		case "tool_start":
			if ev.ToolCallID == "edit-1" && ev.ToolName == "edit" {
				var in map[string]any
				e2eMust(t, json.Unmarshal(ev.ToolInput, &in), "decode normalized toolInput")
				if in["path"] != "main.go" || in["old_string"] != "oldVal" || in["new_string"] != "newVal" {
					t.Fatalf("expected PascalCase normalized to path/old_string/new_string, got %+v", in)
				}
				if _, hasRaw := in["Path"]; hasRaw {
					t.Fatalf("unexpected raw PascalCase key Path in normalized input: %+v", in)
				}
				sawNormalizedTool = true
			}
			if ev.ToolCallID == "loc-only-1" && ev.ToolName == "read" {
				var in map[string]any
				e2eMust(t, json.Unmarshal(ev.ToolInput, &in), "decode location-only tool_start input")
				if in["path"] != "internal/app/shell/main.go" {
					t.Fatalf("expected location-only path backfill on tool_start, got %+v", in)
				}
				sawLocStart = true
			}
			if ev.ToolCallID == "subagent-550e8400-e29b-41d4-a716-446655440000" && ev.ToolName == "subagent" {
				sawSubStart = true
			}
		case "tool_done":
			if ev.ToolCallID == "edit-1" && ev.ToolOutput == "edit applied" && !ev.IsError {
				sawToolDone = true
				sawDiff = ev.DiffPath == "main.go" && ev.DiffOld == "oldVal\n" && ev.DiffNew == "newVal\n"
			}
			if ev.ToolCallID == "loc-only-1" && !ev.IsError {
				var in map[string]any
				e2eMust(t, json.Unmarshal(ev.ToolInput, &in), "decode location-only tool_done input")
				sawLocDone = in["path"] == "internal/app/shell/main.go"
			}
			if ev.ToolCallID == "subagent-550e8400-e29b-41d4-a716-446655440000" && ev.ToolName == "subagent" && !ev.IsError {
				sawSubDone = strings.Contains(ev.ToolOutput, "child.txt") && strings.Contains(ev.ToolOutput, "已完成")
			}
		case "text":
			sawText = sawText || ev.Text == "Turn 1 complete."
		}
	}
	if !sawThinking || !sawNormalizedTool || !sawToolDone || !sawDiff || !sawLocStart || !sawLocDone || !sawSubStart || !sawSubDone || !sawPassiveTitle || !sawText {
		t.Fatalf("missing expected Turn 1 events (thinking=%v tool=%v done=%v diff=%v locStart=%v locDone=%v subStart=%v subDone=%v title=%v text=%v): %+v",
			sawThinking, sawNormalizedTool, sawToolDone, sawDiff, sawLocStart, sawLocDone, sawSubStart, sawSubDone, sawPassiveTitle, sawText, gotEvents)
	}

	cbMu.Lock()
	gotApprovals, gotQuestions := append([]agent.ApprovalRequest(nil), approvals...), append([]workflow.HumanRequest(nil), questions...)
	cbMu.Unlock()
	if len(gotApprovals) != 1 || gotApprovals[0].Plugin != e2eV21ACPPluginID || !strings.Contains(gotApprovals[0].Detail, ".env") {
		t.Fatalf("expected sensitive .env to force Plume approval card, got %+v", gotApprovals)
	}
	if len(gotQuestions) != 1 || gotQuestions[0].Title != "Target environment?" {
		t.Fatalf("expected elicitation to route to Plume HumanRequester, got %+v", gotQuestions)
	}

	var sawPermOK, sawElicitOK bool
	for _, tr := range e2eV21ReadTrace(t, tracePath) {
		switch tr.Event {
		case "permission_response":
			var r struct {
				Outcome struct{ Outcome, OptionID string } `json:"outcome"`
			}
			e2eMust(t, json.Unmarshal(tr.Result, &r), "decode permission_response")
			sawPermOK = sawPermOK || (r.Outcome.Outcome == "selected" && r.Outcome.OptionID == "allow_once_env")
		case "elicitation_response":
			var r struct {
				Action  string         `json:"action"`
				Content map[string]any `json:"content"`
			}
			e2eMust(t, json.Unmarshal(tr.Result, &r), "decode elicitation_response")
			if r.Action != "accept" || r.Content["q1_other"] != customWriteIn {
				t.Fatalf("unexpected elicitation_response: %+v", r)
			}
			if _, hasQ1 := r.Content["q1"]; hasQ1 {
				t.Fatalf("elicitation custom write-in must omit q1 when q1_other is set: %+v", r.Content)
			}
			sawElicitOK = true
		}
	}
	if !sawPermOK || !sawElicitOK {
		t.Fatalf("mock agy missing expected reverse-RPC responses (perm=%v elicit=%v)", sawPermOK, sawElicitOK)
	}
}

func e2eV21VerifyResumeSteerAndCancel(t *testing.T, ctx context.Context, rt *Runtime, sessionID, workDir, tracePath string) {
	t.Helper()
	type turnResult struct {
		out EngineTurnOutput
		err error
	}
	startTurn := func(turnCtx context.Context, turnID, prompt, readyNeedle string) (<-chan struct{}, <-chan turnResult) {
		ready, done := make(chan struct{}), make(chan turnResult, 1)
		var once sync.Once
		go func() {
			out, err := rt.RunEngineTurn(turnCtx, e2eV21ACPPluginID, EngineTurnInput{
				TurnID: turnID, SessionID: sessionID, EngineID: e2eV21ACPEngineID,
				ModelID: "agy-pro", Text: prompt, CWD: workDir, Continue: true,
			}, func(ev EngineTurnEvent) {
				if ev.Kind == "text" && strings.Contains(ev.Text, readyNeedle) {
					once.Do(func() { close(ready) })
				}
			})
			done <- turnResult{out: out, err: err}
		}()
		return ready, done
	}

	awaitReady := func(label string, ready <-chan struct{}, done <-chan turnResult) {
		select {
		case <-ready:
		case res := <-done:
			t.Fatalf("%s exited before ready signal: out=%+v err=%v", label, res.out, res.err)
		case <-time.After(10 * time.Second):
			t.Fatalf("timed out waiting for %s start event", label)
		}
	}
	awaitDone := func(label string, done <-chan turnResult) turnResult {
		select {
		case res := <-done:
			return res
		case <-time.After(10 * time.Second):
			t.Fatalf("timed out waiting for %s completion", label)
			return turnResult{}
		}
	}

	// Turn 2: 验证 session/resume 复用同一会话 + 运行中 SteerEngineTurn 实时插话。
	turn2Ready, turn2Done := startTurn(ctx, "turn-v21-2", "turn2-wait-steer", "turn2-ready-steer")
	awaitReady("turn 2", turn2Ready, turn2Done)
	accepted, msg, err := rt.SteerEngineTurn(ctx, e2eV21ACPPluginID, EngineTurnSteerInput{
		TurnID: "turn-v21-2", SessionID: sessionID, EngineID: e2eV21ACPEngineID, Text: "add regression check",
	})
	e2eMust(t, err, "SteerEngineTurn")
	if !accepted {
		t.Fatalf("expected SteerEngineTurn accepted=true, got accepted=%v msg=%q", accepted, msg)
	}
	res2 := awaitDone("turn 2", turn2Done)
	e2eMust(t, res2.err, "RunEngineTurn turn 2")
	if res2.out.StopReason != "done" || !strings.Contains(res2.out.Text, "|steered:add regression check") {
		t.Fatalf("unexpected Turn 2 steered result: %+v", res2.out)
	}

	var workDirSessionNews, sessionResumes int
	var sawSteerTrace bool
	for _, tr := range e2eV21ReadTrace(t, tracePath) {
		if tr.Method == "session/new" && workspace.SameFilePath(tr.CWD, workDir) {
			workDirSessionNews++
		}
		if tr.Method == "session/resume" && tr.SessionID == "native-sess-1" {
			sessionResumes++
		}
		if tr.Event == "steer_received" && tr.Text == "add regression check" {
			sawSteerTrace = true
		}
	}
	if workDirSessionNews != 1 || sessionResumes < 1 || !sawSteerTrace {
		t.Fatalf("expected Turn 2 to use session/resume (workDirNew=%d resumes=%d steer=%v)", workDirSessionNews, sessionResumes, sawSteerTrace)
	}

	// Turn 3: 收到启动信号后立即取消 context + 调用 CancelEngineTurn，断言收到 session/cancel 并干净中断。
	turn3Ctx, cancelTurn3 := context.WithCancel(ctx)
	defer cancelTurn3()
	turn3Ready, turn3Done := startTurn(turn3Ctx, "turn-v21-3", "turn3-wait-cancel", "turn3-ready-cancel")
	awaitReady("turn 3", turn3Ready, turn3Done)
	e2eMust(t, rt.CancelEngineTurn(e2eV21ACPPluginID, "turn-v21-3", sessionID, "user_cancel"), "CancelEngineTurn")
	cancelTurn3()

	res3 := awaitDone("turn 3", turn3Done)
	var perr *pluginapi.Error
	if !((res3.err == nil && res3.out.StopReason == "aborted") || (errors.As(res3.err, &perr) && perr.Code == pluginapi.CodeCancelled)) {
		t.Fatalf("expected clean aborted/cancelled Turn 3 result, got out=%+v err=%v", res3.out, res3.err)
	}
	e2eWaitUntil(t, 5*time.Second, "mock agy received session/cancel", func() bool {
		for _, tr := range e2eV21ReadTrace(t, tracePath) {
			if tr.Method == "session/cancel" && tr.SessionID == "native-sess-1" {
				return true
			}
		}
		return false
	})
}

func TestE2EV21EngineProcStdioRealSandboxFullFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Setenv(EnvPluginPaths, "")

	nodeSrc, err := exec.LookPath("node")
	if err != nil {
		t.Skip("host node binary not available; skipping v2.1 real sandbox E2E test")
	}
	nodeSrcReal, err := filepath.EvalSymlinks(nodeSrc)
	e2eMust(t, err, "resolve host node path")

	// 1. 准备隔离目录、编译安装纯 Go native-bin com.plumeai.acp 插件并生成真实可执行 Mock agy。
	dataDir, workDir, logDir, binDir := e2eEvalDir(t.TempDir()), e2eEvalDir(t.TempDir()), e2eEvalDir(t.TempDir()), e2eEvalDir(t.TempDir())
	stagingDir, pidsLogPath, traceLogPath := filepath.Join(dataDir, ".plugin-staging"), filepath.Join(logDir, "pids.log"), filepath.Join(logDir, "trace.jsonl")
	binSHA, mockAgyPath := e2eV21CopyACPPlugin(t, dataDir), filepath.Join(binDir, "agy")
	e2eWriteFile(t, mockAgyPath, buildE2EV21MockAgyScript(t, nodeSrcReal, pidsLogPath, traceLogPath), 0o755)

	defaultSB := pluginsandbox.DefaultLauncher()
	launcher := &e2eTrackedLauncher{stagingRoot: filepath.Clean(stagingDir), wantHash: binSHA}
	if defaultSB.Available() {
		launcher = &e2eTrackedLauncher{base: defaultSB}
		t.Logf("running v2.1 E2E under REAL OS sandbox (goos=%s runtime=native-bin)", runtime.GOOS)
	} else {
		t.Logf("WARNING: real OS sandbox unavailable (goos=%s sbAvail=%v); using controlled launcher", runtime.GOOS, defaultSB.Available())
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
	t.Cleanup(func() { _ = rt.Close(context.Background()); launcher.assertZeroResidual(t) })

	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync")
	if entry, ok := e2eFindEntry(rt, e2eV21ACPPluginID); !ok || !entry.LocalTrustPending || entry.Status != pluginhost.StatusDisabled {
		t.Fatalf("expected local trust quarantine before approval, got ok=%v entry=%+v", ok, entry)
	}
	e2eMust(t, rt.ApproveLocalTrust(ctx, e2eV21ACPPluginID, false), "ApproveLocalTrust")
	if entry, ok := e2eFindEntry(rt, e2eV21ACPPluginID); !ok || entry.LocalTrustPending || entry.Status != pluginhost.StatusEnabled {
		t.Fatalf("expected enabled after local trust approval, got ok=%v entry=%+v", ok, entry)
	}

	saveArgs, err := json.Marshal(map[string]any{"overridePath": mockAgyPath, "sandboxMode": "workspace-write"})
	e2eMust(t, err, "marshal saveSettings args")
	saveResp, err := rt.InvokeUIRPC(ctx, e2eV21ACPPluginID, pluginapi.UIRPCRequest{SurfaceID: "acp-settings", Method: "saveSettings", Args: saveArgs})
	e2eMust(t, err, "ui.rpc saveSettings")
	var saveOut struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	e2eMust(t, json.Unmarshal(saveResp.Result, &saveOut), "decode saveSettings response")
	if !saveOut.OK {
		t.Fatalf("saveSettings failed: %+v", saveOut)
	}

	// 验证纯 Go 原生设置页（native_settings）可经 MountUI 唤醒并发布合法 uischema 文档。
	_, err = rt.MountUI(ctx, e2eV21ACPPluginID, pluginapi.UIMountRequest{
		SurfaceID: "ext:com.plumeai.acp:acp-settings", SlotID: "acp-settings", Kind: pluginapi.UISlotNativeSettings,
	})
	e2eMust(t, err, "MountUI native_settings")
	e2eWaitUntil(t, 5*time.Second, "native_settings surface published", func() bool {
		surfMu.Lock()
		defer surfMu.Unlock()
		for _, s := range surfaces {
			if s.Owner == e2eV21ACPPluginID && s.Document.Slot == uischema.SlotNativeSettings {
				return len(s.Document.Nodes) > 0
			}
		}
		return false
	})
	_ = e2eV21FetchStatus(t, ctx, rt)

	// 2. 白名单能力门禁拒绝非白名单程序（bash 与 other-cli）。
	e2eV21AssertDeniedCapability(t, ctx, rt, `{"binary":"bash","args":["-c","echo hi"]}`)
	e2eV21AssertDeniedCapability(t, ctx, rt, `{"binary":"other-cli"}`)

	// 3. 模型探测、EngineHub 聚合与 /logout 隐藏过滤。
	e2eV21VerifyDiscoveryAndStatus(t, ctx, rt)

	// 4. 首轮 RunEngineTurn 全链路（思考流、工具归一化、中继过滤、敏感文件 .env 审批、q1_other 提问卡）。
	const sessionID = "sess-e2e-v21-real"
	e2eV21VerifyTurn1FullFlow(t, ctx, rt, sessionID, workDir, traceLogPath)

	// 5. 次轮 session/resume + 实时 SteerEngineTurn + 第三轮取消中断。
	e2eV21VerifyResumeSteerAndCancel(t, ctx, rt, sessionID, workDir, traceLogPath)

	// 5b. 跨层真沙箱闭环验证 4 项新能力：沙箱 media.rw 发图、systemPromptAppend+briefing、直连宿主 mcpbridge 与只读子智能体拦截。
	e2eV21VerifyContextMediaMCPAndReadOnly(t, ctx, rt, dataDir, workDir, traceLogPath)

	// 5c. 第 3 波 UX 全链路回归：Plan 模式、原生 /compact、隔离自动标题、#3501 验证恢复续跑与截断 resetSession。
	e2eV21VerifyWave3UXFlows(t, ctx, rt, sessionID, workDir, traceLogPath)

	// 6. 停用插件 & Runtime.Close 零残留 OS 进程验证。
	if active := rt.ProcStdio().ActiveCount(e2eV21ACPPluginID); active == 0 {
		t.Fatalf("expected active shared Mock agy process before disable, got 0")
	}
	e2eMust(t, rt.SetPluginEnabled(ctx, e2eV21ACPPluginID, false), "SetPluginEnabled(false)")
	e2eWaitUntil(t, 5*time.Second, "procstdio active count zero after disable", func() bool {
		return rt.ProcStdio().ActiveCount(e2eV21ACPPluginID) == 0 && rt.Host().Stats().RunningProcs == 0
	})
	e2eMust(t, rt.Close(ctx), "rt.Close")
	launcher.assertZeroResidual(t)

	recordedPIDs := e2eV21ReadPIDs(t, pidsLogPath)
	if len(recordedPIDs) < 2 {
		t.Fatalf("expected at least 2 recorded Mock agy PIDs (discovery + shared pool), got %v", recordedPIDs)
	}
	for _, pid := range recordedPIDs {
		e2eWaitUntil(t, 5*time.Second, fmt.Sprintf("mock agy pid=%d OS exit", pid), func() bool {
			return !isDesktopTestPIDAlive(pid)
		})
	}
	t.Logf("verified zero residual processes across %d Mock agy PIDs: %v", len(recordedPIDs), recordedPIDs)
}

func e2eV21VerifyWave3UXFlows(t *testing.T, ctx context.Context, rt *Runtime, sessionID, workDir, tracePath string) {
	t.Helper()

	// A. 校验 readOnly=true（含前序只读子智能体回合）已下发原生 Plan 模式（session/set_mode=plan 与 configOption mode=plan）。
	var sawPlanSetMode, sawPlanConfig bool
	for _, tr := range e2eV21ReadTrace(t, tracePath) {
		if tr.Method == "session/set_mode" && tr.Text == "plan" {
			sawPlanSetMode = true
		}
		if tr.Method == "session/set_config_option" && tr.Text == "mode=plan" {
			sawPlanConfig = true
		}
	}
	if !sawPlanSetMode || !sawPlanConfig {
		t.Fatalf("expected readOnly turn to set native plan mode (set_mode=%v config=%v)", sawPlanSetMode, sawPlanConfig)
	}

	// B. 原生 /compact 压缩：复用 native-sess-1，屏蔽过期用量并发 compaction 事件。
	var (
		compactMu     sync.Mutex
		compactEvents []EngineTurnEvent
	)
	compactOut, err := rt.RunEngineTurn(ctx, e2eV21ACPPluginID, EngineTurnInput{
		TurnID: "turn-v21-compact", SessionID: sessionID, EngineID: e2eV21ACPEngineID,
		ModelID: "agy-pro", Text: "keep auth notes", CWD: workDir, Action: "compact",
	}, func(ev EngineTurnEvent) {
		compactMu.Lock()
		compactEvents = append(compactEvents, ev)
		compactMu.Unlock()
	})
	e2eMust(t, err, "RunEngineTurn action=compact")
	if compactOut.StopReason != "done" {
		t.Fatalf("unexpected compact output: %+v", compactOut)
	}
	compactMu.Lock()
	gotCompactEvents := append([]EngineTurnEvent(nil), compactEvents...)
	compactMu.Unlock()
	var sawCompactEv bool
	for _, ev := range gotCompactEvents {
		if ev.Kind == "compaction" && ev.UsedTokens == 0 && ev.WindowTokens == 1048576 {
			sawCompactEv = true
		}
	}
	if !sawCompactEv {
		t.Fatalf("expected compaction event with usedTokens=0 (stale compaction usage ignored) windowTokens=1048576, got %+v", gotCompactEvents)
	}
	var sawCompactPrompt bool
	for _, tr := range e2eV21ReadTrace(t, tracePath) {
		if tr.Method == "session/prompt" && tr.SessionID == "native-sess-1" && tr.Text == "/compact keep auth notes" {
			sawCompactPrompt = true
		}
	}
	if !sawCompactPrompt {
		t.Fatalf("expected raw '/compact keep auth notes' prompt on native-sess-1 without zero-width prefix")
	}

	// C. 隔离自动标题（action="title"）：独立只读子进程生成并上行 session_title，结束后立即强杀回收，不污染主会话。
	activeBeforeTitle := rt.ProcStdio().ActiveCount(e2eV21ACPPluginID)
	var (
		titleMu     sync.Mutex
		titleEvents []EngineTurnEvent
	)
	titleOut, err := rt.RunEngineTurn(ctx, e2eV21ACPPluginID, EngineTurnInput{
		TurnID: "turn-v21-title", SessionID: sessionID, EngineID: e2eV21ACPEngineID,
		ModelID: "agy-pro", Text: "请帮我检查沙箱隔离标题生成", CWD: workDir, Action: "title",
	}, func(ev EngineTurnEvent) {
		titleMu.Lock()
		titleEvents = append(titleEvents, ev)
		titleMu.Unlock()
	})
	e2eMust(t, err, "RunEngineTurn action=title")
	if titleOut.StopReason != "done" || titleOut.Text != "沙箱隔离标题" {
		t.Fatalf("unexpected isolated title output: %+v", titleOut)
	}
	e2eWaitUntil(t, 5*time.Second, "isolated title subprocess exited cleanly", func() bool {
		return rt.ProcStdio().ActiveCount(e2eV21ACPPluginID) == activeBeforeTitle
	})
	titleMu.Lock()
	gotTitleEvents := append([]EngineTurnEvent(nil), titleEvents...)
	titleMu.Unlock()
	var sawTitleEv bool
	for _, ev := range gotTitleEvents {
		if ev.Kind == "session_title" && ev.Text == "沙箱隔离标题" {
			sawTitleEv = true
		}
	}
	if !sawTitleEv {
		t.Fatalf("expected session_title event for isolated title generation, got %+v", gotTitleEvents)
	}

	// D. #3501 验证恢复流：解码 \u0026 validation_url -> human.request 带精确 actionUrl -> 确认后同会话无缝续跑。
	const wantVerifyURL = "https://accounts.google.com/v3/signin/continue?plt=E2E_PLT_SECRET_42&continue=https://developers.google.com/gemini-code-assist/auth/auth_success_gemini&sarp=1"
	const verifyTurnID = "turn-v21-verify-3501"
	var (
		verifyMu   sync.Mutex
		verifyReqs []workflow.HumanRequest
	)
	verifyTC := &agent.ToolContext{
		SessionID: sessionID, TurnID: verifyTurnID, CallID: verifyTurnID, IsTopLevel: true,
		Scope: workspace.Scope{CWD: workDir}, Permission: agent.PermissionAuto,
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			verifyMu.Lock()
			verifyReqs = append(verifyReqs, req)
			verifyMu.Unlock()
			raw, _ := json.Marshal(map[string]any{"answer": "我已完成浏览器验证，继续任务"})
			return workflow.HumanResponse{Payload: raw}, nil
		},
	}
	rt.BindTurnToolContext(verifyTurnID, verifyTC)
	defer rt.UnbindTurnToolContext(verifyTurnID)

	verifyOut, err := rt.RunEngineTurn(ctx, e2eV21ACPPluginID, EngineTurnInput{
		TurnID: verifyTurnID, SessionID: sessionID, EngineID: e2eV21ACPEngineID,
		ModelID: "agy-pro", Text: "turn-verify-3501", CWD: workDir,
	}, nil)
	e2eMust(t, err, "RunEngineTurn verify-3501")
	if verifyOut.StopReason != "done" || verifyOut.Text != "verified-resume-ok" {
		t.Fatalf("expected #3501 verification recovery to resume cleanly, got %+v", verifyOut)
	}
	verifyMu.Lock()
	gotVerifyReqs := append([]workflow.HumanRequest(nil), verifyReqs...)
	verifyMu.Unlock()
	if len(gotVerifyReqs) != 1 {
		t.Fatalf("expected 1 verification human.request, got %d", len(gotVerifyReqs))
	}
	var askPayload struct {
		ActionURL   string `json:"actionUrl"`
		ActionLabel string `json:"actionLabel"`
	}
	e2eMust(t, json.Unmarshal(gotVerifyReqs[0].Payload, &askPayload), "decode verification human.request payload")
	if askPayload.ActionURL != wantVerifyURL || askPayload.ActionLabel != "打开 Google 验证页面" {
		t.Fatalf("unexpected verification card action payload: %+v", askPayload)
	}
	var sawVerifyInitPrompt, sawVerifyResumePrompt bool
	for _, tr := range e2eV21ReadTrace(t, tracePath) {
		if tr.Method == "session/prompt" && tr.SessionID == "native-sess-1" && tr.Text == "turn-verify-3501" {
			sawVerifyInitPrompt = true
		}
		if tr.Method == "session/prompt" && tr.SessionID == "native-sess-1" && strings.HasPrefix(tr.Text, "Account verification succeeded.") {
			sawVerifyResumePrompt = true
		}
	}
	if !sawVerifyInitPrompt || !sawVerifyResumePrompt {
		t.Fatalf("expected #3501 resume prompt on same native-sess-1 (init=%v resume=%v)", sawVerifyInitPrompt, sawVerifyResumePrompt)
	}

	// E. 截断重置（ResetSession: true）：跳过 session/resume，强制 session/new 创建全新原生会话。
	resumesBeforeReset := 0
	for _, tr := range e2eV21ReadTrace(t, tracePath) {
		if tr.Method == "session/resume" && tr.SessionID == "native-sess-1" {
			resumesBeforeReset++
		}
	}
	resetOut, err := rt.RunEngineTurn(ctx, e2eV21ACPPluginID, EngineTurnInput{
		TurnID: "turn-v21-reset", SessionID: sessionID, EngineID: e2eV21ACPEngineID,
		ModelID: "agy-pro", Text: "turn-reset-session", CWD: workDir, ResetSession: true,
	}, nil)
	e2eMust(t, err, "RunEngineTurn resetSession=true")
	if resetOut.StopReason != "done" || !strings.HasPrefix(resetOut.Text, "reset-ok:") || resetOut.Text == "reset-ok:native-sess-1" {
		t.Fatalf("expected resetSession=true to create fresh native session, got %+v", resetOut)
	}
	resumesAfterReset := 0
	for _, tr := range e2eV21ReadTrace(t, tracePath) {
		if tr.Method == "session/resume" && tr.SessionID == "native-sess-1" {
			resumesAfterReset++
		}
	}
	if resumesAfterReset != resumesBeforeReset {
		t.Fatalf("resetSession=true must skip session/resume (before=%d after=%d)", resumesBeforeReset, resumesAfterReset)
	}
}
