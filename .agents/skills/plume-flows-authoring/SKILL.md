---
name: plume-flows-authoring
description: >-
  Plume 团队云舟（Flows）建单与任务拆解规范。当用户要求在 Plume 云舟中新建或整理任务（Bug/需求/优化/计划）、编写或改写任务描述、拆分或排序子任务、创建或维护 Todo 项、查询或新建标签时使用。本 Skill 专为 Plume 小团队协作设计，优先于全局通用 Flows Skill。
---

# Plume 云舟建单与拆解规范

让每一个进入云舟的卡片都满足一条最基本的协作标准：**协作者打开卡片 30 秒内，不用翻聊天记录、不用先读源码，就能看懂「是什么问题、要做成什么样、怎么拆分推进、怎么算做完」。**

## 基础环境约定

- **固定 Profile**：所有 `flows-cli` 命令必须显式带 `FLOWS_CLI_PROFILE=plume`，禁止使用默认 profile 或 `flows-mcp`。
- **动态取 ID**：项目 ID、清单 ID、标签 ID、成员 ID 一律通过 `flows-cli` 现场查询获取，不凭记忆猜，也不在仓库文档里写死内部 ID。
- **优先使用 Plume 本地规范**：本仓库内云舟协作按 `.agents/skills/plume-flows-*` 执行，不套用外部通用审批流程。
- **脱敏红线**：任务描述、Todo 和子任务标题中严禁写入本机绝对路径（如个人家目录路径）、凭据/Token、私有内网 IP 或真实个人隐私数据；代码引用一律写仓库相对路径。

```bash
# 建单前常用上下文查询
FLOWS_CLI_PROFILE=plume flows-cli project list --json
FLOWS_CLI_PROFILE=plume flows-cli board show --project-id <project-id> --json
FLOWS_CLI_PROFILE=plume flows-cli tag list --global --json
FLOWS_CLI_PROFILE=plume flows-cli tag list --project-id <project-id> --json
FLOWS_CLI_PROFILE=plume flows-cli project members --project-id <project-id> --json
```

---

## 1. 清单落位、标题与优先级

### 清单落位（仅使用 4 个固定清单，不随意建新清单）

| 清单名称 | 适用范围 |
|---|---|
| `Bug` | 功能异常、视觉错位、崩溃、性能退化、与预期不一致的缺陷 |
| `需求` | 新功能、交互改版、新增能力或明确的产品行为变更 |
| `优化` | 现有可用能力的体验打磨、性能优化、代码/架构治理与工程改进 |
| `Plume 功能实现计划` | 跨周/跨模块的阶段性大目标或史诗父任务（通常下挂多个子任务） |

### 标题规范

- 长度控制在 **15–35 字**，采用 **「模块/界面对象 + 具体现象或目标动作」**，一眼看懂在说什么。
- **不要加 `[Bug]`、`[优化]`、`#028` 这类冗余前缀**（类型由清单与标签承载，编号由云舟任务 ID 自动生成）。
- 避免空泛标题：如「样式优化」「修复侧栏问题」应改为「侧边栏带描边会话卡片文字与胶囊垂直偏下」「统一输入框多引擎模型切换浮层交互」。

### 优先级（`--priority` 仅支持以下 4 个枚举）

| 枚举值 | 判定标准 |
|---|---|
| `最高` | 阻塞核心主流程、崩溃/白屏、数据丢失或安全红线问题 |
| `较高` | 高频界面明显回归、严重影响日常使用体验或当前版本关键目标 |
| `普通` | 常规需求、常规优化、局部或低频 Bug（**默认选此项**） |
| `较低` | 锦上添花、非紧急细节打磨，可随时延后 |

---

## 2. 任务描述规范（描述给全员看，排查评论给开发看）

按任务类型套用 [任务描述模板](./references/templates.md)，严格执行三条硬红线：

1. **纯人话、短小精悍（目标 150–400 字，原则上不超过 500 字）**：
   - 第一屏必须让任何协作者在 15–30 秒内看懂：**遇到了什么现象/痛点 → 怎么复现或涉及什么场景 → 期望做成什么样与怎么算验收通过**。
   - 媒体取证用原生上传：复现截图用 `task file upload-inline-image`，录屏/样本用 `task attachment upload`，正文只用 1–2 句概括关键现象。
2. **描述正文严格禁止出现以下 6 类内容**：
   - ❌ 具体函数名、结构体名、代码行号与源码片段；
   - ❌ 长篇源码根因分析、逐文件修改方案或测试命令行；
   - ❌ 旧 `docs/` 风格的元数据头（如 `# #030`、创建时间、状态、完成进度、`Agent 必读`）；
   - ❌ 在描述里手写 `- [ ]` 阶段执行表（如 `Phase A / B / C`、`A1..C3`）——拆解一律用云舟原生 **子任务** 或 **Todo**；
   - ❌ 逐帧录屏流水账或整屏终端报错；
   - ❌ 整篇粘贴的 `docs/` 文档，以及本机绝对路径、凭据等敏感信息。
3. **已有源码排查结论一律发成「第一条排查评论」**：
   - 如果建单前已经定位出代码根因或梳理出技术方案，**绝不塞进任务描述正文**；建完卡片后，立即调用 `task comment add --stdin` 将精炼后的根因与仓库相对路径/行号发成该任务的第一条排查评论（按 `plume-flows-lifecycle` 根因评论模板）。
4. **与仓库 `docs/` 清理双轨**：
   - 新 Bug、新需求、常规优化**只建云舟**，不再同步新建 `docs/issues/` 或 `docs/requirements/` 文件。
   - 仅长期架构决策（`docs/adr/`）或长期产品/设计规格（`docs/features/`）落入代码仓库；云舟任务描述里只放**核心摘要 + 仓库相对路径**，禁止整篇复制粘贴。

---

## 3. 子任务 vs Todo：合理拆分原则

**不要把一大坨事情塞在单张卡里什么都不拆，也不要为了凑格式硬拆。** 按以下边界决定用子任务、Todo 还是不拆：

| 维度 | 拆「子任务」（Subtask） | 建「Todo」（Checklist） | 两者都不拆 |
|---|---|---|---|
| **核心定位** | 可独立交付、独立验证、独立排期的**工作单元** | 同一张卡内的**执行步骤与自查验收点** | 极小单点改动（约 10–30 分钟、1–2 个文件） |
| **典型信号** | 需要指派给不同人；或跨多个独立代码域（如 `core` + `ui` + `ci`）；或值得拆成多个独立 Commit；或单卡明显超过半天工作量 | 单人单次交付内有 2–6 个明确阶段/检查点（如根因修复、补回归测试、核对明暗主题、跑门禁） | 描述的验收标准本身已经是一句话能说清的原子改动 |
| **承载信息** | 独立标题、独立精简描述、独立负责人、独立模块标签与 Commit 登记 | 一句话标题（动词开头）+ 可选简短说明 + 完成勾选 | 直接在主卡片完成 |

### 子任务创建规则

- 使用 `flows-cli task create --parent-task-id <父任务ID> ...` 创建；子任务自动继承父任务所属项目，**不要再重复放回顶层清单**，避免看板卡片翻倍刷屏。
- 每个子任务都必须写清自己的**范围边界和验收标准**，让接手子任务的人不需要通读几千字父文档也能开工。
- 子任务超过 2 个且有执行先后关系时：
  - 用 `flows-cli task subtask reorder --task-id <父ID> --subtask-id <子1> <子2> ...` 排好阅读顺序；
  - 存在硬阻塞先后依赖时，用 `flows-cli task dependency add --task-id <后置ID> --direction predecessor --related-task-id <前置ID>` 显式声明。

### Todo 创建规则

- 数量控制在 **2–6 条**，粒度均匀，每条以动词开头（例如「补全折行态横向滚动条门控」「新增先红后绿无头回归测试」「运行 L1 门禁并核对双主题渲染」）。
- 推荐使用 `task todo upsert --external-key <key>`（如 `fix-core`、`add-test`、`verify-gate`）创建或更新，便于幂等调整，不产生重复条目。
- Todo 只写可判断是否完成的动作，不写「思考一下」「看代码」这类无法验收的条目。

---

## 4. 标签体系与创建规范

Plume 采用**两层标签体系**，完整词表、代码域映射与推荐配色见 [标签受控词表](./references/tags.md)：

1. **全局类型标签（必选 1 个，禁止随意新增）**：`Bug`、`需求`、`优化`。与清单配合，确保在个人视图、搜索和子任务里一眼区分性质。
2. **项目级模块标签（按需选 1–2 个，最多 3 个）**：标记改动归属的 Plume 代码域（如 `chat`、`sidebar`、`panel`、`settings`、`desktop`、`ui`、`core`、`plugin`、`ota`、`ci`、`docs`）。

### 创建新标签的严格规则

1. **先查重再谈新建**：同时执行 `tag list --global` 和 `tag list --project-id <pid>`，确认无同义或近义标签。
2. **优先使用受控词表**：若所需标签已在 [标签受控词表](./references/tags.md) 中定义但项目里尚未初始化，按表内名称和 `#RRGGBB` 颜色创建到 Plume 项目下（`--project-id <pid>`），**不要建为全局标签**。
3. **禁止造临时词/近义词**：如已有 `ui` 就不建 `界面`/`UI优化`，已有 `chat` 就不建 `聊天框`；状态和优先级不用标签表达（分别用任务状态、运行态、优先级字段表达）。
4. **确认边界**：新建、重命名或删除标签属于公共看板结构变更，**执行前必须先向用户说明标签名称、颜色和用途，获得确认后再调用 `tag create/update/delete`**。

---

## 5. 建单操作流程与命令速查

1. **先查重与取 ID**：搜索关键词（`flows-cli search --query <词> --type task`）避免重复建单，拉取目标清单 ID、已有标签 ID 和成员 ID。
2. **起草结构**：按 [模板](./references/templates.md) 写好标题、描述（写入临时文件传 `--description-file`，避免 Shell 转义损坏 Markdown）、标签、优先级，并判断好要拆的子任务或 Todo。
   - 单张明确建单：直接创建并回报卡片 ID 与摘要；
   - 一次性批量创建多张卡或大型史诗拆树（≥ 3 张卡）：先向用户简要列出拟建树状清单（标题 / 清单 / 标签 / 子任务），确认后再批量落盘。
3. **执行创建与补全**：

```bash
# 1. 创建顶层任务（推荐 --description-file 传多行 Markdown）
FLOWS_CLI_PROFILE=plume flows-cli task create \
  --title "侧边面板放大后直接关闭导致主页面白屏" \
  --column-id "<Bug清单ID>" \
  --priority "较高" \
  --tag-id "<Bug标签ID>" --tag-id "<panel标签ID>" \
  --description-file "/tmp/task-desc.md" --json

# 2. 创建子任务（继承父任务项目）
FLOWS_CLI_PROFILE=plume flows-cli task create \
  --title "补齐面板最大化关闭时的布局状态重置" \
  --parent-task-id <父ID> \
  --priority "较高" \
  --tag-id "<Bug标签ID>" --tag-id "<panel标签ID>" \
  --description-file "/tmp/subtask-desc.md" --json

# 3. 添加 Todo（推荐用 --external-key 保持幂等）
FLOWS_CLI_PROFILE=plume flows-cli task todo upsert \
  --task-id <任务ID> \
  --external-key "add-regression-test" \
  --title "补充最大化关闭面板的无头回归测试" --json

# 4. 上传截图/录屏附件（按需）
FLOWS_CLI_PROFILE=plume flows-cli task attachment upload \
  --task-id <任务ID> --file "/path/to/recording.mp4" --json

# 5. 若建单前已有源码级根因定位，发为第一条排查评论（不塞进描述）
FLOWS_CLI_PROFILE=plume flows-cli task comment add \
  --task-id <任务ID> --stdin --json <<'EOF'
补充源码排查线索（供开发参考）：
- 根因：...（附仓库相对路径与关键行号）
- 建议改法：...
EOF
```

4. **创建后核对**：用 `flows-cli task get --task-id <新ID> --json` 核对标题、描述是否简洁人话（≤ 500 字、无源码块与手写进度表）、清单位置、标签、子任务与 Todo 无遗漏，把任务 ID 和关键结构清楚回报给用户。
