# 需求 #013 统一交互动效封装、原子化组合式 UI 底座与全链路体验精修

- **创建时间**：`2026-12-10 15:10`
- **优先级**：**P0**
- **当前状态**：`[~] 工程验收通过（待用户人工验收）`
- **关联前置**：[#008 极简减法](../2026-12-09/008-20261209-2353-minimalist-de-overdesign-pass.md) · [#009 可读性门禁](009-20261210-0030-anti-line-cramming-clean-abstraction-and-lint.md) · [#010 计划卡与侧栏精简](010-20261210-0626-minimalist-sidebar-hover-and-plan-card-stripping.md) · [#011 MyGo 1.0 收口](011-20261210-0942-mygo10-cleanup-zero-compat-plan.md) · [#012 架构与重复封装治理](012-20261210-0954-cohesive-abstractions-and-maintainability.md)

> **一句话目标**：一次性解决真机复现的 **6 处界面与动效缺陷**（计划卡文字溢出碰撞、Plan 卡片冗余折叠与侧栏详情缺失、子智能体运行态不可见、停机提示行违和、图片灯箱非线原位开合不顺滑、菜单出现存在位移动且全站不统一），并同步在 `internal/ui/` 沉淀 **统一交互动效封装 + `Tokens → Atoms（ClickableBox / Surface / Text / BackdropBlur）→ Molecules` 高复用原子组合架构**，按「每批修改 → 全量扫描 + 逐文件精查代码 → 修正再推进」闭环执行。

---

## 一、已核实的问题清单与源码级根因诊断

所有问题均来自桌面端真机复现截图、侧栏菜单交互复现录屏及对应源码逐行核查。

### Q1. 计划卡进行中步骤文字溢出并与右侧计时器重叠（附：右栏代码块长行微裁切）
- **复现现象**：计划卡第一条进行中步骤的长标题直接盖在右侧计时器（如 `5m 18s`）之上，并继续向右顶出卡片边缘被生硬切掉，无省略号也无渐隐；右侧子 Agent 详情区内的代码块长行在右缘同样存在紧贴裁切。
- **源码根因**：
  - `internal/ui/molecules/agentplan/plan_step_parts.go:284-289` 在 `StepActive` 态渲染 `hooks.ActiveTitle(...)` 时，外层 `ui.Row` 缺少 `s.Overflow(s.Clip)`。
  - 实际绑定的 `PlumeGlideText`（`internal/app/state/anim/motion_effects.go:149-238`）把容器宽度固定为文本自然全宽 `s.Width(initW + 2)`，且内部 `ShapeText(str, textStyle, 0)` 未传入最大宽度限制、未做截断与省略号处理，导致扫光文字压盖右侧计时器（`internal/ui/molecules/agentplan/plan_step_row.go:328`）并绘制越界。

### Q2. Plan / Plan Mode 卡片保留多余展开/折叠操作，且缺少点击进右侧详情栏的入口
- **复现现象**：计划卡顶部仍有 `0/3 ^` 折叠开关，行内仍存在子步骤展开/折叠机制，视觉不够清爽简洁；点击步骤无法打开右侧 `panel/plan` 查看详情。
- **源码根因**：
  - `internal/ui/molecules/agentplan/plan_card.go:111-114`、`220-240` 保留了顶栏折叠切换与整卡 `springCollapse`；`internal/ui/molecules/agentplan/plan_step_row.go:96-98`、`324-342` 保留了行内子步骤展开切换。
  - `#010-D` 移除了 `cards.Host.OpenPlanPanel`，导致 `internal/app/chat/transcript/cards/todo_card.go:439-487` 的 `buildUnifiedPlanCallbacks` 断开右侧详情联动；而右侧完整详情面板 `internal/app/panel/plan/panel_plan.go` 仍健在。
- **产品演进决策（更新 `#010-D` 契约）**：保持「绝不自动弹窗打扰用户」，同时**恢复并精雕用户主动点击打开右侧详情的能力**——卡片本身彻底去掉展开/折叠操作、做到极致清爽简洁；用户想看细节时点击步骤或卡片详情入口，在右侧栏平滑展开查看。

### Q3. 子智能体状态浮层看不出「哪些智能体正在执行」
- **复现现象**：底部灵动岛胶囊明确显示「1 个子智能体运行中」，但点开 `子智能体状态` 浮层后，7 行仅有静态的 `[彩色头像] + 名称`，一眼完全分辨不出哪一个正在运行、哪几个已完成。
- **源码根因**：`internal/ui/molecules/agentplan/status/status_card_body.go:106-176` 的 `buildMinimalAgentRow` 剥离了全部运行态视觉锚点，小尺寸头像微动效在多行彩色图标中辨识度不足。

### Q4. 消息底部停机恢复行（`检测到重复执行相同调用且无进展，本轮已自动停止 · ↻`）视觉怪异且语义违和
- **复现现象**：复制/点赞操作栏下方、Plan 卡片上方孤零零飘着一行浅灰字、一个圆点 `·` 和一个无文字的迷你刷新图标 `↻`，像误渲染出来的调试文案；且在模型刚正常说明“结束本轮等待子智能体报告”时出现该提示，令人困惑。
- **源码根因**：
  - `internal/app/chat/transcript/chat_message_footer.go:223-298`（`resumeNoteForStoppedTurn` 与 `buildResumeRowFor`）直接用无容器、无状态图标的裸 `ui.Row` 承载 `13px` 淡灰字 + `·` + `11px` 裸 `RotateCcw` 图标，动作含义藏在悬停 Tooltip 里，既缺容器层级也不直观。
  - `StopReasonStalled` 与普通用户中断共用同一弱脚注形态，且需要核查“等待子智能体回调结束本轮”场景是否错误触发或错误展示了停滞原因。

### Q5. 图片点击原位放大与再次点击缩回动效不流畅，与 Satin 标杆存在明显差距
- **复现现象**：打开图片预览不够丝滑非线性，放大后再次点击图片没有反应，偶发闪跳或不从图片原位飞出/缩回。
- **源码根因（对比 `internal/app/desktop/overlays/overlays_lightbox.go`、`internal/app/state/anim/image_flight.go` 与 Satin `packages/satin-ui/src/media/lightbox.js`）**：
  1. **吞掉图片单击**：`overlays_lightbox.go:265` 的 `stage.OnClick(func() {})` 拦截了点击，导致再次点击图片无法关闭。
  2. **开合共用单一曲线**：当前展开与回飞共用 `260ms EasePlumeOut`，缺少 Satin 的非对称手感——展开 **`340ms cubic-bezier(.2, .9, .3, 1)`**、回飞 **`260ms cubic-bezier(.26, .68, .3, 1)`**、以及缩放/平移态关闭前先 **`220ms cubic-bezier(.4, 0, .2, 1)` 回正到 1×**。
  3. **三层定时器互换易闪白**：`flyingSig`（飞行层）、`ui.Image`（静止层）、`closingSig`（独立关闭层）借助回调定时切换，易出现 1 帧白闪或位置抖动。
  4. **缺可见裁切区还原与反向打断**：未按滚动视口计算真实可见裁切区（Satin `seenPart`），不支持中途点击反向平滑折返，部分图片入口未采集 `OriginRect` 时退化为居中淡入。

### Q6. 侧栏 `...` 菜单出现存在「位移动」，且全站菜单出现/消失动效未统一封装
- **复现现象（桌面端侧栏菜单交互复现录屏）**：点击会话 `...` 弹出菜单时有明显横/纵向位移感，且站内不同菜单的开合时长、位移方向和关闭逻辑不一致。
- **源码 4 个叠加根因**：
  1. **强制方向平移**：`internal/ui/molecules/overlay/popover_motion.go:65-66`、`156-197` 写死了入场 `style.X(-6)` / `style.Y(±6)` 与退场 `4px` 位移（历史为了避开 `Scale + Overflow(Clip)` 触发 CPU `ClipMask` 而退化为滑移）。
  2. **额外 `-5px` 纵向偏置**：`internal/ui/molecules/overlay/popover.go:200-202` 在 `PlacementRight + AlignStart + SurfaceMenu` 下额外注入 `style.Y(-(PopoverMenuInset + 1))`，叠加入场偏移形成漂移感。
  3. **次帧翻转重算跳动**：`internal/ui/molecules/overlay/popover.go:266-281` 首帧按预设边计算，次帧读取 `panel.AttachedPlacement()` 后若遇边缘翻转或夹紧会二次重定位。
  4. **入口未走统一宿主与预设碎片化**：`internal/app/sidebar/sessions/sidebar_session_menu.go:30-58` 直接用 `ui.DynamicOn` 重建节点而非受控 `PopoverHost`；同时 `CommandMenu`（`130ms/4px`）、`Popover`（`175ms/6px`）、`StatusIsland`（自写弹簧）与部分右键菜单各行其是。

---

## 二、目标架构：统一动效封装 + 原子化/分子化组合式 UI 体系

### 1. 现状架构痛点
- **可点击态机重复 6+ 份**：`atoms/action/{button,icon_button,chip}.go`、`molecules/overlay/menu.go`、`molecules/form/select.go`、`molecules/agentplan/status/status_card_body.go` 等处各自重复手写 `ui.ButtonBase` + `Hover` / `Pressed` / `Active` / `Selected` / `Disabled` + `CursorPointer` + `theme.HoverAttr`。
- **容器与文字属性零散平铺**：背景色层级、边框、圆角、毛玻璃背景虚化、字体、字号、字重、语义色、单行省略、等宽数字在各业务层大量手写重复样式。
- **动效事实源分散 4 处**：`tokens/motion`、`tokens/theme`、`molecules/overlay/popover_motion.go`、`app/state/anim/`，导致菜单、弹窗与灯箱无法统一治理。

### 2. 目标目录结构与容量合规检查

严守 `AGENTS.md` 硬红线：**目录扇出 ≤ 7、单包手写生产 `.go` ≤ 12、单文件 ≤ 650 行、L2 零 `*app` 依赖、精确登记 `scripts/ci/lib/check_imports.py` 的 `ALLOWED_MATRIX`**。

```text
internal/ui/
├── tokens/                           # L2.1 设计变量与唯一动效事实源（4/7 子目录）
│   ├── theme/                        # 颜色语义、字阶、间距、圆角、层级、模糊等级（12/12，不增文件）
│   ├── motion/                       # ★ 全站统一交互动效封装库（现有 4 → 7/12 文件）
│   │   ├── curves.go                 #   非线性曲线（SatinOpen / SatinBack / SatinInOut / EaseOut）
│   │   ├── spec.go                   #   结构化 Spec 与深浅渐变防颜色滞后清洗
│   │   ├── interactive.go            #   ★ 交互态动效（Hover / Pressed / Focus 微过渡）
│   │   ├── overlay_motion.go         #   ★ 全站浮层/菜单/弹窗统一零位移开合预设
│   │   ├── flight_motion.go          #   ★ Satin 同款共享元素飞行插值（Rect/Radius/Clip/InOut）
│   │   ├── edge_track.go             #   边缘跟踪工具
│   │   └── value_readers.go          #   响应式值读取辅助
│   ├── icons/                        # Lucide 线形底座 + 官方彩色品牌图标
│   └── codetheme/                    # 代码高亮色板
│
├── atoms/                            # L2.2 不可再分的原子原语（6 → 7/7 子目录，刚好满编合规）
│   ├── primitive/                    # ★ 新增：全站核心基础原语（5/12 文件，见名知意）
│   │   ├── clickable_box.go          #   可点击盒子：统一 Hover/Pressed/Active/Selected/Disabled/Focus/微动效
│   │   ├── surface.go                #   容器表面：背景层级/边框/圆角/阴影/内边距变体
│   │   ├── backdrop_blur.go          #   背景虚化/毛玻璃原子（分档位 + 降级实底 + 零 CPU ClipMask）
│   │   ├── text.go                   #   文本原子：字体/字阶/字重/颜色/单行省略/等宽数字/安全扫光
│   │   └── focus_ring.go             #   统一键盘聚焦环原子
│   ├── action/                       # 动作原子（组合 primitive.ClickableBox + Text，9/12）
│   │   ├── button.go                 #   标准按钮（复用 ClickableBox + Text）
│   │   ├── icon_button.go            #   纯图标按钮（复用 ClickableBox）
│   │   ├── chip.go                   #   标签/胶囊（复用 ClickableBox + Text）
│   │   ├── copy_button.go            #   复制按钮
│   │   ├── dropdown_chevron.go       #   全站 0°↔180° 旋转指示箭头
│   │   └── animated_icon*.go         #   Lucide Animated 部件级微动效图标
│   ├── display/                      # 纯展示原子（徽章/头像/分割线/纯展示卡片，12/12）
│   ├── feedback/                     # 反馈原子（空态/状态点/Toast/★ 轻量 Notice 提示条，4/12）
│   ├── layout/                       # 布局与滚动原子（12/12，含子包 layout/viewport）
│   ├── mascot/                       # 四大家族 AI Mascot 渲染原子（10/12）
│   └── edgefade/                     # 滚动边缘渐隐原子（1/12）
│
├── molecules/                        # L2.3 原子组合而成的分子模块（7/7 子目录，零新增顶层目录）
│   ├── overlay/                      # ★ 统一浮层/菜单/弹窗/灯箱家族（11/12 + 二级子包 lightbox）
│   │   ├── popover.go                #   统一 Popover + PopoverHost（零位移动、首帧定位）
│   │   ├── popover_layout.go         #   浮层视口夹紧与滚动区边缘渐隐
│   │   ├── popover_motion.go         #   消费 tokens/motion/overlay_motion.go，废除 6px 位移
│   │   ├── menu_shell.go             #   菜单外壳（复用 Surface + BackdropBlur + OverlayMenu 动效）
│   │   ├── menu.go                   #   菜单项（复用 ClickableBox + Text，删自写五态色机）
│   │   ├── context_menu.go           #   右键菜单（薄封装 Popover）
│   │   ├── dropdown.go               #   下拉选择浮层（复用 Popover + MenuItem）
│   │   ├── command_menu*.go          #   斜杠/命令菜单（复用统一 OverlayMenu 动效与 ClickableBox）
│   │   ├── dialog.go                 #   模态对话框（复用 Surface + OverlayDialog 动效）
│   │   ├── pointer_gate.go           #   键鼠防抢焦门控
│   │   └── lightbox/                 #   ★ 二级子包：Satin 标杆共享元素图片灯箱分子（3/12）
│   │       ├── lightbox_flight.go    #     状态机与 Satin 曲线飞行/缩放回正/中途反向折返
│   │       ├── lightbox_view.go      #     单层连续渲染视图 + 暗幕 + 极简工具条 + 单击关闭
│   │       └── lightbox_trigger.go   #     图片触发器（自动采集可见裁切矩形 seenPart 与圆角）
│   ├── form/                         # ★ 统一表单家族（复用 Surface + ClickableBox + Text，12/12）
│   │   ├── select.go                 #   下拉选择触发器（ClickableBox + Text + DropdownChevron）
│   │   ├── textfield.go              #   文本输入框（Surface + FocusRing + Text）
│   │   └── ...                       #   既有 switch/slider/segmented/search/field 等复用原语
│   ├── agentplan/                    # ★ 极简清爽计划卡 + 子智能体状态（10/12 + status 7/12）
│   │   ├── plan_card.go              #   无折叠极简计划卡（Surface + Text + 详情入口）
│   │   ├── plan_step_row.go          #   步骤行（ClickableBox + 安全单行截断 Text → 点开侧栏）
│   │   └── status/                   #   子智能体浮层（运行态置顶 + 呼吸点/微标 + ClickableBox）
│   ├── codeview/                     # 代码块分子（补齐长行右缘横滚渐隐缓冲）
│   ├── diffstream/                   # Diff 流分子
│   ├── docgrid/                      # 文档网格分子
│   └── table/                        # 表格分子
│
└── engines/                          # L2.4 复杂渲染引擎（7/7 子目录，维持现状）
```

> **依赖单向矩阵约束**：
> - `tokens/motion` 仅依赖 `mygo/style`、`mygo/ui` 与 Go 标准库。
> - `atoms/primitive` 仅依赖 `tokens/theme`、`tokens/motion`、`mygo/style`、`mygo/ui`（禁止反引 `atoms/action` 或任何 `molecules/`）。
> - `atoms/{action,feedback}` 与 `molecules/{overlay,overlay/lightbox,form,agentplan,agentplan/status}` 向下消费 `atoms/primitive` 与 `tokens/motion`。
> - 所有新增包与导入边必须同步登记至 `scripts/ci/lib/check_imports.py` 的 `ALLOWED_MATRIX`。

### 3. 核心原语与组合调用设计规范（代码案例）

#### 3.1 底层原子：`ClickableBox` / `Surface` / `Text` / `BackdropBlur`
```go
package primitive

// ClickableBox：全站所有可点击交互区的统一底座（Button / IconButton / Chip / MenuItem / SelectItem / PlanStepRow 共用）
type BoxTone uint8
const (
    ToneGhost       BoxTone = iota // 透明底 → Hover CardHover → Press Elevated（菜单项/列表行/轻按钮）
    ToneSoft                       // Card 浅底 → Hover CardHover → Press Elevated
    ToneCard                       // Card 实底 + 描边
    ToneSecondary                  // CardHover 底（次操作钮）
    ToneOutline                    // 透明底 + Line 描边
    TonePrimary                    // Ink 实底 + Shell 字（主按钮）
    ToneAccent                     // Accent 实底 + 白字
    ToneDanger                     // Danger 实底 + 白字
    ToneDangerGhost                // 透明底 + Danger 字 → Hover Danger 12%（危险菜单项）
    ToneDangerOutline              // 透明底 + Danger 描边
)

type ClickableBoxSpec struct {
    Key       string
    Label     func() string
    Tooltip   func() string
    Tone      BoxTone
    Radius    RadiusToken             // RadiusSM / RadiusBtn / RadiusMenuItem / RadiusCard / RadiusPill
    Height    float32                 // 0 表示自适应
    MinHeight float32
    Width     float32
    MaxWidth  float32
    FillWidth bool
    Padding   s.Attr
    Gap       float32
    Align     s.AlignValue
    Justify   s.JustifyValue
    Active    func() bool             // 键盘高亮 / 弹层展开态（零重建响应式）
    Selected  func() bool             // 选中态（当前模型/当前步骤）
    Disabled  func() bool             // 禁用态（统一降透明度 + 禁用 Hover + 默认指针）
    Ref       *ui.Element
    OnHover   func(in bool)
    OnClick   func()
    Children  func(st InteractiveState) // 透出联动前景/图标色，内容自动随 Hover/Active/Disabled 变化
}

// Surface：容器表面原子（背景层级 + 描边 + 圆角 + 可选毛玻璃虚化）
type SurfaceSpec struct {
    Key     string
    Tone    SurfaceTone // SurfaceCard / SurfaceFloat / SurfaceElevated / SurfaceNotice / SurfaceGlass
    Radius  RadiusToken
    Blur    BlurLevel   // BlurNone / BlurSubtle / BlurMedium / BlurStrong
    Border  BorderTone  // BorderNone / BorderSoft / BorderLine / BorderFloat
    Padding s.Attr
}

// Text：文本排版原子（字体 / 字阶 / 字重 / 颜色 / 单行省略 / 等宽数字 / 安全扫光）
type TextSpec struct {
    Key         string
    Value       func() string // 响应式文案读取器，天然兼容零重建中英热切
    Size        TextSize      // SizeMicro(11) / SizeCaption(12) / SizeBody(13) / SizeTitle(14)
    Weight      s.Weight
    Font        FontFamily    // FontSans / FontMono
    Tone        TextTone      // Ink / Muted / Faint / Accent / Danger / OnPrimary / Custom
    Color       func() s.Color
    SingleLine  bool          // 开启即强制 Grow/Shrink/MinWidth(0)/Overflow(Clip) + 省略截断，杜绝溢出
    TabularNums bool          // tnum 等宽数字，计时器/计数零抖动
    Glide       func() bool   // 运行态扫光（复用同一单行截断宽度，绝不压盖相邻右侧元素）
}
```

#### 3.2 分子复用示例：彻底消除多套手写五态色机
- `atoms/action/button.go`、`icon_button.go`、`chip.go` → 直接组合 `primitive.ClickableBox` + `primitive.Text`。
- `molecules/overlay/menu.go`（`MenuItem`）→ 直接组合 `primitive.ClickableBox`（`ToneGhost` / `ToneDangerGhost`、`RadiusMenuItem`）+ `primitive.Text` + 勾选槽。
- `molecules/form/select.go` → 触发框组合 `primitive.ClickableBox`（`ToneCard`、`Active: spec.Open`）+ `primitive.Text` + `action.DropdownChevron`；下拉选项直接复用 `overlay.MenuItem`。
- `molecules/agentplan/plan_step_row.go` 与 `status/status_card_body.go` → 列表行全部组合 `primitive.ClickableBox` + `primitive.Text`，悬停/选中/微动效与全站菜单完全同源。

---

## 三、逐项交互、视觉与动效交付规格

### S1. 文本防溢出与安全扫光（解决 Q1）
1. 任何开启 `SingleLine: true` 的文本（含运行中扫光文本）均以父级可用宽度为上界，禁止把自身固定为未截断自然宽 `initW`。
2. 扫光文字渲染路径在 `r.W < textW` 时必须按 `r.W` 执行严格裁切与尾部省略号（`…`）或右缘 `14px` 柔和渐隐，保证计划步骤标题与右侧计时器之间至少保持 `12px` 洁净间距，在任意窗口宽度（窄屏/分屏/中英文）下 **0 重叠、0 越界**。
3. 右侧子 Agent 详情代码块长行增加舒适右内边距与横向溢出渐隐提示，避免字符紧贴右边框半截切断。

### S2. 极简清爽 Plan / Plan Mode 卡片 + 微动效 + 右侧详情联动（解决 Q2）
1. **彻底移除卡片内展开/折叠控件**：
   - 删除顶栏 `0/3 ^` 折叠开关按钮与整卡折叠动画；
   - 删除行内子步骤展开/收起切换与内联子步骤抽屉；
   - 执行态计划卡恒定展示极简结构：**清爽顶栏（图标 + 计划标题 + 轻量 `已完成/总步数` 进度 + 右侧极轻「详情」引导）+ 极简步骤单行列表（状态图形 + 单行安全截断标题 + 右侧 `tnum` 轻量耗时）**。
   - Draft 草案态同样保持无折叠极简列表，底部仅保留清晰的 `继续规划 / 批准计划` 操作，点击步骤或详情入口进入右侧栏查看/编辑细则。
2. **微交互与微动效**：
   - 每条步骤行复用 `primitive.ClickableBox`：悬停 `120ms EaseOut` 柔和提亮，行尾平滑淡入极轻 `ChevronRight` 提示（零位移、零跳动）；
   - 进行中步骤保留细腻呼吸点与安全单行微扫光；完成态圆圈平滑绘制勾选；
   - 点击任意步骤或卡片顶栏详情入口 → 经最小 `Host.OpenPlanPanel(sessionID, stepID)` 平滑打开右侧 `panel/plan` 详情面板并高亮定位对应步骤；**仅在用户主动点击时打开，保持绝不自动抢占右侧栏**。
   - 同步更新关联测试以反映“用户显式点击可打开右侧详情，默认与阶段流转仍不自动弹出”的新产品契约。

### S3. 子智能体状态浮层清晰运行态标识（解决 Q3）
1. 在 `internal/ui/molecules/agentplan/status/status_card_body.go` 中保持清爽单行结构，新增明确、克制的运行态识别层：
   - **排序**：正在运行的子智能体默认优先排在列表顶部；
   - **运行中行**：右侧展示「柔和呼吸强调色状态点 + 紧凑 `tnum` 耗时或 `运行中` 轻标签」，左侧小精灵外缘极轻柔和呼吸态（或清晰状态锚点），与底部胶囊的运行中数量一一对应；
   - **已完成 / 失败 / 已停止行**：右侧用极弱态小图标（浅绿微勾 / 柔和告警点 / 弱灰止符）与低对比度辅助色区分，不抢运行中项焦点；
   - **交互**：整行复用 `primitive.ClickableBox`，点击直接打开/切换右侧对应子智能体详情面板，悬停与激活态与全站菜单一致。

### S4. 停机恢复行重构为轻量内联提示条（解决 Q4）
1. 在 `internal/ui/atoms/feedback/` 新增通用轻量提示条原语 `notice_bar.go`（组合 `primitive.Surface` + 语义图标 + `primitive.Text` + 可选 `action.Button`）。
2. `internal/app/chat/transcript/chat_message_footer.go` 的 `buildResumeRowFor` 改用 `feedback.NoticeBar`：
   - 左侧：语义状态图标（异常停滞用柔和琥珀告警图标，用户主动停止用柔和中性暂停图标）+ 简洁说明文案；
   - 右侧：标准 `action.Button`（`ToneSoft` / `ToneOutline`、`SizeSM`，图标 + 明确中文标签「继续」或「重试」），彻底去掉孤立 `·` 和无文字裸 `↻`。
3. 核查并修复停滞原因判定与展示条件：当主会话本轮系正常结束并等待子智能体回调（存在活跃子智能体且未发生真实无效死循环）时，不误标“检测到重复执行相同调用且无进展”。

### S5. Satin 标杆级图片灯箱原位非线性开合（解决 Q5）
在 `internal/ui/molecules/overlay/lightbox/` 沉淀独立分子并由 `internal/app/desktop/overlays/overlays_lightbox.go` 薄装配：
1. **非线性曲线完全对齐 Satin `lightbox.js`**：
   - **打开展开**：双帧预热后启动，**`340ms`，`cubic-bezier(0.2, 0.9, 0.3, 1.0)`**（`motion.SatinLightboxOpen`），从源图真实可见矩形与圆角平滑放大至居中展示矩形，零回弹；暗幕 **`260ms EaseOut`** 同步渐显。
   - **单击关闭行为**：1× 正常预览态下，**再次单击图片本身或暗幕、或按 `Esc` 均直接触发原位回飞关闭**；**双击图片 / 滚轮 / 底部工具条**控制缩放与平移。
   - **缩放态先回正再回飞**：若当前处于放大/平移/旋转态，触发关闭时先以 **`220ms`，`cubic-bezier(0.4, 0.0, 0.2, 1.0)`**（`motion.SatinLightboxInOut`）丝滑回正至 1× 居中态，再无缝衔接回飞动画。
   - **原位回飞**：**`260ms`，`cubic-bezier(0.26, 0.68, 0.3, 1.0)`**（`motion.SatinLightboxBack`），起手轻柔不突跳、落地干脆不拖尾；暗幕同曲线同周期同步淡出。
2. **单层状态机与零闪烁**：
   - 废除飞行层 / 静止层 / 独立关闭层三层定时切换；统一由单一连续渲染层持有当前进度 `t ∈ [0, 1]` 与缩放变换；
   - 支持动画中途点击**实时反向平滑折返**（从当前插值姿态直接倒飞回原位）；
   - 通过 `lightbox.Trigger` 自动采集源图 `Bounds()` 与滚动祖先视口交集（`seenPart` 真实可见裁切矩形与圆角），全站聊天图/Markdown 图/附件图全覆盖；
   - 回飞结束的**同一帧**同步恢复源缩略图可见性后再卸载浮层，彻底杜绝 1 帧白闪；`ReduceMotion` 开启时按规范瞬间切换。

### S6. 全站菜单/弹层统一零位移动效（解决 Q6）
1. **统一动效规格（`tokens/motion/overlay_motion.go`）**：
   - 彻底清零 `6px / 4px` 方向位移动（`OffsetX = 0, OffsetY = 0`）；
   - 统一为 **原位透明度 + 锚点极微缩放**：
     - 入场：**`150ms`，`cubic-bezier(0.2, 0.9, 0.3, 1.0)`**，`Opacity 0 → 1` + 外壳极微 `Scale 0.97 → 1.0`（以贴靠锚点方向为缩放基准）；
     - 退场：**`110ms`，`EaseIn`**，`Opacity 1 → 0` + `Scale 1.0 → 0.985`；
     - `ReduceMotion` 开启时瞬时显隐（禁止零值 `ui.Animation{}` 退化为 500ms 弹簧）。
2. **零 CPU `ClipMask` 工程保障**：
   - 严禁把 `Scale` 与 `Overflow(Clip)+Radius` 叠在同一图元上；缩放变换层仅包裹外层非裁切变换框，圆角/描边/滚动裁切放在内层表面节点，确保 Metal 真机 `clipMasker == 0`。
3. **首帧定位消跳 + 全站统一宿主**：
   - 消除 `popover.go:200-202` 的 `-5px` 突兀偏置与次帧 `AttachedPlacement()` 重算导致的二次跳动；
   - 将 `sidebar_session_menu.go` 从裸 `ui.DynamicOn` 迁入统一 `overlay.PopoverHost`，并同步统一 `Dropdown`、`ContextMenu`、`CommandMenu`、模型菜单与 `StatusIsland` 浮层，全部复用同一套菜单入退场逻辑。

---

## 四、分批实施路线与「每改必扫、逐文件复查」强制执行纪律

> **强制执行闭环纪律（每完成 1 个批次必须完整执行，全部绿灯后才允许进入下一批）**：
> 1. **自动化全检扫描**：执行 `GOWORK=off make check-fast`（覆盖 `gofmt`、全仓 `mygo vet`、目录扇出/单包容量/导入白名单矩阵、650 行上限、R1–R5 反压行、主题过渡、MyGo 陷阱、i18n 与受影响子包单测）及受影响包 `GOWORK=off go test -race -trimpath=false`。
> 2. **逐文件代码精查**：对本批次**每一个新增和修改的 `.go` 文件**逐文件通读审查以下 7 点——① 文件/包命名是否见名知意；② 逻辑是否已下沉复用原子原语、无重复样板；③ 是否零硬编码色值、零裸 `Transition`、零负 `Left/Top`、零 CPU `ClipMask` 风险；④ 是否零构建体 `Signal.Set`/零 `c.Locale()` 重建风险；⑤ 函数体 ≤ 80/120 行、嵌套 ≤ 4 层、自然排版无压行；⑥ 边界值与失败路径处理完整；⑦ 中文包/文件/导出注释准确。发现任何问题当场修改并重扫。
> 3. **交互态真渲染核验**：涉及界面与动效的批次，必须补充先红后绿单测并验证 Hover、点击、开合、裁切、双主题、减弱动效与中英文热切换，严禁仅看静态首帧。

### 实施批次拆解

| 批次 | 核心目标与独占变更范围 | 验收用例与产物 | 状态 |
|---|---|---|---|
| **B1 统一动效与原子底座** | 扩展 `internal/ui/tokens/motion/{interactive,overlay_motion,flight_motion}.go`；新建 `internal/ui/atoms/primitive/{clickable_box,surface,backdrop_blur,text,focus_ring}.go`；新增 `internal/ui/atoms/feedback/notice_bar.go`；登记 `scripts/ci/lib/check_imports.py` 白名单 | `motion_013_test.go`、`primitive_test.go`、`notice_bar_test.go` 独立无头单测与 `-race` 全绿；`check-fast` + 逐文件精查 PASS | `[x]` |
| **B2 菜单零位移统一封装** | 重构 `molecules/overlay/{popover,popover_layout,popover_motion,menu,menu_shell,command_menu,context_menu,dropdown}.go` 接入 `motion.OverlayMenu()` 与 `primitive.ClickableBox`/`Surface`/`Text`；将 `sidebar_session_menu.go` 迁入统一 `PopoverHost` | `popover_zero_shift_test.go`、`sidebar_session_menu_host_test.go` 实测全站菜单 `dx==0, dy==0`、双层非裁切零 CPU `ClipMask`、消除 `-5px` 偏置与次帧跳动；`check-fast` + `-race` + 逐文件精查 PASS | `[x]` |
| **B3 计划卡极简重构、子智能体运行态与停机提示条** | 修复 `PlumeGlideText` / `plan_step_parts.go` 溢出（安全二分截断防撞计时器）；精简 `plan_card.go`/`plan_step_row.go` 去折叠控件、删 `plan_substeps.go` 并接通 `Host.OpenPlanPanel` 右侧详情点击；升级 `status_card_body.go` 运行态置顶与呼吸标识；重做 `chat_message_footer.go` 停机提示条并内核+展示双重抑制等子智能体回调误报；补齐代码块右缘留白与纯 GPU 渐隐 | `agentplan_013_q1_q2_test.go`、`code_013_q1_test.go`、`status_013_q3_test.go`、`resume_notice_013_q4_test.go`、`harness_013_q4_test.go` 先红后绿全绿；`check-fast` + `-race` + 逐文件精查 PASS | `[x]` |
| **B4 Satin 标杆图片灯箱分子** | 新建 `internal/ui/molecules/overlay/lightbox/{lightbox_flight,lightbox_view,lightbox_trigger}.go`；薄化 `internal/app/desktop/overlays/overlays_lightbox*.go`（净减约 248 行）与 `internal/app/state/anim/image_flight.go`；全站聊天图/工具结果图接入原位 `OriginRect` | `lightbox_test.go` 实测 340ms/260ms/220ms Satin 曲线、1× 单击图片与暗幕原位关闭、缩放态先回正再回飞、中途反向折返、`seenPart` 裁切、双层 Overlay 关窗即刻释焦与同帧显隐零白闪；`check-fast` + `-race` + 逐文件精查 PASS | `[x]` |
| **B5 存量组件原子收口与去重** | 将 `atoms/action/{button,icon_button,chip}.go`（净减约 271 行）与 `molecules/form/{select,textfield,search,segmented}.go` 收口复用 `atoms/primitive`，同步修复 `ClickableBox` 四向 Tooltip 透传与固定宽按钮 `NoShrink` 防挤压 | 全量现有组件测试、`atoms/action`、`molecules/form`、设置页 `-race` 与全仓静态门禁零回归 PASS；逐文件精查 PASS | `[x]` |
| **B6 全量门禁、后台 E2E 截帧与真机重启** | 运行全量 `make check`、`make merge-parity`、受影响包 `-race`、严格 120FPS 预算、零干扰后台 `-tags=e2e` 真实 Metal 截帧 + 2× Retina 无头导出审图（同步修复外观页 UI 字体框宽度 `220→280px` 截断）；执行 `make build` 重启本地 `Plume.app`；更新 `#013` 文档与 `todolist.md` | `make check`（223 包 / 1,719 文件 0 违规 / 426+ `shell` 单测 / Windows 交叉编译）、`make merge-parity`、严格 120FPS 4/4、12 帧双主题独立视觉审图 **OVERALL VERDICT: PASS**；本地 `Plume.app` 已同步重启 | `[x]` |

---

## 五、总验收清单

### 工程验收（由执行者与独立复核闭环完成）
- [x] **Q1 修复**：计划卡进行中长步骤标题经 `PlumeGlideText` 安全二分截断与 `s.Overflow(s.Clip)` 保护，与右侧计时器零重叠、零破框；代码块长行补齐右缘留白与纯 GPU 渐隐过渡（`agentplan_013_q1_q2_test.go`、`code_013_q1_test.go` 与 2× 双主题审图 PASS）。
- [x] **Q2 修复**：Plan / Plan Mode 卡片彻底移除顶栏折叠开关与行内子步骤抽屉（净删 `plan_substeps.go`），极简清爽直呈；步骤行悬停微动效细腻，用户主动点击执行步骤或顶栏「详情」经 `Host.OpenPlanPanel` 平滑打开右侧 `panel/plan`，且默认与阶段流转保持绝不自动打扰。
- [x] **Q3 修复**：子智能体状态浮层实现运行中优先置顶、右侧呼吸强调色状态点与轻标签、外层零 Y 位移微缩放及终态弱图标区分（`status_013_q3_test.go` 与 2× 双主题审图 PASS）。
- [x] **Q4 修复**：停机恢复行重构为 `feedback.NoticeBar` 轻量内联提示条（语义图标 + 明确中文操作按钮），并在 `harness.go` 内核层与 `chat_message_footer.go` 展示层双重抑制等待子智能体回调期间误报停滞（`resume_notice_013_q4_test.go`、`harness_013_q4_test.go` PASS）。
- [x] **Q5 修复**：落地 L2 `internal/ui/molecules/overlay/lightbox/` Satin 同款单层连续状态机灯箱（340ms `SatinOpen` 展开 / 260ms `SatinBack` 回飞 / 220ms `SatinInOut` 缩放回正、1× 单击图片本体或暗幕原位关闭、中途折返、`seenPart` 裁切、双层 Overlay 即刻释焦与同帧显隐零白闪），并薄化 `overlays_lightbox*.go` 全站接通原位 `OriginRect`（`lightbox_test.go` PASS）。
- [x] **Q6 修复**：侧栏 `...` 菜单迁入统一 `PopoverHost`，全站 `Popover`/`Menu`/`CommandMenu`/`Dropdown`/`StatusIsland`/`ModalDialog` 及 `filelink`/`pluginui` 零散弹层全部收口至 `tokens/motion/overlay_motion.go` 单一动效源；解决 `Popover` 入场 `Enter` 在 `panel` 根层生效（享 MyGo `attachedOrigin` 自动对齐锚点与翻边）+ `motionWrap` 独占 `Exit` 完整保活内容零空壳 + 稳态 `Spec.Base` 写入 `s.Origin` + 全站菜单锚点按钮（`SidebarSmallMenuButton` / `IconButton` / `Button` 及侧栏/顶栏/面板入口）禁用按压缩放彻底消除松手回弹顶推菜单右抖（`popover_zero_shift_test.go` 5/5、`motion_primitives_test.go`、`status`、`filelink`、`pluginui` `-race` 全绿 PASS）。
- [x] **架构与代码质量**：`tokens/motion` 统一动效、`atoms/primitive` 五大原子与 `feedback/notice_bar` 全面落地并被按钮/图标钮/胶囊/菜单项/表单控件/计划行/状态行统一复用；每批均完成自动扫描 + 逐文件审查；全量 `make check`（223 双模块包、982 UI 文件、1,719 生产文件 0 压行/超限违规、222 原子包扇出 ≤7/单包 ≤12、Windows 双模块交叉编译）、`make merge-parity`、全部受影响包 `-race`、严格 `TestPerf120FPSBudgetsGate` 4/4（`0.16ms / 0.11ms / 0.93ms / 1.21ms`，`previewDrift=0.0px`）与零干扰后台 `-tags=e2e` 真实 Metal 截帧 + 2× 无头审图（12 帧，并闭环修复外观页 UI 字体框占位符截断）100% PASS。
- [x] **本地交付**：执行 `GOWORK=off make build` 生成最新 `build/darwin-arm64/Plume.app` 并优雅重启本地单实例进程，同步更新本文档与 `docs/requirements/todolist.md`。

### 用户人工验收
- [ ] 维护者在最新启动的桌面端 `Plume.app` 实机体验上述 6 项修复与微交互手感，确认达成预期。
