# #023 MyGo 全局语言读取计数不分 goroutine，后台读取被记到主线程构建体，切换语言概率性整窗重建（上游）

| 字段 | 内容 |
|---|---|
| 编号 | `#023` |
| 创建时间 | `2026-12-10 00:16` |
| 核验时间 | `2026-12-10 00:16` |
| 代码基线 | `HEAD=311f2439`（工作区含未提交的切语言零重建修复）/ `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P2（只在切换语言那一刻生效；是否命中取决于时序，表现为偶发整窗重建）** |
| 核验状态 | 已核实（插桩 MyGo 副本按 goroutine 分栈记录读取，抓到其他 goroutine 的读取落在主线程构建体计数窗口内 + 源码核验） |
| 修复状态 | `[ ] 待上游修复`（根因在 MyGo；Plume 侧只能大范围改造规避，见第六节） |
| 来源 | MyGo 1.0 迁移后「构建体读语言致整窗重建」专项排查的剩余命中 |

---

## 一、现象

主线程正在运行某个构建体（视图体、`Show`/`Dynamic`/`DynamicOn` 分支、浮层 Body）时，若后台 goroutine 恰好调用了包级 `locales.X()`，这次读取会被算作该构建体「读了语言且没有被绑定认领」，窗口被标记 `langInBody`。之后用户切换语言时，整窗根视图被销毁重建。是否命中取决于两者是否在时间上重叠，所以是偶发的。

插桩复核中，被误记的构建体包括 `internal/app/settings/dialog/settings.go:266`、`internal/ui/tokens/theme/backdrop_layer.go:130` 以及 `internal/app/state/kit/widgets.go` 的 `Notify` 路径，这些位置本身并未读语言。

## 二、根因（MyGo 源码，模块内相对路径）

1. 语言读取用一个进程级原子计数记录，任何 goroutine 的读取都会累加：
   - `internal/i18nlink/i18nlink.go:19-23`：`LocaleReads atomic.Uint64`，注释明确「from any goroutine」。
   - `ui/language.go:47`：`reactive.Outside(&i18nlink.LocaleReads, bodyReadLanguage)` 把该计数接入响应式图。
2. 构建体用「开始与结束时的计数差」判断自己读没读语言，不区分 goroutine：
   - `internal/reactive/owner.go:352`：`beginBody` 记下当时的计数 `markOutside()`。
   - `internal/reactive/owner.go:362`：`endBody` 中 `ownOutside(b.mark) > b.bound` 即回调 `bodyReadLanguage`。
   - `internal/reactive/outside.go:35-40`：`ownOutside` 只用 `rt.outReads.Load()` 相减。
   - `ui/language.go:127-137`：`bodyReadLanguage` 置位 `e.langInBody = true`。
3. `internal/reactive/outside.go:44-54` 的注释说明了 memo/effect 的跨 goroutine 读取「只多跑一次」，代价很小；但对构建体，同样的误记会导致整窗重建，代价大得多，设计上没有区分这两种情况。

## 三、Plume 侧后台读语言的源头

以下调用在后台 goroutine 执行，内部调用包级 `locales.X()`（经 `i18n.Say` 累加 `LocaleReads`）：

| 源头 | 后台调用路径 |
|---|---|
| `internal/core/agent/prompt/presets_session.go:176`、`:178`（`builtinItemLocked`） | 发起请求时 `internal/plugin/harness/prompt_context.go:173` `presets.ForRequest(...)` |
| `internal/core/workspace/project/config_merge.go:77`、`:83`（`ProjectCfgSensitiveIgnored`） | `project.LoadProjectConfigWithGlobal`：`internal/app/settings/dialog/settings_project_layers.go:102`、`internal/app/sidebar/projects/projects_workspace.go:365`、`:369`、`projects_workspace_cache.go:142/154/282`、`internal/app/shell/turnctl/controller.go:106/113` |
| `internal/core/llm/failure_classify.go:51`、`:134-170`（`Llm*` 失败摘要） | 模型请求失败分类，在请求 goroutine 中执行 |

## 四、复现

时序相关，手动不易稳定复现：

1. 在 Agent 流式输出或项目配置刷新期间（后台频繁调用上表函数），反复切换界面语言。
2. 偶发：切换后已展开的菜单/弹窗关闭、构建体状态复位（整窗重建）。
3. 稳定取证方法：在 MyGo 副本的 `endBody` 和 `i18nlink` 读取处加探针，按 goroutine id 分栈记录，可看到非主线程的读取落在主线程构建体的计数窗口内。

## 五、建议的上游修法

任选其一：

- 构建体只统计主线程（图所在 goroutine）的语言读取：例如 `i18n.Say` 在非图 goroutine 上不累加 `LocaleReads`，或另设仅由图 goroutine 累加的计数供 `beginBody`/`endBody` 使用。
- 构建体判定改为「本 goroutine 读过语言」的显式标记，不再用全局计数差。

## 六、Plume 侧可选规避（未采用）

让 `internal/core/**` 不再在后台产出本地化字符串：改为返回错误码/结构化原因，由 UI 在绑定里本地化。涉及提示词预设名、项目配置警告、模型失败摘要三处数据模型和全部消费方，改动面大，且上游修复后即不需要，故暂不做。

## 七、验收标准（上游修复后）

- [ ] 插桩复核时不再出现跨 goroutine 读取被记到构建体的命中。
- [ ] 后台持续调用 `locales.X()` 的同时反复切换语言，`regression_locale_rebuild_test.go` 各场景 `viewRuns` 稳定不变（可加一个后台 goroutine 循环调用 `locales.LlmRateLimited()` 的压力场景）。
