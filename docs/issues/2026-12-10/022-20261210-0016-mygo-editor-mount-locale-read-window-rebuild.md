# #022 MyGo `editor.View` / `editor.DiffView` 挂载时在构建体内读语言，切换语言整窗视图重建（上游）

| 字段 | 内容 |
|---|---|
| 编号 | `#022` |
| 创建时间 | `2026-12-10 00:16` |
| 核验时间 | `2026-12-10 00:16` |
| 代码基线 | `HEAD=311f2439`（工作区含未提交的切语言零重建修复）/ `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P2（只在切换语言那一刻触发；触发后整窗视图重建，展开的菜单、弹窗、构建体内创建的信号全部丢失）** |
| 核验状态 | 已核实（插桩 MyGo 副本记录 `langInBody` 置位调用栈 + 源码核验） |
| 修复状态 | `[ ] 待上游修复`（根因在 MyGo，Plume 侧无无副作用的绕法） |
| 来源 | MyGo 1.0 迁移后「构建体读语言致整窗重建」专项排查的剩余命中 |

---

## 一、现象

只要当前窗口里挂着任何一个代码编辑器或 diff 视图（右侧预览打开源码文件、Git 面板展开文件 diff、聊天里展开工具调用的 diff/读文件结果、审批卡 diff、交付弹层 diff、PR diff、计划面板源码），切换界面语言时整窗根视图会被销毁再重跑一次。

Plume 侧其余构建体读语言的问题已在本轮修复（回归测试 `internal/app/shell/regression_locale_rebuild_test.go`）；该测试的 4 个场景里没有挂编辑器，所以能通过。插桩复核时剩余命中全部落在下面的编辑器挂载点上。

## 二、根因（MyGo 源码，模块内相对路径）

MyGo 规定：挂载态构建体里调用 `c.Locale()` 会置位窗口的 `langInBody`，语言变化时整窗重建：

- `ui/services.go:28-33`：`Context.Locale()` 在 `reactive.InBody()` 为真时设 `c.e.langInBody = true`。
- `ui/engine.go:774-802`：语言 memo 变化时，若 `langInBody` 为真，则 `shown.Dispose()` 并重跑整个 `view`。

而编辑器组件自己在挂载时（构建体内）直接读语言，取内置文案（右键菜单、折叠提示、diff 行号按钮等）：

| 位置 | 代码 |
|---|---|
| `ui/editor/mount.go:66` | `ed.texts = l10n.In(c.Locale())` |
| `ui/editor/diffmount.go:42` | `tx := l10n.In(c.Locale())` |
| `ui/editor/diffparts.go:60` | `tx := l10n.In(c.Locale())` |
| `ui/editor/diffparts.go:146` | `tx := l10n.In(ui.Current().Locale())` |
| `ui/editor/diffparts.go:160` | `.Label(l10n.In(ui.Current().Locale()).Line(r.Start + 1))` |

（`diffmount.go:315`、`:482` 同样读语言，是否在构建体内执行未逐一确认。）

调用方无法避开：读取发生在 MyGo 组件内部，Plume 只能决定挂不挂。

## 三、Plume 侧受影响挂载点

- `internal/app/panel/preview/panel_preview_view.go:319`、`:332`
- `internal/app/panel/preview/panel_review.go:398`
- `internal/app/panel/git/panel_git_diff_item.go:252`、`:256`
- `internal/app/panel/plan/panel_plan.go:181`
- `internal/app/chat/tools/chat_tools_detail.go:170`、`:253`、`:258`、`:261`
- `internal/app/chat/tools/chat_tools_approval.go:329`
- `internal/app/chat/transcript/cards/delivery_popover.go:268`
- `internal/app/shell/builtin/vcs/pullrequests/page_diff.go:289`、`:292`

## 四、复现

1. 打开右侧面板，预览任意源码文件（或在 Git 面板展开一个文件 diff）。
2. 在设置里切换界面语言。
3. 现象：整窗重建，已展开的菜单/浮层关闭，构建体内状态复位。无头复现：仿照 `regression_locale_rebuild_test.go`，打开含 `editor.View` 的界面后 `SetLocale`，`h.viewRuns` 会 +1。

## 五、建议的上游修法

编辑器把文案改为绑定读取：挂载时不读语言，在右键菜单打开、按钮 `Label(func() string)` 等绑定/回调里再取 `l10n.In(c.Locale())`；或在挂载处用 `ui.Watch(c.Locale, ...)` 更新 `ed.texts`。这样与 MyGo 自己「构建体只读一次语言会整窗重建」的规则一致。

## 六、Plume 侧可选规避（未采用）

- 用 `ui.Untrack` 包住挂载：`reactive.InBody()` 在 untracked 下为假（`internal/reactive/outside.go:105`），理论上不会置位 `langInBody`，但编辑器内置文案会停在挂载时的语言，与项目「禁止 `Untrack` 读语言文案」的约定冲突；且 untracked 下挂载组件的行为未验证。
- 结论：等上游修复，修复后去掉本条即可，无需 Plume 改代码。

## 七、验收标准（上游修复后）

- [ ] 在 `regression_locale_rebuild_test.go` 增加「预览源码文件」与「展开 Git diff」两个场景，切换语言后 `viewRuns` 不变。
- [ ] 编辑器右键菜单、diff 行号按钮文案随语言原地更新。
