# 已移除左侧活动栏（Left Icon Rail）功能清单

> 记录时间：2026-12-06  
> 目的：将主窗口最左侧原 48px 竖直图标活动栏（`app-rail`）中的所有功能入口完整归档后从界面移除，主布局切换为无 Rail 极简两栏风格（外层柔和浅灰顶栏 + 左侧栏与独立悬浮圆角主卡片，顶栏左上排布 `[侧栏] [←] [→] [🔍]`，「设置」固定在侧栏左下角）。

---

## 1. 功能清单总览

原左侧活动栏按上下两段排布，共包含 **10 个常驻图标入口** 与 **1 个条件显示入口**（合计 11 项）：

### 上段：主页面导航区（原 `rail-primary`）

| 顺序 | 名称 | 原图标 | 功能说明 | 核心源码位置 | 移除后的替代入口 |
|---|---|---|---|---|---|
| 1 | **对话**（Chats） | 对话气泡 | 切回默认对话主工作区（关闭独立页与设置弹窗）。 | `internal/app/sidebar/extensions/ext_hub_host.go`（`PageChats`） | 主界面默认即对话区；独立页可通过顶栏「后退」或 `Esc` 返回。 |
| 2 | **插件市场 / 扩展**（Extensions Hub） | 商店 | 独立全页工作区，统一管理**插件**、**技能（SKILL.md）**与**连接器（MCP Server / OAuth）**：包含在线目录浏览/搜索/安装/卸载、本地个人与项目技能开关/编辑器/同名冲突 Diff、MCP 服务配置与挂起钩子数量角标。 | `internal/app/sidebar/extensions/`、`internal/app/sidebar/extensions/market/` | 顶栏 `🔍` 或快捷键 `⌘K` / `Ctrl+K` 搜索「扩展 / 插件市场」。 |
| 3 | **拉取请求**（Pull Requests） | PR 分支箭头 | 内置插件 `plume.pull-requests` 贡献的独立页：对接 GitHub / GitLab 账号，查看 PR 列表、Diff 详情与评论审阅，原入口带「等你审查」待处理计数红点角标。 | `internal/app/shell/builtin/vcs/pullrequests/`、`internal/plugin/builtin/vcs/pullrequests/` | `⌘K` / `Ctrl+K` 搜索「拉取请求」。 |
| 4 | **定时任务 / 自动化**（Scheduled） | 时钟 | 内置插件 `plume.scheduled` 贡献的独立页：创建、编辑、启停和手动触发定时/周期任务，查看运行记录与失败原因，原入口带未查看失败红点角标。 | `internal/app/shell/builtin/scheduled/`、`internal/plugin/builtin/scheduled/` | `⌘K` / `Ctrl+K` 搜索「定时任务」。 |
| 5 | **画廊**（Gallery） | 多图相册 | 内置插件 `plume.image` 贡献的独立页：按日期归档展示 AI 生成图片作品，支持实时多词筛选、全页作品详情预览与二次改图回写。 | `internal/app/shell/builtin/ops/image/gallery.go`、`internal/plugin/builtin/ops/image/` | `⌘K` / `Ctrl+K` 搜索「画廊」。 |
| 6 | **SSH 主机**（SSH Hosts） | 堆叠服务器 | 内置插件 `plume.ssh` 贡献的独立页：管理远程 SSH 主机配置、5 秒实时系统指标监控、处理待审批的 `ssh_run` 远程命令（原入口带待批计数红点角标）。 | `internal/app/shell/builtin/ops/ssh/`、`internal/plugin/builtin/ops/ssh/` | `⌘K` / `Ctrl+K` 搜索「SSH 主机」。 |

### 下段：系统工具区（原 `rail-bottom`）

| 顺序 | 名称 | 原图标 | 功能说明 | 核心源码位置 | 移除后的替代入口 |
|---|---|---|---|---|---|
| 7 | **全局搜索 / 命令面板**（Search / Cmd+K） | 放大镜 | 唤起全局命令面板：模糊搜索历史会话、快速新建项目对话、打开文件/Git/终端面板、跳转各独立页、执行插件动作。 | `internal/app/desktop/overlays/overlays.go` | **已迁至窗口顶栏左上角**（`[侧栏] [←] [→]` 右侧的 `🔍` 图标按钮），同时支持 `⌘K` / `Ctrl+K`。 |
| 8 | **通知中心**（Notifications） | 铃铛 | 打开通知中心气泡弹层：汇总待查看的失败/完成会话、插件高优先级审批通知（如 SSH 待批命令）、未读强调色状态点与一键跳转/清空。 | `internal/app/desktop/overlays/overlays_popovers.go`、`internal/app/desktop/overlays/overlays_toast.go` | 运行中仍以顶部原生 Toast 提醒；通知中心浮层逻辑保留在 `overlays_popovers.go` 供后续接入新位置。 |
| 9 | **换肤工坊**（Skin Studio） | 调色盘 | 悬停 120ms 弹出快捷皮肤/明暗切换浮层；点击打开换肤工坊模态弹窗，支持内置色调皮肤应用、保存/删除自定义皮肤、JSON 导出导入及「让 AI 设计皮肤」。 | `internal/app/panel/skinstudio/`、`internal/core/skinstudio/` | `⌘K` / `Ctrl+K` 搜索「换肤工坊」，或「设置 › 外观 › 打开换肤工坊」。 |
| 10 | **应用更新提示**（条件显示） | 圆形下载箭头 | 仅在检测到新版本、下载中、暂停或准备就绪时显示，点击弹出更新进度/重启安装弹窗。 | `internal/app/desktop/updater/` | 侧栏左下角「设置」按钮右侧以小圆点轻提示；也可从应用菜单「检查更新…」或「设置 › 关于」进入。 |
| 11 | **设置**（Settings） | 齿轮 | 打开全局设置模态弹窗（外观、常规、模型、快捷键、插件、工作树、存储、归档、关于等全部配置项）。 | `internal/app/settings/` | **已迁至左侧栏最左下角**的固定 `⚙ 设置` 按钮行（常驻侧栏与窄窗抽屉均可见），同时支持 `⌘,` / `Ctrl+,`。 |

---

## 2. 界面变更与保留说明

1. **仅移除左侧 48px 活动栏外壳**：底层插件运行时、独立主舞台页渲染器（`RailPageContributor` / `ExtensionsHub`）、`SkinStudio`、通知数据源与命令面板均保持完整可用，不破坏插件体系与已有能力。
2. **新增界面归属**：
   - **全局搜索**：合并至窗口左上角工具栏，按 `[侧栏切换] [后退] [前进] [搜索]` 排列。
   - **全局设置**：固定置底在侧栏左下角（`sidebar-footer`），无多余分隔线装饰，视觉干净利落。
3. **后续回迁指引**：若后续希望在侧栏顶部（`新对话` 下方）重新露出「自动化（定时任务）」「插件市场」等高频入口，只需在 `internal/app/sidebar/rail/sidebar_shell.go` 的 `buildSidebarInner` 顶部追加轻量导航行，分别调用 `a.OpenPluginRailPage("scheduled")` 或 `a.AgentRuntime.SidebarNav.SwitchTo(stateext.PageExtensions)` 即可。
