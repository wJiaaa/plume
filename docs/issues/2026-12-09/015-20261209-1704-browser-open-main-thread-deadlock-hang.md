# #015 内置浏览器 `browser_open` 建页与右侧面板重绘触发 macOS 主线程 AB-BA 死锁致整应用永久卡死

| 字段 | 内容 |
|---|---|
| 编号 | `#015` |
| 创建时间 | `2026-12-09 17:04` |
| 核验时间 | `2026-12-09 17:09` |
| 代码基线 | `HEAD=e7e7f8f1` / `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P0（灾难级主线程永久死锁：整个桌面应用 0 响应冻死，只能强杀进程）** |
| 核验状态 | 已核实（真机卡死进程实时 `sample` 全线程采样 + 源码 AB-BA 死锁链路 100% 实锤） |
| 修复状态 | `[x] 已修复`（提交 `c9d22b97`，2026-12-09 验收 PASS） |
| 来源 | 真机卡死复现录屏 + 实时卡死进程 `sample` 2 秒全线程采样 + 内置浏览器插件源码核验 |

---

## 一、真机现象与实时 `sample` 现场铁证

1. **触发场景**：
   - Agent 并行执行终端命令与内置浏览器调用 `browser_open`（目标为本地开发服务 `http://localhost:5173/`），用户允许打开后，右侧面板顶部已出现 `http://localhost:5173 ×` 标签页，但浏览器视口保持纯白，**整个 Plume 应用瞬间永久冻死**（审批卡片、按钮、滚动条、侧边栏、窗口关闭均完全无响应）。
2. **卡死进程实时 `sample` 全线程采样实锤**：
   - CPU 占用回落至 **`0.2%`**（非死循环，而是彻底阻塞死锁）；
   - **`com.apple.NSEventThread` 仍正常接收鼠标/键盘 Mach 消息**，但 **`DispatchQueue_1: com.apple.main-thread`（macOS AppKit 主事件循环线程）1556/1556 样本（100%）永久阻塞在 Go runtime `_pthread_cond_wait` / `__psynch_cvwait`（Go `gopark`）**，根本未回到 `CFRunLoopRunSpecific`，导致整个 AppKit UI 永久僵死；
   - 其余 Go 工作线程同样全部阻塞于 `__psynch_cvwait` / `kevent`，无一能继续推进。

---

## 二、100% 精确源码根因（双 AB-BA 主线程死锁 + 帧内重入风险）

### 根因 #1（本次卡死 100% 直接元凶）：`Manager` 持 `m.mu.Lock()` 调用 `tabToInfo` → `t.handle.IsLoading()` → `mygo.onMain()`
1. **后台协程侧（持 `m.mu` → 同步等主线程 `onMain`）**：
   - 用户点击审批卡「允许一次」后唤醒后台 `browser_open` → `OpenTab`（`internal/plugin/builtin/web/browser/manager.go:224-233`）：
     - `L224`：`handle.Load(ctx, target)` → `pg.LoadURL(...)`（触发 `WKWebView` 导航，`OnWillNavigate` 回主线程）；
     - `L231`：`cb()`（`requestRepaint()` → 向主线程投递右侧浏览器面板重建）；
     - **`L233`**：调用 `m.TabInfoByID(sid, tabID)`（`internal/plugin/builtin/web/browser/manager_ops.go:29-42`）→ **`L31` 获取 `m.mu.Lock()`** → **`L41` 持锁调用 `tabToInfo(pool, t)`**；
     - `internal/plugin/builtin/web/browser/driver.go:340`（`tabToInfo`）调用 `t.handle.IsLoading()` → `internal/app/shell/builtin/web/browser/mygo_page.go:223` `pg.IsLoading()` → `mygo@v1.0.0-beta.8` `window.go:1886` → `loop.go:96-109` **`onMain()`**：后台协程**拿着 `m.mu` 同步阻塞在 `<-done` 等待主线程执行**。
2. **UI 主线程侧（主线程抢 `m.mu.Lock()` → 睡死在 `_pthread_cond_wait`）**：
   - 同一毫秒，主线程被点击刷新、`OpenTab` `L231` `cb()` 或 `WKWebView` `OnWillNavigate` 唤起，进入以下任一路径抢 `m.mu.Lock()`：
     - 右侧浏览器面板重建：`internal/app/shell/builtin/web/browser/panel.go:50, 138` `p.mgr.ListTabs(sid)` / `L155` `p.mgr.HandleByID(...)`；
     - `WKWebView` 导航守卫回调：`mygo_page.go:45-49` `OnWillNavigate` → `mygo_page_guard.go:196-200` `isOriginApproved` → `manager_ops.go:304` `IsOriginApproved` → `m.mu.Lock()`。
   - 主线程阻塞在 `m.mu.Lock()` 陷入 Go `gopark` → `_pthread_cond_wait`，永远回不到 Cocoa RunLoop 去消费 `mygo.loop`；后台持 `m.mu` 永等主线程 → **100% 永久死锁（连点击「允许一次」后的下一帧审批卡退场都来不及画出）**。
3. **同文件全部 3 处持锁调 `tabToInfo` 均存在完全相同的 AB-BA 死锁**：
   - `internal/plugin/builtin/web/browser/manager_ops.go:13-26`（`ListTabs`）
   - `internal/plugin/builtin/web/browser/manager_ops.go:29-42`（`TabInfoByID`）
   - `internal/plugin/builtin/web/browser/manager_ops.go:85-111`（`SwitchTab`）

### 根因 #2（同包潜伏的第 2 个 100% 主线程死锁）：`panel.go:158` 主线程同步等 `ensureTabHandle` `<-waitCh` vs 后台 `NewPage` `onMain(newWebView)`
1. **后台 Agent 协程持有单飞建页权 `tab.creating = true`，同步等待 macOS 主线程创建 `WKWebView`**：
   - `Manager.OpenTab(...)`（`manager.go:193, 219, 321-328`）先将 `loaded=false, handle=nil` 的新 `tab` 插入 `pool.tabs`，置 `tab.creating = true` 与 `tab.createDone = doneCh`，然后调 `driver.NewPage` → `mygo_driver.go:332` `factory(...)` → `mygo/webview.go:74` `onMain(w.newWebView)` 阻塞等主线程。
2. **主线程视图构建体同步死等 `<-tab.createDone`**：
   - 右侧浏览器面板展示态（`req.Shown == true`）重绘 `panel.go:138-163` 读到 `activeTab.Loaded == false`，直接以永不超时的 `p.lifeCtx()` 在主线程同步调用 `p.mgr.ResolveHandle(p.lifeCtx(), sid, activeTab.ID, false)` → `ensureTabHandle`（`manager.go:303-312`）阻塞在 `select { case <-waitCh: case <-ctx.Done(): }` → **双方互等 100% 永久死锁**。

### 附带风险：主线程帧内重入
- `panel.go:158`（`ResolveHandle` → `handle.SetAgentMode` → `pg.Eval`）、`inspect_card.go:81, 161, 240`、`toolbar.go:68, 79, 94, 332` 在主线程构建期或事件回调内同步调 `pg.Eval` / `wv.CapturePage()`，会触发 `mygo/loop.go:121-133` 的主线程 `await(ch)` → `backend().Step()` 事件循环重入风险。

> **已明确排除无关模块**：`FloatCardPresence`（`#009`）、`StatusIsland`（`#003`）、`panel_terminal_exec*.go`、`web/preview/*` 与 `turnhost/*` 经全链路审计均无持锁调主线程阻塞问题。

---

## 三、修复方案

1. **P0 — 根治根因 #1：严禁 `Manager` 在持有 `m.mu` 期间调用 `PageHandle` / `BrowserDriver` 任何方法，且让 `IsLoading()` 零跨线程往返**
   - 在 `internal/app/shell/builtin/web/browser/mygo_page.go` 的无锁原子快照 `mygoPageState` 中维护 `loading bool`（通过 `Load` / `OnWillNavigate` 置 `true`，`OnDidFinishLoad` / `OnRenderProcessGone` / `Close` 置 `false`），使 `mygoPage.IsLoading()` 成为 **O(1) 无锁原子读、零 `mygo.onMain` 阻塞往返**；
   - 同时重构 `internal/plugin/builtin/web/browser/manager_ops.go` 的 `ListTabs`、`TabInfoByID`、`SwitchTab`（及所有其他持 `m.mu` 函数）：锁内仅拷贝轻量元数据与 `handle` 引用，**释放 `m.mu` 后再调用任何 `handle` 方法**（结构上彻底杜绝任何持 `m.mu` 触发 `onMain` 的可能）。
2. **P0 — 根治根因 #2：彻底禁止主线程视图构建体同步调用 `ResolveHandle` / 阻塞等待 `<-tab.createDone`**
   - 为 `domain.TabInfo` 暴露 `Creating bool` 字段；
   - `internal/app/shell/builtin/web/browser/panel.go:153-163`：视图构建体严禁同步调 `p.mgr.ResolveHandle(...)`；当 `activeTab.Creating == true` 直接返回 `handle == nil` 渲染加载占位，待后台建页完成通过 `onChange` → `requestRepaint()` 刷新；若因 LRU 卸载需要懒重载（`!Loaded && !Creating`），改由去重后台协程（带超时与 `lifeCtx`）异步执行并回调 `requestRepaint()`；
   - `handle.SetAgentMode` 等切态逻辑不得在 UI 构建帧内同步执行 `pg.Eval`（改异步或在后台路径调用）。
3. **全量审计主线程入口**：排查 `toolbar.go`、`inspect_card.go`、`plugin.go` 及 `mygo_driver.go` 中所有主线程回调，杜绝同步 `ResolveHandle`/`OpenTab` 死等 `<-waitCh` 与帧内 `await` 重入。

---

## 四、验收标准与实测结果（`c9d22b97`）

- [x] **双死锁先红后绿并发回归测试（`-race -count=5` 全绿）**：
  - 已在 `internal/plugin/builtin/web/browser/manager_deadlock_test.go` 与 `internal/app/shell/builtin/web/browser/browser_deadlock_test.go` 落地模拟主线程队列并发回归用例（5 个 `Deadlock` 用例 + LRU 并发用例），`GOWORK=off go test -trimpath=false -race -count=5 ./internal/plugin/builtin/web/browser/... ./internal/app/shell/builtin/web/browser/...` 全部通过（`9.1s` / `11.4s`）。
- [x] **LRU 卸载懒重载异步测试**：被卸载标签切回时视图构建帧不阻塞，后台完成重载后自动刷新展示页面，零主线程同步等待 `<-waitCh`。
- [x] **真机后台 E2E 闭环验证**：在隔离后台真机窗口连续打开 5 个标签页并发加载，期间执行 20 次标签切换/刷新与 20 次无障碍树读取，UI 持续响应零卡死，单次调用最慢 `17.5ms`；全量 `make check` 与 `make check-sdk` 绿灯。
