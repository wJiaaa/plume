# #007 右侧 150KB 超大 Markdown 预览高速首次滚动 CoreText/ICU 断行尖刺

| 字段 | 内容 |
|---|---|
| 编号 | `#007` |
| 创建时间 | `2026-12-09 10:18` |
| 核验时间 | `2026-12-09 10:28`（最终验收：`2026-12-09 12:20`） |
| 代码基线 | `HEAD=2f455a5b` / `mygo@v1.0.0-beta.4` → 集成验收 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8` |
| 优先级 | **P2** |
| 核验状态 | 已核实（真问题） |
| 修复状态 | `[x] 已修复`（提交 `056ae4cd`，验收时间 `2026-12-09 12:20`） |
| 来源 | Plume 桌面端 150KB Markdown 预览高速滚动采帧/火焰图与 `auditor-perf` 源码核验（新增性能问题） |

---

## 现象与量化实测证据

1. **超大 Markdown 预览极高速首次滚动偶发单帧掉帧尖刺**
   - 在右侧面板打开 **150KB 超大 Markdown 文档** 并执行高速首次滚动时，采样 **180 帧中出现 3 帧 `16–21.5ms` 的耗时尖刺**（轻度突破 60Hz `16.67ms` 帧预算）。
2. **火焰图热点指向 CoreText/ICU 断行迭代器**
   - 采样火焰图中有 **`39 samples`** 集中在 macOS CoreText 底层调用的 ICU 断行路径：`ubrk_open` → `icu::RuleBasedBreakIterator`。
3. **影响范围有限**
   - 仅发生在超大文档（如 150KB）极高速首次滚动新块进屏的极少数帧（`3/180` 帧），回滚或常规文档表现平稳，定级为 **P2** 专项优化项。

---

## 已核实的源码根因

1. **Plume 侧超细粒度切块 + 极小 `Overscan(1)` 叠加 `WrapCode = true`**
   - `internal/app/panel/preview/panel_preview_text.go:21-36`：对 `>= 8KB` 的 Markdown 文档按 `previewMdChunkTargetWeight = 1` 切分为大量细粒度块（分块逻辑见 `internal/ui/engines/markdown/chunks.go:39-107, 168-192`）。
   - `internal/app/panel/preview/entry.go:192, 215-246`：
     - `L192` 开启 `st.Md.WrapCode = true`（强制对带语法高亮 `ui.Spans` 的代码块逐行软折行）；
     - `L215-246` 使用 `ui.List(...).Overscan(1)` 虚拟化渲染列表。
   - 由于 `Overscan(1)` 预挂缓冲极薄，高速滚动时单帧往往需要同时首次挂载并排版多个未测量的 `ViewChunk`（`internal/ui/engines/markdown/chunks.go:243-293`）。
2. **MyGo macOS CoreText 对富文本与非 Latin 文本绕过快路径，触发 ICU 断行**
   - `github.com/egoist/mygo@v1.0.0-beta.4/internal/text/coretext_darwin.go:1071-1168`：
     - `keeps()` 在 **`L1160`** 遇到富文本 `len(spans) > 0`（高亮代码、加粗、行内代码、链接等）直接返回 `false`；
     - 非纯 Latin 字符（中文 / CJK / 弯引号等）亦在 **`L1127`** 跳过 `wrapKept` 快路径；
     - 全部落入 **`L1115`** `newTypesetter`（`CTTypesetterCreateWithAttributedString`，`L1493-1496`）与 **`L1406`** `ct.suggestLineBreak`（`CTTypesetterSuggestLineBreak`），触发 macOS CoreText 内部首次构造/运行 ICU `ubrk_open` → `icu::RuleBasedBreakIterator`。单帧并发挂载多块时即累计出 `16–21.5ms` 尖刺。

---

## 同类波及面排查（Sibling Sweep）

| 源码位置 | 场景 / 路径 | 裁决 | 说明 |
|---|---|---|---|
| `internal/app/panel/preview/panel_preview_text.go:21-36`<br>`internal/app/panel/preview/entry.go:192, 215-246` | 右侧面板超大 Markdown（`>= 8KB`，实测 150KB）首次高速滚动 | **真问题（P2）** | `Overscan(1)` + `WrapCode = true` + 单帧多 chunk 首次进屏集中触发 CoreText/ICU 断行 |
| `< 8KB` 常规 Markdown 预览 / 已滚过命中排版缓存的段落 | 常规体积文档或二次回滚 | **低影响 / 稳态安全** | 不存在单帧集中冷启动多 chunk 断行尖刺 |

---

## 建议修复方向（Plume 侧可控优化方案）

虽 CoreText/ICU 构造位于 macOS 系统层，但 Plume 侧具备明确可控的削峰手段：
1. **调大虚拟列表 `Overscan` 预挂余量**：在 `internal/app/panel/preview/entry.go:215-246` 适度提高 `ui.List` 的 `Overscan` 数量（并评估 `panel_preview_text.go:21-36` 的 `previewMdChunkTargetWeight` 平衡），将新 chunk 的首次排版平摊到连续多帧，避免单帧集中冷启动。
2. **超大预览文档审慎评估 `WrapCode` 策略**：针对超大文档（或密集高亮代码块场景），评估是否默认保持代码块横向滚动（而非强制 `st.Md.WrapCode = true`），大幅减少高亮 `ui.Spans` 落入 `coretext_darwin.go:1160` 慢路径的折行计算量。
3. **空闲帧增量预温（可选）**：在文档打开后或滚动停歇的空闲帧内，按帧预算渐进预排版视口邻近 chunk，进一步摊薄首次进屏尖刺。

---

## 修复与验收任务清单

- [x] 调优 `internal/app/panel/preview/entry.go:215-246` 的 `Overscan` 参数与 `panel_preview_text.go:21-36` 的分块权重配置，平滑高速首次滚动时的单帧挂载峰值。
- [x] 评估超大预览文档下的 `st.Md.WrapCode`（`entry.go:192`）策略或空闲帧渐进预温机制，降低高亮代码块 `ui.Spans` 对 CoreText/ICU 的集中冲击。
- [x] 构造 150KB 中英文混排 + 多代码块 Markdown 基准文档，在真实 Metal 进程复测高速首次滚动 180 帧耗时分布，确认 `16–21.5ms` 尖刺明显收敛或消除，并补充预览滚动无头回归单测。

---

## 修复落盘与实测验收结果

- **修复提交**：`056ae4cd`，验收基线 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`，验收时间 `2026-12-09 12:20`。
- **核心改动**：
  - 在 `panel_preview_text.go`、`panel/preview/entry.go` 与 `internal/ui/engines/markdown/view_lists.go` 补齐 `RowStyle(..., s.Width(s.Fill))`、`Box` `s.Width(s.Fill)` 与列表项 `style.Basis(0)`，彻底短路原本占 75% CPU 的冗余 `fitWidth -> contentWidths -> textWidest` 双遍 CoreText/ICU 扫描；
  - 对超大文档（`>= 48KB`）启用 `Overscan(3)`（常规 `>= 8KB` 为 `Overscan(2)`）并默认关闭代码块强折行（`WrapCode = false`，常规 `< 48KB` 保持 `WrapCode = true`），维持 `previewMdChunkTargetWeight = 1`。
- **自动化门禁与真机 Metal 验收（`#33`、`#34`）**：
  - 新增 `panel_preview_markdown_scroll_perf_test.go` 回归测试通过（无头 155KB 180 帧高速首滚由 `max 18.85ms` 降至 `avg 0.96ms / p95 1.62ms / max 3.21ms`）；`PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate` 与 `make check` 全绿；
  - 真机 Metal 进程加载真实 150KB `人性研究论文.md` 从 `scrollY=0` 冷启动横扫 25,200px（180 步 60Hz）：由优化前 **`max 21.54ms` / `3/180 > 16.67ms` / `ICU ubrk_open` 39 样本** 降至 **`avg 3.43ms / p95 6.54ms / max 11.15ms`**（**`0/180 > 16.67ms`**、`max -48.2%`、`ICU ubrk_open` 降至 **`15` 样本 / -61.5%**、`clipMasker = 0`）；浅/深双主题下 150KB 预览拖拽缩窄/加宽（`448px → 304px → 613px`）锚点段落精准锁定 **`0.0px` 漂移**，视觉审计 **PASS**。
