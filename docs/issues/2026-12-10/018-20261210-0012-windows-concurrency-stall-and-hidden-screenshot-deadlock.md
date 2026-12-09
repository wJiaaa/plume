# #018 Windows 10 十会话高并发切会话卡顿、`PanelTrace` `O(N^2)` 冻屏与隐藏态 WebView2 截图死锁

| 字段 | 内容 |
|---|---|
| 编号 | `#018` |
| 创建时间 | `2026-12-10 00:12` |
| 核验时间 | `2026-12-10 00:15` |
| 代码基线 | `HEAD=a776cec8` / `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P0（高并发下 UI 切会话卡顿 0.6–3.3s、单帧 5.84s 冻屏，隐藏态浏览器截图永久挂起锁死会话与 LRU 回收）** |
| 核验状态 | 已核实（Windows 10 4C/4T 真机 10 会话全量压测 + 受控 A/B 隔离探针 + 源码链路 100% 实锤） |
| 修复状态 | `[x] 已修复`（提交 `3f04e5fb`，2026-12-10 全量单测、`-race` 与 Windows 10 真机前后对照验收 PASS） |
| 来源 | Windows 10 4 核台式机 10 会话 + 9 子智能体 + 7 WebView2 标签并发压测与受控 A/B 隔离排障 |

---

## 一、真机现象与受控 A/B 隔离实证

1. **修复前全量 10 会话并发压测现象（Windows 10 4C/4T 台式机 + 独立 GPU + WebView2 运行时，`HEAD=a776cec8`）**：
   - 满载交互阶段 20 次切会话延迟飙至 **`p50 614.7 ms / avg 767.9 ms / max 3,301.8 ms`**（同期 macOS 仅 `p50 20.3 ms / max 94.8 ms`），无障碍树 `tree` 查询达 `p50 33.2 ms / max 422.2 ms`；
   - 重度浏览器会话推进极慢，其中一个会话在末次 `browser_screenshot` 处永久挂起，导致 60s 排空窗超时未归零，并锁死冷却期全部 7 个 WebView2 渲染器无法 LRU 回收；
   - 峰值并发子进程数飙升至 **`32`** 个。
2. **受控 A/B 隔离探针推翻「开浏览器导致 UI 整窗卡顿」的早期误判，分离出 3 个独立真根因**：
   - **Run A（0 浏览器，6 个重负载普通会话 + 1 个会话开启右侧 `trace` 面板）**：切会话延迟即飙至 **`p50 670.1 ms / max 2,357.2 ms`**，滚轮操作冻屏 **`11,608.8 ms`**，最差单帧高达 **`5,836.7 ms`**（单帧分配 **`337.6 MB` / `2.4M` 对象**、触发 **`10` 次 GC**、帧率跌至 **`1.4 FPS`**），证明卡顿与 WebView2 无关；
   - **Run B（4 个重度浏览器会话 + 7 个 WebView2 标签，不开启 `trace` 面板）**：切会话仅 **`p50 22.1 ms / max 49.4 ms`**，UI 丝滑无卡顿，但后台隐藏会话调用 `browser_screenshot` 出现 **`14.9–24.9s` 挂起乃至排空结束仍未返回**；
   - **Phase B2 单项截图矩阵**：可见页截图仅 **`75.3 ms`**，已隐藏页截图挂起 **`24,865 ms`**，从未展示的 `0×0` 页截图挂起 **`14,912 ms`**。

---

## 二、精确源码根因（3 类独立根因，对应 5 期治理）

### 根因 #1（UI `615–3,302 ms` 卡顿与单帧 `5.84s` 冻屏元凶）：`PanelTrace` 全量 `O(N^2)` 渲染 + 全局诊断版本扇出
1. **跨会话全局版本污染**：`internal/app/panel/frame/panel_diagnostics.go` 中 `traceCacheVersion` 读取全库全局 `Diagnostics.Version()`，任意后台会话写入一条诊断事件都会改变版本号并触发 `refreshTraceEntriesAsync`，迫使当前查看其他会话的 `trace` 面板反复整库重拉与全量 UI 刷新。
2. **`O(N^2)` 视图构建与热路径全量重算**：`internal/app/panel/frame/diagnostics/trace_host.go`、`trace_timeline.go` 与 `trace_detail.go` 未将 `allEntries` / `timelineBounds` / `filteredEntries` 放入 `ui.Memo` 索引快照，时间线每个 bar、每条事件行与详情抽屉均重复线性扫描与全量重过滤；详情抽屉订阅无键值节流，导致单次刷新分配数百 MB 并触发密集 GC。
3. **`diagnostics.Store` 重复脱敏反序列化与写锁争抢**：`internal/core/agent/runtime/diagnostics/store.go` 每次查询都与写入共用单句柄并逐条重跑脱敏与 JSON 解码，多会话并发写入期间读写互相排队。

### 根因 #2（隐藏态浏览器截图挂起与锁死 LRU 回收元凶）：WebView2 隐藏态 / `0×0` 视口调用 `CapturePreview` 无门控与无超时
- `internal/app/shell/builtin/web/browser/mygo_page.go`、`mygo_page_guard.go` 与 `internal/app/shell/builtin/web/preview/snapshot_png.go`、`webview_host.go` 在调用原生截图前未跟踪标签页是否实际挂载可见，也未给 `CapturePage` 叠加短/长分层超时看门狗；在 Windows WebView2 下，不可见或从未展示的 `0×0` 控制器合成器不会回调截图完成，导致 Agent 工具调用长期甚至永久阻塞在 `turnActive`，进一步锁死会话池 LRU 卸载。

### 根因 #3（4 核 CPU 抢占与短命进程风暴）：`grep`/`glob` 逐目录派生 `git check-ignore` + 侧栏悬浮卡 60 FPS `guardLoop`
1. **Windows `CreateProcess` 风暴**：`internal/core/agent/tools/runtime/grep_helper.go`、`internal/core/agent/tools/tool_grep.go` 与 `tool_glob.go` 在遍历工作区时按目录批量拉起 `git check-ignore` 外部子进程，10 会话并发搜文件时瞬间累积峰值 `32` 个子进程并拖慢工具耗时至 `10–13s`。
2. **侧栏悬浮卡 60 FPS 帧循环**：`internal/app/sidebar/sessions/sidebar_session_card.go` 在悬停卡挂载期启动每帧空转的 `ui.OnFrame` `guardLoop` 轮询窗口焦点，实际上桌面壳层已通过 `win.OnBlur` → `kit.DomainOverlays` 响应式推送失焦事件。

---

## 三、五期修复方案（提交 `3f04e5fb`）

1. **Phase 1（P0）— `PanelTrace` 按会话版本隔离与 `ui.Memo` 索引快照**
   - `internal/core/agent/runtime/diagnostics/store.go` / `store_cache.go` / `store_gc.go`：维护按 `sessionID` 隔离的 `SessionVersion(sessionID)`，并配合 `internal/app/panel/frame/panel_diagnostics.go` 仅在当前激活会话版本号变化时触发异步刷新与 `DomainPanel` 通知。
   - `internal/app/panel/frame/diagnostics/{signals,trace_host,trace_timeline,trace_detail}.go`：新增 `traceEntriesSnapshot`、`traceTimelineSnapshot` 与 `newTraceMemos`，时间线几何采用每 bar 独立 `geomMemo`、列表行与详情抽屉全部改为 `O(1)` 哈希查找与邻接跳转，详情区改为 `ui.DynamicOn(traceDetailKey)` 按 `(rev, tab, selID)` 精准更新；补充 `trace_perf_test.go` 验证 500 条事件渲染耗时与无跨会话冗余重建。
2. **Phase 2（P0）— 统一 WebView2 截图可见性门控与超时看门狗**
   - 新增共享原子包 `internal/app/shell/builtin/web/capture/capture.go`（并在 `scripts/ci/lib/check_imports.py` 注册白名单与单元测试 `capture_test.go`），提供统一超时封装与可操作错误提示（`2s` 隐藏/未挂载快失败，`10s` 可见页上限超时）。
   - 在 `internal/app/shell/builtin/web/browser/{panel,mygo_page,mygo_page_guard}.go` 与 `internal/app/shell/builtin/web/preview/{webview_host,snapshot_png}.go` 接入 `SetMounted` 生命周期跟踪（配合 `ui.OnCleanup` 自动清零）与 `capture.Run`，补充 `screenshot_timeout_test.go` 覆盖隐藏态快失败、可见态正常截图与超时不死锁场景。
3. **Phase 3（P1）— `diagnostics.Store` 脱敏去重缓存与 WAL 只读连接**
   - 在 `internal/core/agent/runtime/diagnostics/{store,store_cache,store_gc}.go` 引入有界 LRU 脱敏条目缓存（含截断/清理后失效一致性）与独立只读 WAL SQLite 句柄，消除读写争锁与重复脱敏分配；补充 `TestSessionVersionIsolation` 与 `TestDiagnosticsStoreCacheReinsertAfterTruncateAndConcurrentWALReads`。
4. **Phase 4（P1）— `grep`/`glob` 纯 Go `.gitignore` 匹配器零子进程遍历**
   - 新增 `internal/core/agent/tools/runtime/gitignore.go` 与 `gitignore_test.go`（完整支持嵌套 `.gitignore`、取反规则、`/**/`、目录限定与根锚定规则），接入 `grep_helper.go`、`tool_grep.go` 与 `tool_glob.go`，彻底移除热路径 `git check-ignore` 外部子进程派生。
5. **Phase 5（P2）— 移除侧栏悬停卡 60 FPS `guardLoop`**
   - 删除 `internal/app/sidebar/sessions/sidebar_session_card.go` 中的 `guardLoop` 帧轮询，完全依赖既有 `win.OnBlur` → `DomainOverlays` 事件关闭悬停卡；在 `internal/app/shell/sidebar_migration_test.go` 补充悬停卡稳态 1 秒帧率 `≤ 4` 帧回归断言。

---

## 四、自动化门禁与 Windows 10 真机前后对照验收（`3f04e5fb`）

### 4.1 自动化测试与 CI 门禁
- [x] **并发竞态回归**：改动涉及的全部子包（`diagnostics`、`panel/frame/...`、`builtin/web/...`、`tools/...`、`sidebar/sessions`、`shell -run TestSidebarMigration`）执行 `GOWORK=off go test -trimpath=false -race -count=3` 全部 **PASS**。
- [x] **静态门禁与依赖契约**：`make check-fast`（`gofmt`、`go tool mygo vet .`、`i18n`、219 包 `check-imports`、`check-theme-transitions`、`check-mygo-pitfalls`、1679 文件 `≤ 400` 行 `check-file-size`、`check-package-layout`、`check-app-concurrency`、`TestRegressionSmoke`）与 `make check-sdk` 全部 **PASS**。
- [x] **双模块全量无头单测**：`make test`（根模块含 `internal/app/shell` 全量 + `pkg/` 子模块）100% **PASS**。

### 4.2 Windows 10 4C/4T 真机修复前后实测对照

#### 完整 10 会话 + 9 子智能体 + 7 WebView2 标签全量压测

| 指标 | 修复前（`a776cec8`） | 修复后（`3f04e5fb`） | 改善幅度 |
|---|---:|---:|---|
| 会话与子智能体完成度 | `9/10`（1 会话永久挂起，60s 排空超时） | **`10/10` + `9/9` 全部干净完结** | 挂死清零 |
| 排空耗时（`drain`） | `60s` 超时未排空 | **`7s` 归零** | **8.6×** |
| 浏览器截图 / 交互 / 总工具数 | `6` / `27` / `411`（`0` 错 `0` panic） | **`12` / `42` / `424`（`0` 错 `0` panic）** | 截图 **+100%**、交互 **+56%** |
| 满载 20 次切会话（`p50` / `avg` / `max`） | `614.7 / 767.9 / 3,301.8 ms` | **`275.8 / 353.1 / 1,015.9 ms`** | **`p50 -55%` / `max -69%`** |
| 满载 20 次无障碍树 `tree`（`p50` / `max`） | `33.2 / 422.2 ms` | **`20.9 / 155.1 ms`** | **`p50 -37%` / `max -63%`** |
| 峰值并发子进程数（`peak` / `interactive`） | `32` / `27` | **`13` / `17`** | **`peak -59%`** |
| 峰值稳态内存（主进程 PWS 均值 / 整套 PWS `p50`） | `179.8 / 509.2 MB` | **`134.6 / 464.6 MB`** | 主进程 **-45 MB** / 整套 **-44.6 MB** |
| 冷却期 WebView2 进程 / 渲染器 / 整套 PWS `p50` | `12` / `7` / `448.8 MB` | **`10` / `5` / `392.5 MB`** | LRU 恢复正常，**-56 MB** |

#### 受控 A/B 隔离探针前后对照

| 场景 | 修复前 | 修复后 | 改善幅度 |
|---|---:|---:|---|
| Run A（0 浏览器 + `trace` 面板）切会话 `p50` / `max` | `670.1 / 2,357.2 ms` | **`192.9 / 353.0 ms`** | **`3.5×` / `6.7×`** |
| Run A `trace` 面板滚轮冻屏 | `11,608.8 ms` | **`232.9–354.6 ms`** | **33–50×** |
| Run A 最差单帧耗时 / 分配 / GC | `5,836.7 ms` / `337.6 MB`（`2.4M` 对象）/ `10` GC | **`275.5 ms` / `1.1 MB` / `0` GC** | 单帧 **21×**、分配 **307×** |
| Run A `grep`/`glob` 最长工具耗时 | `10.3–13.0 s` | **`5.0 s`** | 子进程风暴消除 |
| Phase B2 可见 / 隐藏 / `0×0` 截图 | `75.3 ms` / `24,865 ms` 挂起 / `14,912 ms` 挂起 | **`64.7 ms` / `2,017 ms` 快失败 / `2,010 ms` 快失败** | 隐藏态永久挂起彻底根治 |

### 4.3 已知边界与后续观察项
1. 在 4 核 4 线程硬件上同时运行 10 会话 + 9 子智能体 + 17 个外部脚本子进程时，剩余切会话中位耗时（`275.8 ms`）主要受物理核数与外部进程 CPU 竞争限制。
2. 移除侧栏 `guardLoop` 后无头回归确认静置帧率 `≤ 4 frames/s`、Windows 冷却中位 CPU 降至 `0%`，但 Windows 实机空载仍存在另一处周期约 2–3 秒的间歇性 CPU 脉冲，留待后续 Windows `pprof`/ETW 专项排查。
