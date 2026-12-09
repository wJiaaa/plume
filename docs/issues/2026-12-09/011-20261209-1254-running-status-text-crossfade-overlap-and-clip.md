# #011 流式运行状态栏换句原地叠字、tok/s 读数硬裁切与工具胶囊切换残影

| 字段 | 内容 |
|---|---|
| 编号 | `#011` |
| 创建时间 | `2026-12-09 12:54` |
| 核验时间 | `2026-12-09 13:15` |
| 代码基线 | `HEAD=27e83929` / `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P2** |
| 核验状态 | 已核实（真问题，两段录屏均独立复现且源码 100% 实锤） |
| 修复状态 | `[x] 已修复并验收 PASS`（`db1db716` + 联动 `117f7997`） |
| 来源 | 桌面端复现录屏 1（60fps）与录屏 2（30fps）逐帧审计附带实锤发现 |

---

## 现象与量化实测证据

1. **流式状态栏换句时新旧文案原地交叉叠字（两段录屏均稳定复现）**
   - 录屏 1 `f_0460` (`7.650s`)：底部流式运行行短语切换瞬间，旧句 `Nearly there...` 与新句 `Wrestling with it...` 在同一水平位置半透明叠印，文字模糊难辨。
   - 录屏 2 `f_0045` (`1.467s`)、`f_0118` (`3.900s`)、`f_0120`–`f_0121` (`3.967s`–`4.000s`)：右侧子 Agent 面板底部状态栏在英文短语与中文工具活动文案切换时，中英文字符直接叠印在一起。
   - 录屏 1 `f_0540`–`f_0542` (`8.983s`–`9.017s`)：上方工具胶囊从「正在更新待办」切换为「更新待办 >」时，旧绿蓝扫光文案与新静息文案原地双字重叠残影。
2. **`tok/s` 速率读数出现时逐字符硬裁切（录屏 1 `f_0385`–`f_0390`, `6.400s`–`6.483s`）**
   - 审批通过后流式速率首次出现时，行尾 `6.3 tok/s` 在连续 6 帧内被垂直硬切出残缺字形：`6.3 tok,` → `6.3 tok/` → 半截 `s` → 完整 `6.3 tok/s`，观感粗糙。
3. **工具汇总胶囊追加图标瞬间下方运行行单帧骤暗 / 新胶囊首帧压盖（录屏 1 `f_0512`, `f_0526`）**
   - `f_0512` (`8.517s`) 工具汇总行新增彩色品牌图标瞬间，下方运行行出现 1 帧明显骤暗闪隐；`f_0526` (`8.750s`) 新插入「正在更新待办」工具胶囊首帧下半截与运行行短暂重叠压盖。

---

## 已核实的源码根因

1. **`PlumeSwapContent` / `PlumeSwapText` 垂直偏移过小且未隔离旧句文案快照**
   - `internal/app/state/anim/motion_swap.go:27-29, 99-128`：`SwapStyleSwap` 配置 `enterY: 2.5`（旧句 `Exit: Y(-2.5), Opacity(0)` `100ms`、新句 `Enter: Y(+2.5), Opacity(0)` `160ms`），两者**同步交叉淡入淡出**且垂直总错位仅 `5px`（不足 `13px` 字高的 40%），新旧字形必然在中心重叠产生糊字；`chat_tools_swap.go:108` 的工具胶囊复用同一 `SwapStyleSwap`。
   - `internal/app/state/anim/motion_swap.go:157-173`（`plumeAnimatedText`）：与 `chat_tools_swap.go:109-115` 有 `snap := ui.Untrack(read)` 不同，`PlumeSwapText` 内部直接把共享响应式闭包 `text`（来自 `chat_running_view.go:286` 的 `func() string { return phraseMemo.Get().text }`）传给 `PlumeGlideText` / `ui.Text`；当 `swapKey` 变更时旧 `inner` 在退场前未冻结旧句文本，加剧两层重影。
2. **`PlumeReadout` 展开期用 `s.Width(g * w)` + `s.Overflow(s.Clip)` 无柔化硬剪字符**
   - `internal/app/state/anim/motion_readout.go:66-101`：`PlumeReadout` 在 `open` 变 `true` 时以 `PlumeDurationSlow`（`300ms`）将容器宽度从 `0` 线性裁切展开至 `w`，且未提供右缘渐变柔化或纯位移淡入，导致 `6.3 tok/s`（`chat_running_view.go:293`）前 6–10 帧呈现明显断字裁切。
3. **运行行入场淡入与工具列表行高接入节奏不同步**
   - `internal/app/chat/running/chat_running_view.go:214-234`：`modeKey` 或局部重建触发 `anim.AnimateArrivalFade(row, ...)` 造成运行行重新从透明淡入（单帧骤暗）；新工具行首帧布局高度接入与下方运行行位移存在 1 帧步调差。

---

## 建议修复方案

1. **升级 `PlumeSwapContent` / `PlumeSwapText`（根治原地叠字）**
   - 在 `plumeAnimatedText`（`motion_swap.go:157-173`）为每个 `swapKey` 实例快照并隔离旧句文案（仅当当前 `readKey() == ownKey` 时跟随同键文本更新，键切走后冻结旧句文本直到退场结束）。
   - 调整 `SwapStyleSwap` 过渡节奏：缩短旧句退场至 `70ms`（更早清空旧字形）、为新句入场增加 `45–60ms` 短延迟或拉大轻柔垂直滚动位移（`±6px` 配合容器 `Overflow(Clip)` 净滚出/滚入），确保新旧两句字形绝不同屏半透明重叠糊成一团。
2. **优化 `PlumeReadout` 展开效果（根治 `tok/s` 硬断字）**
   - `motion_readout.go:66-101` 展开期缩至 `180ms`，并在展开途中于容器右缘绘制纯 GPU 背景色柔和渐变条（参考 `motion_swap.go:78-96` 已有纯 GPU `FillGradient` 模式，严禁使用 `el.Mask`），或对短固定读数（如 `tok/s`）直接采用自然宽度占位 + 纯 `Opacity + X(-4→0)` 柔滑浮现，零断字裁切。
3. **核查运行行 `modeKey` 稳定性与工具行接入节奏**
   - 核实 `chat_running_view.go:214-234` 在工具总结行追加图标时不误触发运行行重建或 `AnimateArrivalFade` 重播，并检查新工具胶囊首帧布局高度同步。

---

## 修复与验收任务清单

- [x] 修复 `internal/app/state/anim/motion_swap.go:100-173`：为 `PlumeSwapText` 增加旧句快照隔离，并改为错峰/净滚出过渡消除新旧文案同屏叠字（同步验证 `chat_tools_swap.go` 工具胶囊切换零重影）。
- [x] 优化 `internal/app/state/anim/motion_readout.go:66-101`：消除 `tok/s` 出现时的硬裁切残缺字形（零 `el.Mask`、纯 GPU）。
- [x] 核查并消除 `chat_running_view.go:214-234` 工具总结更新瞬间的运行行单帧骤暗与新工具胶囊首帧压盖。
- [x] 补充 `TestPlumeSwapTextZeroOverlapAndSnapshotIsolation`、`TestPlumeReadoutNoHardClipOnFirstAppearAndClose`、`TestToolCapsuleDoneSwapNoDoubleTextOverlap` 逐帧像素断言并复测 `ReduceMotion` 瞬切全部 PASS。

---

## 验收记录（`2026-12-09 16:35`）

- **关联提交**：`db1db716`（核心修复）+ `117f7997`（`PlumeSwapText` 接入 Agent Plan Footer）
- **自动化与真机验证**：换句零叠字、`tok/s` 读数无硬裁、工具胶囊切换零重影与全量 `make check` / `-race` / 双主题终验全部 **PASS**。
