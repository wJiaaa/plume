# 文档目录（`docs/`）组织、建档与脱敏规范

`docs/` 纳入 Git 版本管理，是 Plume 长期架构决策、产品/设计蓝图与插件协议的统一归档区；所有本地私有草稿与临时笔记必须放在已忽略的 `/notes/`，严禁混入 `docs/`。

## 开发准则

### 1. 目录分区与命名（禁止在 `docs/` 根目录平铺散落 `.md`）

- `docs/adr/`：架构决策记录（ADR），命名 `NNNN-<kebab-slug>.md`（4 位顺序号），记录关键分层边界、安全红线与不可逆演进决策。
- `docs/features/`：长期产品能力与界面功能规格（含刻意移除特性的防回退记录），命名 `<kebab-slug>.md`。
- `docs/plugins/`：插件体系与外部 SDK 契约文档（如 `v2.md`）。
- `docs/research/`：架构演进路线图、技术专题调研与后续方案评估文档，命名 `<kebab-slug>.md`。
- 日常缺陷、需求与优化统一按 `.agents/skills/plume-flows-authoring` 在云舟建单追踪，不在 `docs/` 下新建任务跟踪目录（长期架构决策落 `docs/adr/`、长期产品/设计规格落 `docs/features/`，并在云舟描述中按需引用仓库相对路径）。

### 2. 新建与维护流程

- **选区与取号**：长期架构与规格按类型落入 `docs/adr/`、`docs/features/`、`docs/plugins/`、`docs/research/`；新建 ADR 前先核对 `docs/adr/` 当前最大序号并顺延 `+1`，严禁跳号或复用旧号。
- **单一事实源**：不在云舟任务描述与 `docs/` 之间整篇复制粘贴；大规格落 `docs/features/` 或 `docs/adr/`，云舟卡片只写面向协作者的精简目标、验收标准与文档相对路径。
- **与 `spec/` 的分工**：可复用的长期执行红线与机械门禁沉淀进 `spec/`，不要把一次性任务记录写进 `spec/`；修改 `spec/` 或目录边界时同步检查 `ARCHITECTURE.md` 链接。

### 3. Git 公开提交零敏感信息红线（提交前必查）

- **严禁写入本机路径与宿主标识**：禁止出现 `/Users/<name>/...`、`C:\Users\...`、桌面/下载目录路径、本机进程 PID、本地录屏或截图缓存文件名（如 `iShot_*.mp4`、`media_*`、`paste-attachments/*`）；代码引用一律使用仓库相对路径，媒体取证统一泛化表述（如「桌面端 60fps 复现录屏」「真机复现截图」）。
- **严禁写入凭据与网络隐私**：禁止出现任何 API Key / Token（`sk-*`、`AIza*`、`ghp_*`、真实 Bearer 令牌、私钥、Cookie）、真实邮箱/账号密码、内网或私网 IP（`10.x`、`100.x`、`192.168.x`）、内网域名与服务器资产信息；示例代码统一使用 `example.com` / `${token}` 占位符。
- **严禁写入个人会话与私有业务数据**：禁止出现真实用户本地数据库会话 UUID、个人聊天原文、私密文档/项目真实文件名或未脱敏的外部私有项目与客户名称；复现样本一律抽象为脱敏描述（如「120 条记录长文本多轮对话样本」「150KB 中英文混排长文档样本」）。

## 检查点

- 新增或修改 `docs/` 后未在 `docs/` 根目录平铺散落文件，未在 `docs/` 下重建一次性任务目录，ADR 序号顺延无跳号。
- 提交前对本次改动文档执行敏感词与本机路径正则自检，确认 **0 命中**：

```bash
rg -n '(/Users/|C:\\Users\\|sk-[A-Za-z0-9]|AIza|ghp_|iShot_|paste-attachments|192\.168\.|100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\.)' docs/
```

## 事实来源

- `docs/adr/`、`docs/features/`、`docs/plugins/`、`docs/research/`
- `.agents/skills/plume-flows-authoring/SKILL.md`
- 相关 rule：[`../safety.md`](../safety.md)、[`../README.md`](../README.md)
