# `@plumeai/plugin-sdk`

Plume 原生桌面端插件体系 **v2** 的官方纯 TypeScript / Node 24 ESM SDK（**零外部运行时依赖**）：

- **运行与打包约定**：直接执行 `.ts` 源码与运行内置单测（`npm test`，即 `node --test test/sdk.test.mjs`）要求 Node `>=22.18.0`（对齐原生 TypeScript 类型擦除执行）；正式发布的插件由 esbuild 打包为不可变单文件 ESM `dist/index.mjs`（零 `node_modules`、零 `.node` 原生扩展），由 Plume 托管 Node 运行时在 OS 沙箱内加载。

- **主入口（`@plumeai/plugin-sdk`）**：完整 v2 线协议类型（29 个 `Op`、18 个稳定 `ErrorCode`、42 个 `Capability`、`ManifestV2`、`HostAction`、`ToolLineRule`）与四通道并发 `PluginServer` / `definePlugin`。
- **前端桥接类型（`@plumeai/plugin-sdk/client`）**：隔离 HTML 视图层（`plume-plugin-ui://`）的完整 `window.plume` Bridge 类型声明与 `:root` 实时主题 CSS 变量参考。
- **内存假宿主测试（`@plumeai/plugin-sdk/testing`）**：基于 Node `PassThrough` 直连真实线协议的 `createTestHarness`，免启动桌面窗口即可闭环测试工具、CAS 工作区读写、密钥封装、权限拦截与取消信号。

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

## 校验与安装

使用 Plume 自动生成的 `<DataDir>/bin/plume-plugin`（默认 `~/.plume-mygo/bin/plume-plugin`）：

```bash
~/.plume-mygo/bin/plume-plugin check .
~/.plume-mygo/bin/plume-plugin install .
```
