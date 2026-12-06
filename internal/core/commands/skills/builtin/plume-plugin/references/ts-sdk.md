# `@plumeai/plugin-sdk`（TypeScript / Node + HTML）完整参考

## 1. 导出子路径

| 导入路径 | 用途 |
| --- | --- |
| `@plumeai/plugin-sdk` | 后端服务端 `definePlugin`、`PluginServer`、`serveStdio`、`PluginError`、全部 29 `Op` / 18 `ErrorCode` / 42 `Capability` 与 `ManifestV2` 类型 |
| `@plumeai/plugin-sdk/client` | 隔离 HTML 页面前端 `window.plume` Bridge 类型声明与 `:root` 主题 CSS 变量列表 |
| `@plumeai/plugin-sdk/testing` | 纯内存 `PassThrough` 假宿主 `createTestHarness(plugin, opts)` |

## 2. `PluginContext` 注册与宿主通信入口

- **业务处理器注册**：
  - `ctx.tool(name, { description?, aliases?, inputSchema?, run(input, run) })`
  - `ctx.onHook(event, handler)`（`session.opened` / `session.closed` / `session.deleted` / `session.archived` / `session.stopped` / `context.reset` / `turn.finished`）
  - `ctx.onIntercept(hook, phase, handler)`（`prompt.submit` / `model.context` / `tool.approve` / `tool.execute` / `step.end` / `context.compact`；`phase` 为 `"before"` / `"after"` / `"both"`）
  - `ctx.onCommand(name, handler)` / `ctx.onCommandList(handler)`
  - `ctx.onMention(handler)`
  - `ctx.onProvider({ list, save, remove, failed })`
  - `ctx.onResource(scheme, { list, read })`
  - `ctx.onService(serviceName, handler)`
  - `ctx.onSessionEvent(handler)` / `ctx.onStateSync(handler)`
  - `ctx.onUIMount(handler)` / `ctx.onUIUnmount(handler)` / `ctx.onUIRPC(method, handler)` / `ctx.onUIAction(handler)`
- **状态与通知**：
  - `ctx.settings.get/getEntry/set`
  - `ctx.store.get/getEntry/set/delete`
  - `ctx.sessionStore.get/getEntry/set/delete/forSession`
  - `ctx.secrets.seal/unseal`
  - `ctx.publishUI({ surfaceId, slotId?, revision?, document?, event?, payload? })`
  - `ctx.hostAction({ kind, target?, payload?, gestureToken? })`
  - `ctx.syncTools(tools)` / `ctx.notifyProviderChanged(reason?)` / `ctx.emitStateSync(body)`
  - `ctx.log(...args)`（安全写 `stderr`）

## 3. `ToolRunContext` 单次工具调用能力

- 上下文属性：`run.call`、`run.callId`、`run.tool`、`run.sessionId`、`run.cwd`、`run.readOnly`、`run.permissionMode`、`run.shell`、`run.signal`（收到宿主 `cancel` 或超时立即中止）。
- 流式进度：`await run.progress("阶段说明")` 或 `await run.progress({ stage, percent, message, stream, chunk })`。
- 工作区 CAS：`run.workspace.read(path)`、`run.workspace.fileReadLock(path)`、`run.workspace.fileCommit({ path, content, expectedStamp, create })`、`run.workspace.scratchWrite(name, content)`、`run.workspace.artifactSpill(name, content, mimeType)`、`run.workspace.git(req)`。
- 沙箱与交互：`run.exec(req)`、`run.approve(req)`、`run.askHuman(req)`、`run.fetch(req)`（支持 `resp.body`、`await resp.text()`、`await resp.json()`）。
- 扩展域：`run.secrets`、`run.settings`、`run.store`、`run.sessionStore`、`run.sessions`、`run.model`、`run.media`、`run.service(service, method, payload)`。

## 4. 隔离 HTML 页面 `window.plume` Bridge

| API | 说明 |
| --- | --- |
| `window.plume.remote.call(method, args)` | 经宿主核验 `CallerPage` 后转发到后端 `ui.rpc` |
| `window.plume.settings.get / set / subscribe` | 读写并订阅插件设置 |
| `window.plume.store.get / subscribe` | 只读查询与订阅插件持久化 KV |
| `window.plume.sessionStore.get / subscribe` | 查询与订阅会话临时 KV |
| `window.plume.session.current / subscribe` | 读取并订阅当前绑定会话摘要 |
| `window.plume.notify(msgOrOpts)` | 触发宿主 Toast 通知 |
| `window.plume.openPanel / closePanel` | 打开或关闭右侧插件面板（打开需手势令牌） |
| `window.plume.openSession / openExternal` | 切会话或打开 `http(s)` 外链（需手势令牌） |
| `window.plume.draftInSession / send` | 填草稿或发送消息（需手势令牌，`send` 限顶层卡片） |
| `window.plume.mediaUrl(uri)` | 将 `media://<id>` 转为隔离页安全展示 URL |
| `window.plume.resize(height)` | 申报内嵌卡片高度（`32..2400` px） |
| `window.plume.request.answer / decline / allowAuto` | `request_card` 提交用户答复或决策 |

## 5. `createTestHarness` 内存闭环测试模板

```ts
import assert from "node:assert/strict";
import test from "node:test";
import { PluginError } from "@plumeai/plugin-sdk";
import { createTestHarness } from "@plumeai/plugin-sdk/testing";
import plugin from "../src/index.ts";

test("unauthorized capability returns permission_denied", async () => {
  await using h = await createTestHarness(plugin, { capabilities: [] });
  await assert.rejects(
    () => h.callTool("hello_fetch", { query: "plume" }),
    (err: unknown) => err instanceof PluginError && err.code === "permission_denied",
  );
});

test("CAS file commit rejects stale FileStamp with busy", async () => {
  await using h = await createTestHarness(plugin, {
    capabilities: ["workspace.file_read_lock", "workspace.file_commit"],
    workspaceFiles: { "README.md": "v1" },
  });
  // 测试中途可通过 h.setWorkspaceFile("README.md", "v2") 制造并发写冲突。
  assert.equal(h.getWorkspaceFile("README.md")?.content, "v1");
});
```
