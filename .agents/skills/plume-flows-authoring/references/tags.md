# Plume 云舟标签受控词表

Plume 采用**「1 个全局类型标签 + 1–2 个项目级模块标签」**的两层打标法，严禁随意造近义词、状态词或一次性临时标签。

---

## 1. 全局类型标签（固定 3 个，直接复用，不新增）

| 标签名 | 颜色 | 说明 |
|---|---|---|
| `Bug` | `#e37b7b` | 缺陷修复（对应 `Bug` 清单） |
| `需求` | `#eb9658` | 新功能与交互改版（对应 `需求` / `Plume 功能实现计划`） |
| `优化` | `#aec945` | 体验打磨、性能优化与工程治理（对应 `优化` 清单） |

规则：每张顶层任务与子任务**必须恰好打 1 个**全局类型标签。

---

## 2. Plume 项目级模块标签（受控词表）

按仓库 `internal/` 与工程域划分，创建在 **Plume 项目下**（`--project-id <plume-project-id>`），单张任务打 **1–2 个主模块标签**（最多不超过 3 个）：

| 标签名 | 推荐色值 | 对应仓库目录 / 职责范围 |
|---|---|---|
| `chat` | `#4c8bf5` | `internal/app/chat/`（对话流、输入框、排队消息、Markdown 渲染、审批卡片） |
| `sidebar` | `#6366f1` | `internal/app/sidebar/`（左侧栏导航、项目树、会话列表卡片） |
| `panel` | `#8b5cf6` | `internal/app/panel/`（右侧多标签面板、文件预览、Git Diff、内嵌终端） |
| `settings` | `#64748b` | `internal/app/settings/`（设置中心、模型/供应商配置、快捷键与偏好） |
| `desktop` | `#0ea5e9` | `internal/app/desktop/`、`internal/app/shell/`、`internal/infra/platform/`（主窗/副窗、毛玻璃、托盘、系统桥接） |
| `ui` | `#ec4899` | `internal/ui/`（tokens、atoms、molecules、engines、主题与动效系统） |
| `core` | `#10b981` | `internal/core/`、`internal/infra/storage/`（Agent 运行时、LLM、会话存储、工作区） |
| `plugin` | `#f59e0b` | `internal/plugin/`、`pkg/`（插件微内核、SDK、内置插件、沙箱与挂载） |
| `ota` | `#14b8a6` | 跨平台在线更新、差分更新与发版链路（`scripts/release/` 及更新模块） |
| `ci` | `#78716c` | `scripts/ci/`、`scripts/e2e/`、`Makefile`（静态门禁、并发测试、后台 E2E） |
| `docs` | `#94a3b8` | `docs/adr/`、`docs/features/`、`AGENTS.md`、`.agents/skills/`（规范与架构文档） |

---

## 3. 标签管理铁律

1. **查询优先**：打标前始终同时执行 `tag list --global --json` 和 `tag list --project-id <pid> --json`，以线上实时返回的 `id` 为准。
2. **禁止表达非模块维度**：
   - 不建 `P0`/`紧急` 标签（用 `--priority` 字段）；
   - 不建 `进行中`/`待测试`/`已完成` 标签（用 `--running`、`--completed` 与评论表达）；
   - 不建重复近义词（如 `UI优化`、`前端`、`聊天`、`侧栏`）。
3. **新建确认**：若词表内模块标签尚未在 Plume 项目中初始化，或确实需要新增词表外的新领域标签，**必须先向用户列出拟建名称、色值与范围，获批后再执行**：

```bash
FLOWS_CLI_PROFILE=plume flows-cli tag create \
  --project-id "<project-id>" \
  --name "chat" \
  --color "#4c8bf5" --json
```
