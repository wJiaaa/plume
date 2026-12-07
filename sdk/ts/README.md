# `@plumeai/plugin-sdk`

Plume 原生桌面端插件体系 **v2 / v2.1** 的官方纯 TypeScript / Node 24 ESM SDK（**零外部运行时依赖**）：

- **运行与打包约定**：直接执行 `.ts` 源码与运行内置单测（`npm test`，即 `node --test test/sdk.test.mjs`）要求 Node `>=22.18.0`（对齐原生 TypeScript 类型擦除执行）；正式发布的插件由 esbuild 打包为不可变单文件 ESM `dist/index.mjs`（零 `node_modules`、零 `.node` 原生扩展），由 Plume 托管 Node 运行时在 OS 沙箱内加载。

- **主入口（`@plumeai/plugin-sdk`）**：完整 v2.1 线协议类型（**35 个 `Op`**、18 个稳定 `ErrorCode`、**43 个 `Capability`**、`ManifestV2`、`HostAction`、`ToolLineRule`）、四通道并发 `PluginServer` / `definePlugin`，以及 v2.1 外部执行引擎（`engines`）与受控子进程管道（`process.stdio`）客户端（注册 `ctx.engine(...)` 时默认自动协商至 `V2_1_RANGE` `[2.0, 2.1]`，并向后兼容 v2.0 宿主）。
- **前端桥接类型（`@plumeai/plugin-sdk/client`）**：隔离 HTML 视图层（`plume-plugin-ui://`）的完整 `window.plume` Bridge 类型声明与 `:root` 实时主题 CSS 变量参考。
- **内存假宿主测试（`@plumeai/plugin-sdk/testing`）**：基于 Node `PassThrough` 直连真实线协议的 `createTestHarness`，免启动桌面窗口即可闭环测试工具、外部执行引擎（模型列举/流式回合/实时插话/取消）、受控子进程 `process.stdio` 桩处理器、CAS 工作区读写、密钥封装、权限拦截与取消信号。

## 快速上手：后端逻辑（`src/index.ts`）

```ts
import { definePlugin } from "@plumeai/plugin-sdk";

const plugin = definePlugin({
  id: "com.example.jira",
  version: "1.0.0",
  setup(ctx) {
    ctx.tool("issue_get", {
      async run(input, run) {
        const sealed = await ctx.settings.get<string>("token");
        const token = sealed ? await run.secrets.unseal(sealed) : "";
        await run.progress("正在拉取工单详情...");
        const resp = await run.fetch({
          url: `https://api.example.com/issues/${String(input.key ?? "")}`,
          headers: token ? { Authorization: `Bearer ${token}` } : undefined,
        });
        return { content: await resp.text() };
      },
    });

    ctx.onUIRPC("ping", async (args) => ({ ok: true, echo: args }));
  },
});

export default plugin;
```

> **stdio 约定**：插件进程运行时仅允许由 SDK 向 `stdout` 输出紧凑单行 LF JSON-RPC v2 帧；所有诊断日志请使用 `ctx.log(...)` 或写入 `stderr`（`plugin.run()` 也会自动重定向 `console.log` 至 `stderr`）。

## 隔离 HTML 视图（`ui/index.html`）

在前端脚本中引入类型声明即可获得完整 `window.plume` 自动补全：

```ts
/// <reference types="@plumeai/plugin-sdk/client" />

const res = await window.plume.remote.call<{ ok: boolean }>("ping", { from: "panel" });
await window.plume.notify({ message: `状态：${res.ok}`, level: "success" });
```

界面样式直接使用宿主注入的 `:root` 主题 CSS 变量（`--plume-bg`、`--plume-card`、`--plume-ink`、`--plume-ink-muted`、`--plume-accent`、`--plume-line`、`--plume-dark`），即可自动跟随亮暗切换与换肤。

## 内存假宿主测试（`test/plugin.test.ts`）

```ts
import assert from "node:assert/strict";
import test from "node:test";
import { createTestHarness } from "@plumeai/plugin-sdk/testing";
import plugin from "../src/index.ts";

test("issue_get fetches through net.fetch and reports progress", async () => {
  await using harness = await createTestHarness(plugin, {
    capabilities: ["settings.read", "secrets.unseal", "net.fetch"],
    handlers: {
      fetch: async (req) => ({ status: 200, body: `{"url":"${req.url}"}` }),
    },
  });

  const { result, progress } = await harness.callTool("issue_get", { key: "ENG-42" });
  assert.match(result.content ?? "", /ENG-42/);
  assert.equal(progress.length, 1);
});
```

## 外部执行引擎与受控子进程（v2.1）

在 `manifest.json` 中声明 `api: { "major": 2, "minMinor": 0, "maxMinor": 1 }`、`engines`（单插件最多 8 个）及 `process.stdio` 能力与可执行文件名白名单 `binaries`（1–16 项，禁止路径与通用 Shell 解释器）后，即可在不放宽插件自身 OS 硬沙箱的前提下，由宿主代理运行本机外部 CLI 并接入 Plume 原生对话流、审批卡与提问卡：

```ts
import { V2_1_RANGE, definePlugin } from "@plumeai/plugin-sdk";

const activeProcs = new Map<string, string>();

const plugin = definePlugin({
  id: "com.example.engine",
  version: "1.0.0",
  api: V2_1_RANGE,
  setup(ctx) {
    ctx.engine("default", {
      listModels: () => [
        {
          engineId: "default",
          modelId: "my-agent-pro",
          name: "My Agent Pro",
          contextWindow: 128_000,
          supportsThinking: true,
          supportsTools: true,
        },
      ],
      async runTurn(req, run) {
        const bin = await ctx.processStdio.resolve({ binary: "my-agent-cli" });
        if (!bin.found) {
          return { stopReason: "error", errorMessage: "my-agent-cli not found" };
        }

        const proc = await ctx.processStdio.spawn({
          binary: "my-agent-cli",
          args: ["--stdio"],
          cwd: req.cwd,
          sandboxMode: "workspace-write",
        });
        activeProcs.set(run.turnId, proc.procId);

        let reply = "";
        let resolveDone!: () => void;
        const done = new Promise<void>((r) => {
          resolveDone = r;
        });

        const off = ctx.processStdio.onEvent(proc.procId, (ev) => {
          if (ev.kind === "stdout" && ev.dataBase64) {
            const chunk = Buffer.from(ev.dataBase64, "base64").toString("utf8");
            reply += chunk;
            void run.emit({ kind: "text", text: chunk });
          } else if (ev.kind === "exit") {
            resolveDone();
          }
        });

        try {
          await ctx.processStdio.write(proc.procId, JSON.stringify({ prompt: req.text }) + "\n");
          await done;
          return { stopReason: run.signal.aborted ? "aborted" : "done", text: reply };
        } finally {
          off();
          activeProcs.delete(run.turnId);
          await run.processStdio.kill({ procId: proc.procId, force: true });
        }
      },
      async steerTurn(req) {
        const procId = activeProcs.get(req.turnId);
        if (!procId) return { accepted: false, message: "turn not active" };
        await ctx.processStdio.write(procId, JSON.stringify({ steer: req.text }) + "\n");
        return { accepted: true };
      },
      async cancelTurn(body) {
        const procId = activeProcs.get(body.turnId);
        if (procId) await ctx.processStdio.kill({ procId, force: true });
      },
    });
  },
});

export default plugin;
```

> **说明**：`run.processStdio` 与 `ctx.processStdio` 提供相同的 `resolve` / `spawn` / `write`（自动按 `180 KiB` 原始字节分块）/ `closeStdin` / `kill` / `onEvent` / `onAnyEvent` 接口，且 `run.processStdio.kill(...)` 在 `run.signal` 已中止的 `finally` 清理阶段会自动改用会话级取消信号，避免收尾强杀被误拒。回合内还可通过 `run.approve(...)`、`run.askHuman(...)`、`run.sessionStore` 与 `run.media.read(uri)`（自动按 `180 KiB` 原始字节分片读取，硬上限 `16 MiB`）直接复用 Plume 原生审批卡、提问卡、会话级 KV 与沙箱只读附件存储；`EngineTurnRequest` 同时支持可选字段 `systemPromptAppend`、`briefing`、`mcpServers` 及附件的 `mediaUri`。

使用 `createTestHarness` 免真实子进程闭环测试外部执行引擎与 `process.stdio`：

```ts
import assert from "node:assert/strict";
import test from "node:test";
import { createTestHarness } from "@plumeai/plugin-sdk/testing";
import enginePlugin from "../src/index.ts";

test("engine lists models and streams stdout via process.stdio", async () => {
  await using harness = await createTestHarness(enginePlugin, {
    capabilities: ["process.stdio"],
  });

  harness.onProcessStdio({
    resolve: ({ binary }) => ({ found: true, path: `/usr/local/bin/${binary}` }),
    spawn: () => ({ procId: "proc-1", pid: 4242, resolvedCwd: "/workspace" }),
    write: ({ procId, dataBase64 }) => {
      harness.emitProcessStdioEvent({
        procId,
        kind: "stdout",
        dataBase64: Buffer.from("hello from engine").toString("base64"),
      });
      harness.emitProcessStdioEvent({ procId, kind: "exit", exitCode: 0 });
      return { bytesWritten: Buffer.from(dataBase64, "base64").byteLength };
    },
    kill: () => ({ ok: true, exited: true, exitCode: 0 }),
  });

  const { models } = await harness.listEngineModels({ engineId: "default" });
  assert.equal(models[0]?.modelId, "my-agent-pro");

  const { result, events } = await harness.runEngineTurn({
    engineId: "default",
    modelId: "my-agent-pro",
    text: "ping",
  });
  assert.equal(result.stopReason, "done");
  assert.equal(result.text, "hello from engine");
  assert.equal(events.filter((e) => e.kind === "text").length, 1);
});
```

## 校验与安装

使用 Plume 自动生成的 `<DataDir>/bin/plume-plugin`（默认 `~/.plume-mygo/bin/plume-plugin`）：

```bash
~/.plume-mygo/bin/plume-plugin check .
~/.plume-mygo/bin/plume-plugin install .
```
