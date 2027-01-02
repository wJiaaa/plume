---
name: plume-plugin
description: 编写、校验、测试并本地安装 Plume v2 Go 原生二进制插件（runtime="native-bin"，可选隔离 HTML WebView 视图或原生轻槽位），覆盖 manifest.json v2、pkg/pluginsdk、window.plume 与 plume-plugin CLI 全闭环。
---

# Plume 插件 v2 开发技能（`$plume-plugin`）

你正在协助用户在 **Plume 原生桌面端插件体系 v2.15** 下从零设计、编写、测试、构建并本地安装一个插件。所有插件均严格遵循 **纯 v2.15 协议**（`manifestVersion: 2`、`runtime: "native-bin"`、`api: { major: 2, minMinor: 15, maxMinor: 15 }`，支持声明式 `roles` 角色契约、最小读取/命名空间隔离写入 `model.context` 契约，以及四轨正交契约 `hook.intercept` / `host.callback` / `hook.event` / `session.live`），宿主直接拒载 `maxMinor < 15` 旧插件，严禁使用任何旧版协议或已移除的 Node 插件轨道。

## 1. 技术栈与契约约束

| 维度 | 规范 |
| --- | --- |
| `manifest.runtime` | `"native-bin"`（唯一支持的后端执行轨道） |
| 后端 SDK | `github.com/wJiaaa/plume/pkg`（`pluginapi` / `pluginsdk` / `uischema`，Go ≥ 1.22，零第三方依赖、零 cgo） |
| 交付产物 | `bin/<os>-<arch>/plugin`（Windows 为 `plugin.exe`，≤ 256 MiB）+ 可选静态 `ui/`（≤ 32 MiB） |
| 构建参数 | 所有 Go 命令必须显式设置 `GOWORK=off` 与 `CGO_ENABLED=0` |
| 单元测试 | `github.com/wJiaaa/plume/pkg/pluginsdk/plugintest`（`plugintest.New` 内存管道假宿主） |

---

## 2. 目录布局与 `manifest.json` v2 模板

插件根目录名**必须精确等于 `manifest.id`**（反向域名格式，如 `com.example.weather`，严禁占用保留命名空间 `plume.*`，目录内严禁任何符号链接）：

```text
<plugin-id>/
├── manifest.json            # manifestVersion: 2，<= 128 KiB，严格 UTF-8 无重复键
├── go.mod                   # go 1.22.0，require github.com/wJiaaa/plume/pkg
├── main.go                  # Go 后端入口（pkg/pluginsdk）
├── main_test.go             # 内存假宿主单测（pkg/pluginsdk/plugintest）
├── bin/<os>-<arch>/plugin   # runtime="native-bin" 必需（Windows 为 plugin.exe），<= 256 MiB
├── dist/build.json          # {"sdkVersion":"2.15.0", ...} 构建元信息
├── ui/                      # 可选：隔离 HTML 视图静态资产（须全部登记到 uiAssets 白名单）
│   ├── index.html
│   └── app.js / app.css
├── skills/                  # 可选：随插件附带的 Agent 技能
├── .mcp.json                # 可选：随插件附带的受管 MCP 连接器
├── icon.png                 # 可选：<= 2 MiB
└── README.md                # 建议提供：安装说明与权限说明
```

插件默认拿不到名字像密钥的环境变量（如 `OPENAI_API_KEY`、`GITHUB_TOKEN`）。优先在插件设置页让用户填写，并用 `secrets.seal` / `secrets.unseal` 保存；确实要读环境变量时，在 `manifest.json` 顶层写 `"env": ["OPENAI_API_KEY"]`，安装时会列给用户确认。旧版 Plume 会拒收带 `env` 的清单，不需要就不要写。

### 2.1 Go 原生二进制（`runtime: "native-bin"`）最小 `manifest.json`

```json
{
  "manifestVersion": 2,
  "id": "com.example.hello",
  "version": "0.1.0",
  "displayName": "Hello Plume",
  "description": "演示 Go 原生后端工具与隔离 HTML 面板的 Plume v2 插件。",
  "api": { "major": 2, "minMinor": 15, "maxMinor": 15 },
  "runtime": "native-bin",
  "artifacts": {
    "darwin-arm64": {
      "path": "bin/darwin-arm64/plugin",
      "sha256": "<64位小写hex>"
    }
  },
  "uiAssets": [
    { "path": "ui/index.html", "sha256": "<64位小写hex>" }
  ],
  "activation": { "mode": "onDemand" },
  "callbacks": ["app.quitting"],
  "events": ["turn.started", "turn.finished", "session.archived"],
  "tools": [
    {
      "name": "hello_fetch",
      "title": "Hello Fetch",
      "description": "调用受控网络代理拉取示例数据并返回摘要。",
      "readOnly": true,
      "inputSchema": {
        "type": "object",
        "additionalProperties": false,
        "properties": {
          "query": { "type": "string", "description": "查询关键词" }
        },
        "required": ["query"]
      }
    }
  ],
  "capabilities": [
    { "name": "settings.read", "reason": "读取插件配置" },
    { "name": "net.fetch", "domains": ["api.example.com"], "reason": "访问外部只读接口" }
  ],
  "uiSlots": [
    { "kind": "panel", "id": "main-panel", "title": "Hello 面板", "entry": "ui/index.html" }
  ]
}
```

> 多平台分发时在 `artifacts` 中按平台键（`"darwin-arm64"`、`"darwin-amd64"`、`"linux-amd64"`、`"linux-arm64"`、`"windows-amd64"`、`"windows-arm64"`）分别登记 `bin/<os>-<arch>/plugin`（Windows 为 `.exe`）与对应 SHA-256。
>
> **v2.15 事件/回调/实时流与 `model.context` 声明要点**：
> - `callbacks`（`host.callback`，仅 `request`）：`alarm.fired`（`alarms.manage`）、`notification.clicked`（`ui.notifications`）、`shortcut.triggered`（`global.shortcut`）、`turn.recovered`（`sessions.read`）、`app.quitting`；
> - `events`（`hook.event`，仅 `notify`，均必带 `sessionId`）：`session.{opened,closed,deleted,archived,truncated,workspace_changed,focus_changed}`、`turn.{started,finished}`、`telemetry.event`；
> - `session.observe`（`session.live`，仅 `notify`）：在 `capabilities` 中声明 `{ "name": "session.observe", "scope": "all" | "owned" | "all-drafts" | "owned-drafts" }`（省略 `scope` 等价 `"all"`）；`*-drafts` 接收 50ms 节流 `textDelta` 须配套对应作用域 `sessions.read` 或 `session.manage`；远程审批与问答响应声明 `{ "name": "session.manage" }`（仅开放 `respond`/`answer`，发消息与停止走 `sessions.write/send` 与 `sessions.write/stop`）；
> - `interceptors`（`hook.intercept`，仅 `request`）：`prompt.submit` / `model.context` / `context.compact` 仅 `before`；`tool.approve` 仅 `before` / `prompt`（可同插件分别声明）；`tool.execute` 允许 `before` / `after` / `both`；`step.end` 仅 `after`。

---

## 3. 最小代码模板

### 3.1 Go 原生后端（`main.go`）与 `plugintest` 闭环

完整的 Go SDK 服务端注册、宿主能力客户端与 `plugintest` 内存单测模板详见参考文档 `references/go-sdk.md`。

### 3.2 隔离 HTML 视图（`ui/index.html`，可选）

Go 原生插件同样支持通过隔离 WebView（`plume-plugin-ui://`）渲染富交互界面；宿主自动注入实时主题 CSS 变量与 `window.plume` Bridge，页面调用 `window.plume.remote.call(...)` 直接转发至 Go 后端的 `ui.rpc` 处理器：

```html
<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <style>
    body {
      margin: 0; padding: 16px;
      background: var(--plume-bg); color: var(--plume-ink);
      font-family: var(--plume-font-sans);
    }
    .card {
      background: var(--plume-card); border: 1px solid var(--plume-line);
      border-radius: var(--plume-radius); padding: 12px;
    }
    button {
      background: var(--plume-accent); color: #fff; border: none;
      border-radius: 6px; padding: 6px 12px; cursor: pointer;
    }
  </style>
</head>
<body>
  <div class="card">
    <p id="status">就绪</p>
    <button id="btn">调用后端</button>
  </div>
  <script>
    document.getElementById("btn").addEventListener("click", async () => {
      const res = await window.plume.remote.call("ping", { at: Date.now() });
      document.getElementById("status").textContent = JSON.stringify(res);
      await window.plume.notify({ message: "调用成功", level: "success" });
    });
  </script>
</body>
</html>
```

---

## 4. 双层 UI 选型原则

1. **第一层：受控 TSX / 隔离 HTML 视图槽位**
   - 适用槽位与 `presentation` 矩阵（以 `pkg/pluginapi.SupportsUISlotPresentation` 为唯一事实源）：
     - `presentation: "tsx"`（**推荐用于原生体验**）：覆盖 **10** 个槽位（`page`、`page_sidebar`、`panel`、`settings`、`modal`、`tool_card`、`request_card`、`code_block`、`agent_delivery`、`conversation_card`，**含 `modal` 与 `page_sidebar`，显式排除 `document_viewer`**），需提供非空 `entry` 与受验 `uiAssets`，经宿主 `tsxhost` 零 WebView 原生渲染；
     - `presentation: "html"`（可挂载视图槽位默认）：覆盖全部 **9** 个 `IsMountableViewSlot`（`page`、`panel`、`settings`、`tool_card`、`request_card`、`code_block`、`document_viewer`、`agent_delivery`、`conversation_card`，**不含 `modal` 与 `page_sidebar`**），需提供非空 `entry` 与受验 `uiAssets`，经隔离 WebView（`plume-plugin-ui://`）渲染；
     - 外置 `modal` 与 `page_sidebar` 仅支持显式 `"tsx"`（已退役大页/弹窗/侧栏的 `presentation: "declarative"`）。
   - HTML 视图必须使用 `:root` 实时主题 CSS 变量（`--plume-bg`、`--plume-card`、`--plume-ink`、`--plume-ink-muted`、`--plume-accent`、`--plume-line`、`--plume-dark`），禁止硬编码浅/暗固定背景色。
   - 所有跨边界交互通过 `window.plume` Bridge（`remote.call`、`settings`、`store`、`sessionStore`、`session`、`notify`、`openPanel`/`closePanel`、`openSession`、`openExternal`、`draftInSession`、`send`、`mediaUrl`、`resize`、`request.*`）；严禁引入外域 CDN 脚本（CSP 仅放行 `'self'`）。
2. **第二层：原生轻槽位（零 WebView 开销）**
   - 高频微控件一律使用零 WebView 原生轻槽位：零 IPC 声明（`tool_line`、`skin`、`reply_transform`）、菜单与接管者（`session_menu_item`、`queue_action`、`quote_action`、`mentions`、`link_opener`、`terminal_opener`、`terminal_runner`），以及 16 个声明式轻槽位（`composer_item`、`composer_chip`、`composer_above`、`session_toolbar`、`turn_footer`、`reply_action`、`environment_section`、`session_mark`、`welcome_line`、`composer_hint`、`native_settings`、`general_settings`、`rail_meter`、`start_pane_item`、`sidebar_footer_item`、`home_backdrop`（首页背景：只声明像素小图与运动方式，宿主负责绘制）），统一走精简版 `pkg/uischema`（13 种轻量节点、64 KiB 预算）。

---

## 5. 必须遵守的协议与安全红线

1. **绝不向 `stdout` 写日志**：`stdout` 专用于单行紧凑 LF JSON-RPC v2 帧（单帧 ≤ 32 MiB、控制面/工具/钩子/UI 载荷 ≤ 256 KiB、JSON 深度 ≤ 16），所有调试输出必须写到 `os.Stderr`。
2. **优先走宿主受控能力网关**：外部插件由宿主经不可变 staging 与环境净化受控启动；对外 HTTP(S) 请求建议优先声明 `net.fetch` 及精确域名白名单并经 `run.Fetch(...)` 发起，自动复用宿主抗 SSRF、脱敏与统一代理策略。
3. **工作区文件乐观 CAS**：写工作区文件必须走 `run.Workspace().FileReadLock(ctx, path)` 获取 `stamp` 后再 `run.Workspace().FileCommit(...)`，避免跨进程竞态覆盖。
4. **敏感凭据加密存储**：API Token 等密钥必须经 `run.Secrets().Seal` 加密后存入 `settings`，使用时经 `run.Secrets().Unseal` 解密，严禁明文落盘。
5. **最小权限原则**：`capabilities` 仅声明实际需要的能力与域名；默认使用 `activation: { mode: "onDemand" }`，仅在跨会话观察、供应商源或后台守护任务时申请 `onStartup`。

---

## 6. `plume-plugin` CLI 开发闭环

Plume 启动时会自动在动态数据目录 `<DataDir>/bin/plume-plugin` 生成可执行入口（默认 `~/.plume-mygo/bin/plume-plugin`，若环境变量 `PLUME_MYGO_HOME` 已设置则为 `$PLUME_MYGO_HOME/bin/plume-plugin`，Windows 为 `.cmd`）。

按以下顺序完成开发与验收闭环：

1. **初始化脚手架**：
   - `<DataDir>/bin/plume-plugin init --id <plugin-id> --name "<显示名>" <dir>`（本地离线开发可传 `--sdk-replace <plume-repo>/pkg`）。
2. **先跑内存假宿主测试**：
   - `<DataDir>/bin/plume-plugin test .`（基于 `pkg/pluginsdk/plugintest`，自动注入 `GOWORK=off CGO_ENABLED=0`）。
3. **构建不可变二进制并回写 SHA-256**：
   - `<DataDir>/bin/plume-plugin build .`（零 cgo 构建当前平台二进制、扫描 `ui/` 静态资源并自动回写 `manifest.json` 与 `dist/build.json`；交叉编译可传 `--os` 与 `--arch`）。
4. **严格静态校验**：
   - `<DataDir>/bin/plume-plugin check .`（核验 `manifest.json` v2 Schema、产物与 `uiAssets` SHA-256、`dist/build.json` 与目录无软链）。
5. **本地安装与热加载验证**：
   - `<DataDir>/bin/plume-plugin install .`（原子安装至 `<DataDir>/local-plugins/<id>`；本地目录无签名时经清单与 SHA-256 校验默认信任，自动热加载生效）。
   - 迭代调试可使用 `<DataDir>/bin/plume-plugin dev .` 或 `export PLUME_PLUGIN_PATHS="<绝对路径>"`。
   - 准备公开发布到市场时再使用 `<DataDir>/bin/plume-plugin sign` 与 `<DataDir>/bin/plume-plugin pack`。
