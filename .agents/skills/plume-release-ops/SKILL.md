---
name: plume-release-ops
description: >-
  Plume 分支同步、本地覆盖安装与 GitHub 发版的固定流程。当用户要求「拉最新 dev」「合并 main」「同步 dev 和 main / 让本地和远程一致」「本地装一下 / 覆盖安装 Plume.app」「发版 / 发布新版本 / 触发 release」时使用，代替临时拼命令。脚本默认只预演；合并主干、推送、覆盖安装、发版必须先经用户确认。
---

# Plume 同步、本地安装与发版

三件事都走 [release_ops.py](./scripts/release_ops.py)，**默认只预演**：只 `git fetch` 更新远程跟踪引用，打印现状、差异和将执行的命令，不动本地分支、工作区、已装应用和远程；带 `--apply` 才执行。在任一工作区运行都行（脚本按自身位置定位仓库）。

```bash
python3 .agents/skills/plume-release-ops/scripts/release_ops.py sync      # 同步 dev、main
python3 .agents/skills/plume-release-ops/scripts/release_ops.py install   # 本地覆盖安装（默认 main）
python3 .agents/skills/plume-release-ops/scripts/release_ops.py release   # 基于 origin/main 发版
```

## 0. 通用约定

1. **先预演再汇报**：先跑不带 `--apply` 的命令，用 2–4 句中文说清现状和要做什么，再按下表决定是否等确认。

   | 场景 | 是否先问用户 |
   | :--- | :--- |
   | `sync` 结论为「只需本地快进」 | 不问：用户要求同步即已授权，直接 `--apply` |
   | `sync` 含合并主干或推送 | **先问** |
   | `install` | **先问**；预演建议在线更新时，把建议作为首选一起给出 |
   | `release` | **先问**，并问清正式版还是预发布、是否跳过 CI 全量 verify |

2. **退出码**：`0` 完成；`2` 有阻断项、什么都没改，原样汇报「阻断」后停下；`3` 按设计停在半路，照输出的「下一步」继续；`1` 出错，汇报错误原文。
3. **红线**：遇冲突、分叉、工作区有未提交改动就停下汇报；不强推、不改写历史、不 `--no-verify`、不擅自结束 Plume 等进程、不回滚用户改动。
4. **本机降载**：构建和 `make check` 放后台跑，同一时间只跑一个重任务；等 GitHub Actions 只挂脚本给出的那一条 `gh run watch`，不反复轮询。

## 1. 同步 dev 与 main（sync）

目标：本地 `dev`、`main` 与 `origin` 一致，且两个分支最终指向同一提交、互相包含全部最新代码。

脚本的判断顺序：

- 每个分支先和自己的远程对齐，只快进；本地与远程分叉 → 阻断。
- 再比 dev 与 main：一方包含另一方就快进落后的一方；两边各有独有提交时，用 `git merge-tree` 在对象库里试合并。有冲突 → 阻断，列出冲突文件和两边提交；无冲突 → 用 `git commit-tree` 建合并提交（父 1 = main，父 2 = dev，信息 `merge: 同步 dev 到 main`），不碰任何工作区。
- 被某个工作区检出的分支（如主工作区的 `main`）只在那个工作区里 `merge --ff-only`，那个工作区有已跟踪改动 → 阻断；未检出的分支用 `git branch -f` 快进（git 会拒绝改动被检出的分支，兜底）。
- 推送一律 `git push --atomic origin <分支>`，不带 `--force`。

流程：

1. `sync` 预演，看「结论」。
2. 只需本地快进 → 直接 `sync --apply`。
3. 含合并主干或推送 → 用户确认后 `sync --apply`：
   - 推送内容都已在远程某分支上（如 main 快进到 origin/dev）→ 直接推送完成。
   - 推送内容含远程还没有的提交（新合并提交、本地未推送提交）→ 脚本对齐本地后**停在推送前**（退出码 3）。在对齐后的提交上后台跑 `make check && make merge-parity`（推送前全量档，脚本会给出命令）；通过后 `sync --apply --verified` 推送。验证失败就停下汇报，不推送。
4. 推送后脚本回读，确认 dev、main 本地与远程都指向同一提交。

> 合并提交由 `commit-tree` 生成，不经过本地 git 钩子；推送前的 `make check` 覆盖全部静态门禁与全量单测，比钩子更全。

## 2. 本地覆盖安装（install）

在**检出目标分支的工作区**里跑 `make build`（复用该工作区的 `.mygo` 增量缓存），再覆盖 `/Applications/Plume.app`。默认 `main`，其他分支用 `--ref <分支>`。

预演会列出：

- 目标提交与版本、已装版本与提交（读已装二进制里的 `vcs.revision`）、是否支持在线更新、GitHub 最新正式版。
- **在线更新建议**：已装包嵌入了在线更新源，且 GitHub 最新正式版已包含目标分支全部代码时，建议用户在 Plume 顶栏更新胶囊或「设置 › 关于」里在线更新，不必覆盖；目标分支比最新正式版多出提交时，说明在线更新拿不到这些提交。
- 阻断：没有工作区检出目标分支、该工作区有未提交改动、本地分支落后远程（先跑 `sync`）、内存压力严重。

流程：

1. `install` 预演，把建议和计划告诉用户，**问是否覆盖安装**。
2. 用户同意 → 后台跑 `install --apply`（构建要几分钟）。
3. 构建后脚本核对产物 `vcs.revision` 等于目标提交。Plume 还开着就停下（退出码 3），**不结束进程**：请用户退出 Plume 后跑 `install --apply --no-build`，直接装刚构建好的产物，同样核对提交。用户同意不等退出时加 `--while-running`：直接改名替换、不结束进程，运行中的 Plume 继续用旧文件，重开后生效，装完要告诉用户。
4. 替换方式：`ditto` 到 `/Applications/.Plume.app.installing` → 旧版 `mv` 到临时目录的 `plume-app-backup/` → 暂存改名为 `Plume.app` → `codesign --verify --deep --strict`。任一步失败都留着一个完整可启动的 Plume.app；旧版备份路径会打印出来，移回即可回滚。
5. 构建若改动了已跟踪文件（通常是 `optimize-assets`），脚本会列出来，交给用户决定是否提交，不自动还原。

## 3. 发版（release）

基于 `origin/main` 触发 `release.yml` 的 `workflow_dispatch`；版本取 `origin/main` 上 `mygo.json` 的 `version`，tag 为 `v<version>`。升版本号和写更新日志属于代码提交，在发版前单独完成，不在本流程内。

**只用 dispatch，不要先推 tag 再 dispatch**：推 `v*` tag 会触发一整轮六端打包加全量 verify，verify 失败就不发布；之后再 dispatch 等于同一版本打包两次，这是以前发版慢的主因（v0.3.6–v0.3.8 都是这样）。不加 `--skip-verify` 时 dispatch 同样跑全量 verify，门禁不打折。

预演会检查：

- 阻断：该版本 GitHub Release 已存在；远程已有同名 tag 但不指向 origin/main；已有发版在跑。
- 提示：本地 main 有未推送提交（不进这次发版）；远程同名 tag 已指向 origin/main（复用补发）；`release_notes.go` 缺该版本更新日志；origin/main 上的 CI 结论。

| 参数 | 默认 | 说明 |
| :--- | :--- | :--- |
| `--preview` | 不加 = 正式版 Latest | 加上发 Pre-release |
| `--skip-verify` | 不加 = 跑 CI 全量 verify | 只在用户明确同意时加；近期 verify 常因测试失败卡住发布 |
| `--platforms` | `all` | 透传给 release.yml 的 `platforms` |

流程：

1. `release` 预演，告诉用户版本、提交、CI 状态、正式版还是预发布、是否跳过 verify，**问是否发版**。
2. 用户同意 → `release --apply [--preview] [--skip-verify]`。脚本触发后核对运行的提交等于预检的 origin/main，并给出一条 `gh run watch <id> ... --exit-status --compact --interval 60`。
3. 后台挂这一条 watch 等结果（约 20 分钟）；结束后跑脚本给的 `gh release view v<version>` 核对，一两句话告诉用户结果。失败只取失败的几行日志汇报（`gh run view <id> --log-failed`）。

## 4. 异常

- **阻断不自动处理**：分叉、冲突、工作区脏、tag 冲突都原样汇报，由用户决定；不用 rebase、reset、`--force` 绕过。
- **推送被拒**（远程又有新提交）：重新跑 `sync` 预演，按新计划来。
- **网络或权限出错**：汇报错误原文；可重跑预演，不重复 `--apply`。
- **`make build` 失败**：只取失败的几行汇报，不循环重试、不改代码；此时 `/Applications/Plume.app` 没被动过。
