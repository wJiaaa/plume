# 需求 #011 MyGo 1.0 技术栈收口与兼容边界

创建于 `2026-12-10 09:42`，优先级 **P0**。工程实施（T1 至 T6）、Swarm 独立复核整改（T7）及全量门禁、竞态、严格 120FPS 性能预算与零干扰后台 E2E 交互验证均已完成并通过工程验收（基于 `HEAD=1b669a75` 的当前工作区完整差异，未提交/未推送）；用户人工验收及 T5 拟退役产品决策待维护者确认。

本需求覆盖项目内 MyGo 1.0 的窗口、主题、控件、语言、历史数据及测试契约。核验基线为 `1b669a75`，根模块 Go `1.27.4`、MyGo `v1.0.0-beta.8`，独立 SDK 模块 Go `1.22.0`。T1 至 T7 定义实施范围。下文的字段清单以该基线的生产源码为依据。跨领域重复实现的归属与治理见[需求 #012](012-20261210-0954-cohesive-abstractions-and-maintainability.md)。

## 审查结论

**建议批准窗口生命周期、局部主题、控件输入和语言响应的分批收口。旧库拒开、导入入口下线和历史数据解码退役须由维护者分别决定。** 工程上的“零兼容壳”指内部调用方迁完后删除多余转发。磁盘中的旧记录、当前产品功能和公开协议各有独立的使用者与验收条件。

| 优先级 / 工作项 | 从现有入口追到的证据 | 实施裁决 |
|---|---|---|
| P0 · T5 会话谱系 | `internal/core/session/records.go:349` 在新建分叉时写 `ForkedFrom`。`internal/core/session/store.go:116` 的 `ParentID()` 依次取真父、派生来源、分叉来源。侧栏树 `internal/app/sidebar/sessions/sidebar_session_tree.go:181` 与模型继承 `internal/app/chat/modelmenu/session_model_memory.go:41` 都读它。 | 保留三种语义及优先级。SQL `parent_id` 仍只存真父。分别用普通、真子、spawn、fork 会话验证侧栏归属、模型继承及删除边界。 |
| P0 · T5 旧库与恢复 | `internal/core/session/schema.go:21` 当前版本是 v5，`:149` 对已有旧版本磁盘库升级前热备，`:295` 才创建 `idx_sessions_parent`。删除整段迁移会连新库的父索引一起删除。开库失败在 `internal/app/shell/run.go:66` 直接中止启动。 | 默认保留升级和热备。新建库、已有当前库与迁移后库必须有相同的必要表和索引。退役方案需单独证明旧记录可恢复、失败可重试，以及拒开时主库和伴随文件的实际变化。 |
| P1 · T1 弹出窗 Toast | `internal/app/state/app.go:198` 选择聚焦窗后把提示入队，`internal/app/desktop/windows/windows_session_sync.go:270` 在关窗前转移队列。若把队列直接改成 `Post`，投递后、执行前关窗会使待转交条目失去所有者。 | 明确待展示项由哪一窗持有，成功展示或关窗转交只消费一次。主窗和两类弹出窗都要回归“投递后、下一帧前关闭”。 |
| P1 · T1 / T3 窗口上下文 | `internal/ui/engines/richinput/view.go` 在卸载时把挂载期捕获的 `c` 交给 `internal/ui/engines/richinput/ghost.go:159` 的 `detachView`，后者通过该窗口 `Post` 清理 IME。锁定依赖的 `ui/engine.go` 中 `Current()` 需要活动窗口作用域。 | 按生命周期决定上下文的来源。先沿调用链标记构建、事件、卸载、跨窗和后台回投。只消除同一活动窗口内可证明多余的透传。需要回投的对象保留显式上下文或窄回调。 |
| P1 · T2 主题 | `internal/ui/tokens/theme/bind.go:105` 的 `ThemedBox` 同时设置原生主题和 Plume 局部作用域。`:116` 的读取器区分局部和窗口，`internal/ui/tokens/theme/animate.go:269` 才负责将原生窗口主题随变化同步。`internal/app/panel/git/panel_git_diff_item.go:251` 仍读取独立的 `CodeBg`。 | 原生令牌、Plume 扩展色和延迟构建的行都要得到同一预览色板。保留当前局部作用域直至替代机制通过双层预览测试。纯色映射只接受 T2 映射表中的 13 个候选及等价 Reader，其余逐项保留语义。 |
| P1 · T3 控件字段 | `internal/ui/molecules/table/regression_p2_test.go:12` 用动态行数验证重排后点击目标。`internal/ui/molecules/diffstream/regression_p2_test.go:9` 验证分屏切换，`internal/ui/molecules/form/controls_test.go:125` 验证展开箭头中间帧，`internal/ui/engines/nativeui/nativeui_test.go:26` 验证交互状态改变。这些测试要求控件在挂载后继续响应输入变化。 | 生产引用、测试契约、真正未用三者分别登记。动态行数、展开、分屏和可交互性改为单一可观察输入，保留原断言。静态字段可按其原有默认值适配到同一个入口。 |
| P1 · T4 原生组件与语言 | 框架 `ui/collapsible.go` 的 `CollapsibleBase` 提供 Trigger 和 Panel。Plume `internal/ui/atoms/display/collapse.go:97` 还返回动画高度，`internal/app/shell/collapse_alignment_test.go:108` 验证退出中的布局与输入。词条原串、拼接文案、事件时刻读值也有不同的订阅时机。 | 保留折叠高度、快速反转、减弱动效、键盘焦点及转录区滚动锚点。Select、Tabs、Collapse 各自验证原生 Base 等价后迁移。按读取时机分别替换五类冻结写法，禁止按照变量名或布尔键全仓替换。 |
| P1 · T6 / T7 验收 | `internal/app/shell/regression_locale_rebuild_test.go:19` 的入口为 `TestRegressionLocaleSwitchKeepsWindowView`。筛选 `-run TestLocale` 会漏跑该项。`scripts/e2e/bg_driver.py:402` 的 `smoke` 只读取首帧和可访问节点，未操作 Toast、灯箱或语言。 | 定向命令使用真实测试名，记录命中用例与场景断言。增加明确的后台交互步骤。多用例正则用未转义的竖线，逐包确认实际命中。每个拟合并单元按 `AGENTS.md` 第 5 节跑门禁，L3 包括 `make merge-parity`。 |
| P2 · 全阶段度量 | `scripts/ci/lib/audit_mygo10_leftovers.py` 只扫 `internal/ui`、`internal/app` 生产 Go 文件。它输出 10 项指标，无双轨结构体、Context、语言冻结或存储字段统计，发现命中也返回成功。 | 将其用作候选清单的线索。每批记录基线提交、扫描范围、分母、核实的调用点和处置理由。需要阻断的规则配正反例及非零失败状态。 |

## 分批实施与验收 TODO

每行可单独评审、合并和回退。涉及同一控件的定义、所有调用方及原有测试在同一批迁移。主题作用域先于颜色替换；控件可观察输入先于移除语言重建外壳。历史数据决策与四批 UI 工作可独立推进。

| ID / 来源 | 代码落点与可交付范围 | 工程验收证据 |
|---|---|---|
| [x] T1 · 窗口与渲染 | 主窗、独立会话窗、面板窗分别托管滚动和灯箱的 Context 表项，根卸载时释放。修正 Markdown 外部 Block、HTML、Math 回调的失效键、代码块/表格/图像/列表及交付卡 Diff 换肤刷新。核实 `Win.Update` 的唤醒目标、Toast 投递和其余空壳的真实调用。 | 子树卸载后同一窗口的滚动归属仍有效，关闭一窗只回收该窗。Toast 覆盖挂载前入队、同 ID 更新、失焦、关窗时回投主窗和关闭后到达的回调，每条按原路由只展示一次（另已修复并复验 `toastOwners.popouts` 清理与 5 处范围外单点收口）。流式 Markdown、主题、灯箱减弱动效先红后绿全绿。 |
| [x] T2 · 主题 | `tokens/theme` 将窗口绑定、局部预览、字体同步分别建模。优先迁移可等价映射的原生纯色，保留皮肤色、混合色和 Draw 路径。逐个审查 `reduced bool` 的所有者，区分挂载后应热响应的视图与纯绘制的单帧值。 | 6 作用域 × 9 时刻逐像素采样实证：12 项非 Accent 纯展示静态色 `maxDiff==0`（迁移 13 文件 27 处）；`Accent`（失焦灰化 `maxDiff=133`）与含 `LiveHover` 过渡有证据保留；修复纯切换 `UIFont` 字体不同步缺陷；全仓 179 处 `reduced bool` 审查修复全部 15 处 C 类静态冻结。 |
| [x] T3 · 控件与 Context | 以 `action.ButtonSpec` 和 `overlay.CommandMenuSpec` 的同义静态/动态字段作首批，再按 T3 字段表审查 atoms、form、overlay、table、diffstream、engines 和 `state/kit`。按类型与控件身份处理 `nil`、空串、`false`、行号 `0`、无选中及动态优先级。跨窗、后台、卸载保留明确的所有者。 | AST 全仓扫描确认全部 43/43 结构体彻底消除双轨（`43 → 0`）；`TestP2TableRowReorderAndDeleteClickUsesLiveIndex`、`TestP2ToolbarSplitFuncSyncsSegmentedSelection`、`TestSelectDropdownChevronRotationAndOpenFunc`、原生 UI 交互、Tooltip 空串抑制、IME 卸载重开（双代次 `viewGen`）与文件解析等待者生命周期全部 PASS。 |
| [x] T4 · 局部响应 | 主对话、侧栏菜单/项目弹窗、右栏各面板、设置各子页、内置插件与独立窗均登记挂载时读语言的点。原词条直显、带参数/拼接的绑定、事件即时读词表分别处理。`DynamicOn` 用在内容身份变化，`Show` 用在条件分支，属性变化就地订阅。 | 清零 28 处 `langInBody` 源头与结构债 `SD-1`（`ext_hub_server_dialog` 硬编码中文），封装 `kit.EditorView`/`kit.DiffView` 防全窗重建，修复删除确认框切语言重建与首焦 Tooltip 吞 Esc；四行矩阵 13 场景中→英→中往返均保持 `rootBuilds==1`、可见词条双向更新、焦点与状态保留且零信号诊断异常。 |
| [x] T5 · 业务契约 | 清点主窗格回退与真实分屏入口，逐个确认 `IsLegacyPrimaryPane` 替代后的焦点和锚点。数据库、偏好、附件、Electron 导入、历史推理键及画廊谱系执行下表的独立决策。 | 四类会话谱系、8 表 5 索引（含 `idx_sessions_parent`）新建/已有 v5/v1–v4 迁移一致性、版本 0 四边界、`ErrSchemaTooNew`、未 checkpoint WAL 探测、Electron 只读零明文与 `ParentImageID` 回归全部 PASS；完整盘点 `IsLegacyPrimaryPane` 27 处并单列 4 项待维护者决策。 |
| [x] T6 · 测试纪律 | `newHarness` 在 tester 销毁前采集 `Untracked`、`OwnedWrites`、`StaticEffects`，记录归属、真实触发路径和处理结果。分清等待状态、测试时钟推进和性能采样，再替换固定等待。 | 零白名单默认审计揭露并根治全仓 5 组真实生产信号违规；临时反例 3/3 捕获失败后移除，实跑 `make test-shell` 426 用例（424 PASS / 2 显式快照开关 SKIP / 0 FAIL）；全仓 52 处测试 `time.Sleep` 改造 48 处仅留 4 处 C 类。 |
| [x] T7 · 交付 | 独立复核 T1 至 T6。将每项归为完成、有证据保留、待产品决定，缺陷列复现与修复位置。合入时复核 CI、文档及调用方。 | 由 `reviewer-t1-t2-t3`、`reviewer-e13`、`reviewer-t7-final` 独立复核全项 PASS（含两轮 REOPEN 整改复验）；最终版本通过 `make check`、`make merge-parity`、`make race-changed`、`shell` 多窗竞态、严格 `TestPerf120FPSBudgetsGate`（4/4）与两次独立实跑隔离后台 `-tags=e2e`（4 场景 12 帧 Metal PNG 零残留）。 |

### T1 窗口、渲染与可删除接口

| 正式入口 | 实施步骤 | 必须观察到的结果 |
|---|---|---|
| 主窗 `shell/view.go`，独立窗 `desktop/windows/windows_session.go`、`windows_panel.go`（均在 `internal/app` 下） | 在窗口根作用域登记并注销 `scrollClaimsByCtx`、`lightboxOwnedByCtx` 的所属条目。子树的取值函数只查找或创建。不在列表行、`Show` 分支里注册窗口级清理。 | 同时开两窗，在 A 展开再收起滚动子树，A 原有归属仍有效；关闭 A 后仅 A 的条目释放，B 的灯箱和滚动仍能使用。重开 A 得到新窗口自己的状态。 |
| `state.App.PushToast`、副窗下一帧消费和 `drainPopoutToasts` | 保留一处可枚举的待投递状态。在 UI 线程确认目标窗口仍挂载后消费，关窗先接管未消费项，过期回调检查窗口生命周期。逐个核实空 `Win.Update` 原本唤醒的工作。 | 分别验证挂载前投递、已挂载时投递、同 ID 连续更新、无副窗聚焦、投递后立即关窗。记录两窗可见条数、内容、已有计数及回调。每条最终归属明确。 |
| `internal/ui/engines/markdown/view_blocks.go`、`code.go`、`image.go`、`table.go`、`view_lists.go` 和交付卡 `delivery_popover.go` | Block Hook 用行版本 `r.ver` 区分内容失效；HTML/Math 使用 `r.text`。先检查外部 Hook 读取的额外依赖，保留它们的刷新语义。跟随主题的颜色挂到既有节点，交付卡刷新已挂载的 Diff 状态。 | 同一块连续追加、Hook 返回未处理、表格链接变化、中文/英文、图库更新和明暗翻转分别取样。断言文本与像素更新，未改块的选择、展开、滚动锚点仍在。灯箱已经打开时切减弱动效，下一次动作走瞬切路径。 |
| 历史转发与空桩 | 在 `layout`、`state/anim`、`state/kit`、`panel/frame`、`sidebar/extensions`、`core/session` 逐项查读写者，含结构体字段赋值、可选 `Host`、接口断言、构建标签和测试。先迁完真实调用方，再处理原入口。 | `ProtectInnerScroll` 核对所有嵌套编辑器入口和 `GuardNestedEditorScroll`。`BuildPageToolbar`、`BuildRailPageToolbar`、`OnInstallLocalPlugin`、`buildPanelAddMenu` 查接线与快捷键；`KeptContextRecord` 与 `KeptContextRecordForRecords` 分开查。每项分别记录删、替换或保留的证据。 |

其余候选按职责登记：侧栏 `*Rects`、`fallbackRects`、`WorkspaceFileRefCache` 和模型选择器的 `Notify` 查生产读写及测试镜像；`BuildTranscriptEdgeFade`、`buildSelectionQuotePopoverFor` 查引用区入口；颜色转换转发、`renderCtx.p`、`pluginsurface.Palette`、`annotate.BuildToolbar`、`PopoverSpec.NoExit` 查调用和零值行为。模态焦点恢复、离场期间复开、Toast 内点击须保留回归。涉及 `DialogReopenGen`、`MountModalGuardLayer` 的改动先与现行工程规范对齐。

### T2 色板映射与采样

| Plume 字段 | 可替换的 `s.Palette` 字段（按列内次序一一对应） |
|---|---|
| `Ink`、`InkMuted`、`Shell`、`Card` | `Text`、`TextMuted`、`Background`、`Surface` |
| `CardHover`、`Elevated`、`Line`、`LineFloat` | `SurfaceHover`、`SurfacePressed`、`Border`、`BorderStrong` |
| `Accent`、`OnAccent`、`Danger`、`Warning`、`Ok` | `Accent`、`AccentText`、`Danger`、`Warning`、`Success` |

仅转换从同一作用域读取的单一颜色。`InkFaint`、`CodeBg`、`Sidebar` 等扩展色、带透明度或混色、预览自定义 Reader 仍按原契约取值。固定输入为主窗浅色、局部深色、第二张使用不同强调色的预览；分别在首帧、过渡中、折返、结束、失焦与减弱动效时比较同一控件的同一像素和根构建次数。对声明等价的映射要求逐通道 `maxDiff == 0`。有差异时记录字段、作用域和首个失败帧，保留该字段的现有实现；通过的映射可单独交付。折叠、入场、滚动和 Draw 各自在拥有动画时钟的层响应减弱动效，纯绘制接收当帧快照。

### T3 控件字段、零值与生命周期

字段表列出基线源码中同时支持值与回调或 Reader 的候选。每行以实际声明为准。选定唯一输入前，记录两者同时给值时的原优先级、只给一侧时的默认值，以及热更新后预期改变的属性。按控件类型连同所有调用点逐批交付；同批检查静态调用、信号、回调、未传、显式空串、零和 `false`。每个合并字段都要有至少一条从控件入口触发的边界断言。

| 源码定义 | 应核对的字段组合（同组以 `/` 分隔） |
|---|---|
| [modelpicker.Spec](../../../internal/app/state/kit/modelpicker/modelpicker.go) | `Label/LabelFunc`、`SelectedID/SelectedFunc`、`Options/OptionsFunc`、`FollowDefaultLabel/FollowDefaultLabelFunc`、`FollowDefaultHint/FollowDefaultHintFunc` |
| [modelpicker.TriggerSpec](../../../internal/app/state/kit/modelpicker/modelpicker.go) | `Label/LabelFunc`、`SelectedID/SelectedFunc`、`Options/OptionsFunc`、`FollowDefaultLabel/FollowDefaultLabelFunc`、`Disabled/DisabledFunc` |
| [action.ButtonSpec](../../../internal/ui/atoms/action/button.go) | `Label/LabelFunc`、`Tooltip/TooltipFunc`、`Disabled/DisabledFunc` |
| [action.ChipSpec](../../../internal/ui/atoms/action/chip.go) | `Selected/SelectedFunc` |
| [action.CopySpec](../../../internal/ui/atoms/action/copy_button.go) | `Text/TextFunc` |
| [action.CopyPillSpec](../../../internal/ui/atoms/action/copy_button.go) | `Label/LabelFunc`、`Tooltip/TooltipFunc`、`CopyText/CopyTextFunc`、`CopiedText/CopiedTextFunc`、`Text/TextFunc` |
| [action.IconSpec](../../../internal/ui/atoms/action/icon_button.go) | `Label/LabelFunc`、`Tooltip/TooltipFunc`、`Active/ActiveFunc`、`Badge/BadgeFunc`、`Disabled/DisabledFunc`、`Expanded/ExpandedFunc` |
| [display.AvatarPileOptions](../../../internal/ui/atoms/display/avatar_pile.go) | `Expanded/ExpandedFunc` |
| [display.BadgeSpec](../../../internal/ui/atoms/display/badge.go) | `Text/TextFunc` |
| [display.DividerRowSpec](../../../internal/ui/atoms/display/divider_row.go) | `Text/TextFunc` |
| [feedback.EmptySpec](../../../internal/ui/atoms/feedback/empty.go) | `Title/TitleFunc`、`Subtitle/SubtitleFunc` |
| [feedback.BannerSpec](../../../internal/ui/atoms/feedback/status.go) | `Title/TitleFunc`、`Detail/DetailFunc` |
| [layout.NativeScrollOptions](../../../internal/ui/atoms/layout/native_scroll.go) | `EdgeFadeColor/EdgeFadeColorFunc` |
| [layout.OverlayScrollbarSpec](../../../internal/ui/atoms/layout/scroll_thumb.go) | `ViewHeight/ViewHeightFunc`、`Overscroll/OverscrollFunc`、`HostHovered/HostHoveredFunc`、`EdgeHovered/EdgeHoveredFunc` |
| [mascot.Options](../../../internal/ui/atoms/mascot/mascot.go) | `Label/LabelFn` |
| [annotate.CanvasOptions](../../../internal/ui/engines/annotate/canvas.go) | `Viewport/ViewportFunc` |
| [annotate.ToolbarConfig](../../../internal/ui/engines/annotate/toolbar.go) | `BubbleSide/BubbleSideFunc`、`ViewportW/ViewportWFunc`、`BarLeft/BarLeftFunc`、`ConfirmDisabled/ConfirmDisabledFunc`、`Grabbing/GrabbingFunc` |
| [liquidglass.SlideSpec](../../../internal/ui/engines/backdrop/liquidglass/slide_view.go) | `Label/LabelReader`、`PendingLabel/PendingLabelReader`、`MaxWidth/MaxWidthReader`、`Reduced/ReducedReader` |
| [liquidglass.EffectHostSpec](../../../internal/ui/engines/backdrop/liquidglass/wave_host.go) | `Palette/PaletteReader`、`Gather/GatherFunc`、`Reduced/ReducedReader` |
| [markdown.Options](../../../internal/ui/engines/markdown/view.go) | `Theme/ThemeFunc` |
| [nativeui.RenderOptions](../../../internal/ui/engines/nativeui/types.go) | `Interactive/InteractiveFunc` |
| [richinput.Options](../../../internal/ui/engines/richinput/view.go) | `Label/LabelFunc`、`Placeholder/PlaceholderFunc`、`MaxHeight/MaxHeightFunc`、`GhostHint/GhostHintFunc` |
| [agentplan.Options](../../../internal/ui/molecules/agentplan/plan_types.go) | `Labels/LabelsFunc` |
| [status.Options](../../../internal/ui/molecules/agentplan/status/status_types.go) | `Labels/LabelsFunc` |
| [diffstream.ToolbarSpec](../../../internal/ui/molecules/diffstream/diffstream.go) | `Split/SplitFunc` |
| [form.DateRangeSpec](../../../internal/ui/molecules/form/date_range.go) | `ErrorText/ErrorFunc` |
| [form.FieldSpec](../../../internal/ui/molecules/form/field.go) | `Error/ErrorFunc` |
| [form.SearchBoxSpec](../../../internal/ui/molecules/form/search.go) | `ClearLabel/ClearLabelFunc` |
| [form.PopoverSearchSpec](../../../internal/ui/molecules/form/search.go) | `Placeholder/PlaceholderFunc`、`ClearLabel/ClearLabelFunc` |
| [form.SegmentedOption](../../../internal/ui/molecules/form/segmented.go) | `Label/LabelFunc`、`Tooltip/TooltipFunc` |
| [form.SelectSpec](../../../internal/ui/molecules/form/select.go) | `Value/ValueFunc`、`Open/OpenFunc` |
| [form.TextFieldSpec](../../../internal/ui/molecules/form/textfield.go) | `Label/LabelFunc`、`Placeholder/PlaceholderFunc`、`ClearLabel/ClearLabelFunc` |
| [overlay.CommandMenuItem](../../../internal/ui/molecules/overlay/command_menu.go) | `IconColor/IconColorFunc` |
| [overlay.CommandMenuSpec](../../../internal/ui/molecules/overlay/command_menu.go) | `Label/LabelFunc`、`Query/QueryFn`、`EmptyText/EmptyTextFn`、`Items/ItemsFn`、`Active/ActiveFunc/ActiveFn` |
| [overlay.ModalDialogSpec](../../../internal/ui/molecules/overlay/dialog.go) | `Label/LabelFunc`、`BlockClose/BlockCloseFunc`、`BlockEscape/BlockEscapeFunc` |
| [overlay.ConfirmDialogSpec](../../../internal/ui/molecules/overlay/dialog.go) | `BlockClose/BlockCloseFunc`、`CancelLabel/CancelLabelFunc` |
| [overlay.DropdownRowState](../../../internal/ui/molecules/overlay/dropdown.go) | `Active/ActiveFunc` |
| [overlay.DropdownSpec](../../../internal/ui/molecules/overlay/dropdown.go) | `AnchorRect/AnchorRectFn`、`Items/ItemsFunc` |
| [overlay.MenuItemSpec](../../../internal/ui/molecules/overlay/menu.go) | `Selected/SelectedFunc`、`Active/ActiveFunc` |
| [overlay.MenuItemShellSpec](../../../internal/ui/molecules/overlay/menu_shell.go) | `Label/LabelFunc`、`Selected/SelectedFunc`、`Active/ActiveFunc` |
| [overlay.PopoverSpec](../../../internal/ui/molecules/overlay/popover.go) | `AnchorRect/AnchorRectFn`、`Label/LabelFunc` |
| [table.EnvironmentSplitRowSpec](../../../internal/ui/molecules/table/env_split_row.go) | `Open/OpenFunc` |
| [table.TableSpec](../../../internal/ui/molecules/table/table.go) | `RowCount/RowCountFunc` |

同一字段名在不同控件可能具有不同职责。以下几个决定约束字段迁移和下游验收。

- **数据与选择。** `CommandMenuSpec` 现有活动索引按 `ActiveFn`、`ActiveFunc`、静态 `Active` 的顺序取值，首行 `0` 是有效选择。`TableSpec` 用例须在重排、删行之后点击，核实命中当前行。`SelectSpec` 的展开箭头、`ToolbarSpec` 的分屏选择、`RenderOptions` 的交互性都要在原节点响应变化。
- **静态文案及别名。** 对 `ToastCardSpec` 的 `Title`、`Detail`、`CloseLabel` 先界定投递时快照与持续挂载文案。检查 `Switch`、`SwitchDisabled`、菜单分区标题/空态、`BuildCanvasWithOptions` 占位文案、对话框及菜单按钮各级标题是否允许挂载后更新。`kit.PopoverMenuItemSpec` 是 `overlay.MenuItemSpec` 的别名，迁移一次定义并验证两处调用入口。
- **滚动与模态。** `EdgeFadeColor` 系列和 `ConfirmDisabled` 系列在确认来源和使用者后裁决。`AnchorRect` 要能更新锚点，`BlockClose`、`BlockEscape` 要校验键盘关闭和点击暗幕，折叠控件须保留高度 Reader、离场时阻断输入、动画反转及焦点恢复。
- **Context。** 同一窗口的同步构建可移除冗余透传。跨窗服务、异步任务、定时器、清理函数和无头场景显式核实传入窗口及有效期。富文本 IME 组合中收起子树、关窗、同状态重开，用例验证不会 panic、迟到的回调不会清掉新一代输入。文件解析等待者归属正确窗口，窗口销毁能移除等待者。

### T4 页面与交互矩阵

先区分五种读取位置：直接冻结词条、冻结语言码再构造词表、冻结局部词表读取器、间接快照辅助、挂载体或结构键中同步读取语言。逐个追到消费属性。静态直显词条按框架原位更新能力验证；拼接、格式化、数量和错误提示改为可观察输入；点击等一次性事件取事件发生时的语言。保留真正代表结构身份的键。

| 入口与准备 | 操作 | 验收观察 |
|---|---|---|
| 主聊天、已有草稿、长转录区、审批卡 | 输入中文并保留光标，再执行中文→英文→中文；展开一条历史项 | 根构建计数不变，输入、光标、选中项和滚动锚点保留，按钮及可见说明往返更新。 |
| 侧栏项目菜单、会话删除确认、设置各分页及其二级弹窗 | 保持菜单打开、保留搜索词或当前选项切语言，然后按 Escape | 在每个实际挂载层至少断言一个可见词条；菜单、焦点与原选择正确，Escape 只关闭当前应消费的一层。 |
| 右侧开始页及文件、Git、计划、预览、终端、皮肤面板 | 分别打开有内容、空状态和含动态数量的代表场景，再切语言和主题 | 数据、当前对象、选中文件或终端状态不变；名称、空态和带数量的文案原位更新。 |
| 内置功能页及独立会话窗、面板窗 | 在副窗打开一处带状态的控件，切语言，主副窗交换焦点 | 各窗口独立记录根计数和可见词条，点击作用在原目标。按已影响的所有入口补齐矩阵，记录未覆盖状态。 |

### T5 数据与产品决定

| 数据 / 入口 | 本方案建议 | 若维护者决定退役，须先交付的证据 |
|---|---|---|
| `sessions.db` 与备份 | 保留 v1 至 v4 的现有升级路径、v5 正常打开和未来版本拒开。版本为 0 时分别处理全新空库、有业务表、其他非空文件。不以缺少 `sessions` 表推定文件可覆盖。 | 用脱敏副本验证备份、导出、恢复、重复执行和回退，覆盖 WAL 中已提交未 checkpoint 的记录。检查记录、草稿、队列、费用、媒体引用、父索引和版本号。确认原件完整后提供双语路径与恢复步骤，单纯移走数据库只会得到新空库。 |
| 旧 Electron 提供商导入 | 保留设置入口、只读扫描、重新加密导入及错误反馈。范围包括 `internal/app/settings/providers` 与 `internal/core/providers/legacy_import*`。 | 确认用户能否继续迁移配置与凭据、替代入口及告知方式，验证无明文落盘和失败后的原数据。 |
| 历史内容与偏好 | 对 `encrypted`、思考草稿 `Text`、已发送附件、`ParentImageID`、`codetheme.MapLegacy`、历史 `AvatarShape` 分别做读者/写者/持久化样本盘点。保留当前会话谱系与可读历史。 | 用旧数据在当前 schema 下做解码、展示、保存、重开往返。记录具体字段映射或一次性转换和恢复方式；用户分别决定可接受的显示变化或格式下线。 |
| 对外协议 | 保留供应商参数协商、插件 v2 版本协商、`.xls` 文件读取及浏览器 Cookie 格式解析。 | 协议变更另行按其正式版本与消费者验收。 |

**旧库拒开的实测边界。** 本轮用隔离测试构造 v3 库，写入已提交、未 checkpoint 的 WAL 后模拟进程退出。锁定的 MyGo SQLite 驱动以当前 `OpenOptions{}` 打开，仅读 `PRAGMA user_version` 后关闭，读到版本 3。主库从 4096 字节变为 12288 字节，主库哈希改变，WAL 和 SHM 被回收。这是磁盘状态变化的证据；样本未证明记录丢失。若选择拒开，应使用现有库只读探测，在带 WAL、SHM 或 rollback journal、锁竞争和未知非空库的样本上核对承诺。若不能保证所有文件逐字节不变，恢复指引须准确说明保护范围与一致性备份方式。未来版本继续使用 `ErrSchemaTooNew`，如新增拒绝过旧/无版本库，应分别用错误类别、版本、路径和双语恢复提示验证。

### T6 与 T7 的验证顺序

1. 在改动前对同一输入留行为基线。把 `newHarness` 的三类报告与现有筛选逐条比对，标注实际触发的源码。用临时反例证明测试会报告违规，移除反例后再跑 `make test-shell`。等待异步状态用有界条件或完成信号，动画中间帧用测试时钟，真实性能采样保留墙钟。
2. 给每个定向用例记下包、完整测试名、输入和断言。关键已有入口包括 `TestP2TableRowReorderAndDeleteClickUsesLiveIndex`、`TestP2ToolbarSplitFuncSyncsSegmentedSelection`、`TestSelectDropdownChevronRotationAndOpenFunc`、`TestRegressionLocaleSwitchKeepsWindowView`。正式缺陷须在旧版触发同一断言失败，等价重构须在新旧版产生相同输出。
3. 对窗口、像素、动效或滚动改动，在隔离的 `PLUME_MYGO_HOME` 下隐藏启动 `-tags=e2e` 构建，按窗口 ID 操作并抓真实帧。实际执行弹出窗 Toast、灯箱、双向切语言、关闭重开和数据读回。记录操作前后可见文本、根构建次数或相应测试观测、截图来源。关闭测试进程和测试窗口。
4. 在同一集成版本运行相关竞态与 `PLUME_PERF_STRICT=1 GOWORK=off go test -trimpath=false -count=1 -run '^TestPerf120FPSBudgetsGate$' ./internal/app/shell`，再按下述门禁验收。记录实际命中的场景及预算结果。失败时回退最小的接口/组件批次并复跑原入口，其他已验证项按各自证据结算。

## 验证命令、基线与交付状态

- 批量变更先生成只读候选并核实类型、默认值、回调作用域和平台/构建标签。在一个组件及所有调用方跑通行为回归后再扩大。编译报错仅用于定位。无生产引用的判断须检查测试、可选 Host、接口断言、构建标签以及文档的外部入口。
- 单组件按 L1。改 `core`、`infra`、`app/state`、`ui/tokens` 或跨域共享接口按 L2 执行 `make check-fast`、`make test`、`make race-changed`。改 `pkg`、`internal/plugin` 或 `scripts/ci` 时补 `make check-sdk`。每次合并/推送前按 L3 执行 `make check` 和 `make merge-parity`。并发修复的目标包另跑 `GOWORK=off go test -trimpath=false -race -count=3` 加实际包路径。
- 本轮重跑 `python3 scripts/ci/lib/audit_mygo10_leftovers.py .`，覆盖 979 个生产文件。`ui_Dynamic=3`、`ui_DynamicOn=524`、`s_Palette=22`、`theme_reactive_helpers=3209`；这四项是文本出现次数。构建 AST 清单时另报声明数、独立文件数和实际需改的调用点数。
- 本轮定向基线通过：`GOWORK=off go test -trimpath=false -count=1 -run '^(TestSchemaVersionGuardRejectsFutureDBWithoutModifying|TestSchemaV3ToV4MigrationBackupAndBackfill|TestUpgradeFromSchemaV2CreatesVacuumIntoBackupAndWALCheckpoint|TestSummaryOrthogonalSemantics)$' ./internal/core/session`。整窗语言实际入口是 `GOWORK=off go test -trimpath=false -count=1 -run '^TestRegressionLocaleSwitchKeepsWindowView$' ./internal/app/shell`，已在本轮组合运行中命中。只读审查还确认旧 `encrypted` 与图库 `ParentImageID` 的兼容基线通过。表格、Diff、Select、Native UI、外观预览另有五项当前行为基线通过。
- [x] **文档核对** T1 至 T7 已列出源码落点、行为边界和验收依据。
- [x] **工程验收** 基线 `1b669a75` 上 T1 至 T7 全部实现、整改复测与独立复核 PASS（详见下文最终台账；`audit_mygo10_leftovers.py .` 扫描 981 生产文件：`ui_Dynamic: 3 → 1`、`s_Palette: 22 → 49`、`theme_reactive_helpers: 3209 → 3181`、`on_shortcut_escape=0`、`draw_rects_write=0`、`win_invalidate=0`、`static_p_Reduced=0`；全仓双轨结构体 `43 → 0`）。
- [ ] **人工验收** 由维护者确认 T5 待决定产品事项和真机体验后，在需求索引记录验收人与对应提交。

## 可追溯实施 TODO 与批次台账（基线 `1b669a75`）

> 统一协作约束：工作区 `HEAD=1b669a75` 上已有未提交的 `chat_reply_blocks.go` / `chat_reply_chunks.go` 及其两份回归测试（已由 `reviewer-t7-final` 核验完整无损且全绿）；共享文件（`scripts/ci/lib/check_imports.py`、`docs/requirements/**`）由 `coordinator` 单点集成。所有 Go 命令显式设置 `GOWORK=off`，`go test` 显式携带 `-trimpath=false`。

| 任务 ID | 需求来源 | 负责人（Swarm） | 独立复核员 | 独占写入范围 | 实际消费者 | 验收用例与结论 | 状态 |
|---|---|---|---|---|---|---|---|
| T1 | `#011` T1 窗口、渲染与可删除接口 | `t1-window-render` + `t4-locale-matrix`（5 处单点收口） | `reviewer-t1-t2-t3` + `reviewer-e13` | `shell/view.go`、`desktop/windows/windows_{session,session_sync,panel}.go`、`state/app.go`、`state/anim/image_flight.go`、`atoms/layout/native_scroll*.go`、`engines/markdown/*`、`transcript/cards/delivery_popover.go`、死桩与 5 处单点收口 | 主窗、独立会话窗、面板窗、Markdown 渲染、交付卡 Diff、嵌套滚动入口、扩展/面板工具栏与会话上下文 | `t1_window_scroll_claim_test.go`、`t1_lightbox_scope_test.go`、`t1_toast_ownership_test.go`、`t1_toast_owner_gc_test.go`（REOPEN 修复 popouts 泄漏后转 PASS）、`t1_render_refresh_test.go`、`t1_delivery_diff_theme_test.go`、`t1_window_render_test.go`、`t1_remaining_cleanup_test.go`、`t1_popout_panel_notify_test.go` 全绿 | `[x] PASS` |
| T2 | `#011` T2 主题语义、13 色采样与 `reduced` 审查 | `t2-theme-semantics` | `reviewer-t1-t2-t3` | `internal/ui/tokens/theme/**`、13 色 `maxDiff==0` 迁移文件、15 处 C 类 `reduced bool` 修复文件及 `t2_*_test.go` | 主窗、失焦副窗、明暗相反及异强调色 `ThemedBox` 嵌套预览、纯绘制与动画时钟层 | `t2_scope_modeling_test.go`、`t2_palette_parity_test.go`（6 作用域 × 9 时刻：12 非 Accent 静态 `maxDiff==0` 迁 27 处；`Accent` `maxDiff=133` 与 `LiveHover` 有证据保留）、`t2_reduced_hot_toggle_test.go`、`t2_theme_parity_test.go` 全绿 | `[x] PASS` |
| T3 | `#011` T3 控件字段（43 结构体）、零值与 Context | `t3-controls-ui`（41 UI 结构体） + `e3-viewport-picker`（2 `modelpicker` 结构体） + `coordinator`（`IconSpec.Tooltip` 空串抑制回归修复） | `reviewer-t1-t2-t3` + `reviewer-t7-final` | `internal/ui/{atoms,molecules,engines}/**`、`internal/app/state/kit/modelpicker/**` 及全仓调用方与 `t3_*_test.go` | 全仓 43 个原双轨控件结构体及生产/测试调用方、富文本 IME、文件解析等待者 | AST 复核 `43 → 0`；全部 15 个 `t3_*_test.go`、`TestT3IconSpecTooltipEmptySuppressesFallbackToLabel`、`TestP2TableRowReorderAndDeleteClickUsesLiveIndex`、`TestP2ToolbarSplitFuncSyncsSegmentedSelection`、`TestSelectDropdownChevronRotationAndOpenFunc`、`TestT3RichInputIMECollapseCloseReopenAndLateDetachSafety`、`TestT3WorkspaceWaiterWindowOwnershipAndCleanupOnDestroy` 与 17 包 `-race` 全绿 | `[x] PASS` |
| T4 | `#011` T4 局部响应与语言矩阵 | `t4-locale-matrix` | `reviewer-e13`（SD-1 & `kit.EditorView`/`DiffView`） + `reviewer-t7-final` | L2 最小扩展（`toast_card`/`switch`/`menu`/`dialog`）、`state/kit` 响应式控件与 `EditorView`/`DiffView`、28 处 `langInBody` 调用方、`ext_hub_server_dialog`（SD-1）、`sidebar_session_dialogs` 与 `t4_*_test.go` | 主窗、独立会话窗、面板窗、右侧 7 面板、设置各分页及内置扩展/协作页 | `TestT4Matrix1..4`（4 矩阵 13 场景中→英→中均 `rootBuilds==1` + 真实可见词条双向更新 + 状态/焦点/Esc 保留 + 0 信号诊断）、`TestRegressionLocaleSwitchKeepsWindowView`（9/9）、`TestT4SD1ServerEditorDialogLocaleRoundTrip`、`TestEditorAndDiffViewPreserveRootAcrossLocaleSwitch` 全绿 | `[x] PASS` |
| T5 | `#011` T5 数据与产品边界 | `t5-data-audit` | `reviewer-t1-t2-t3` | `t5_data_contracts_test.go`、`t5_schema_boundaries_test.go`、`t5_legacy_import_contract_test.go`、`t5_gallery_lineage_contract_test.go` 及 `IsLegacyPrimaryPane` 盘点 | `core/session`、Electron 导入、附件/草稿/画廊/代码主题/头像映射、主/分屏窗格与对外协议 | 4 类会话谱系、8 表 5 索引、v1–v5 升级、版本 0 四边界、`ErrSchemaTooNew`、未 checkpoint WAL 探测、Electron 只读零明文与 `ParentImageID` 全绿；`IsLegacyPrimaryPane` 27 处分 3 批盘点；4 项退役决策单列待维护者拍板 | `[x] PASS` |
| T6 | `#011` T6 测试纪律、零白名单审计与后台 E2E | `t6-test-discipline` + `coordinator`（`chat/composer` 构建期 `c.Post` 延后） | `reviewer-t7-final` | `shell/main_test.go`、`perf_120fps_bench_test.go`、`perf_sidebar_clip_regression_test.go`、5 组信号违规修复、`desktop/windows/windows.go`（`PLUME_E2E_HIDDEN=1`）、全仓 48 处测试 `time.Sleep` 改造、`scripts/e2e/{bg_driver,t6_verify}.py` | `internal/app/shell` 全部 426 用例、26 个受影响非 shell 包、零干扰隔离后台 E2E | 临时反例精确捕获 `Untracked`/`OwnedWrites`/`StaticEffects`（3/3 失败）后移除；`make test-shell` **426 用例（424 PASS / 2 显式快照写入开关 SKIP / 0 FAIL）**；全仓 `time.Sleep` 52→4 处 C 类；隔离后台 `-tags=e2e` 4 场景 12 帧 Metal PNG 两次独立实跑 PASS 零残留 | `[x] PASS` |
| T7 | `#011` T7 终验独立复核与全量门禁 | `coordinator`（门禁集成与文档收口） | `reviewer-t1-t2-t3` + `reviewer-e13` + `reviewer-t7-final` | 终验门禁命令、两份需求规格书与 `docs/requirements/todolist.md` | `#011` 全部交付物与工作区原有 4 份保护改动 | `make check`、`make merge-parity`、`make race-changed`、`shell` 多窗 22 顶层（34 场景）`-race`、严格 `TestPerf120FPSBudgetsGate`（4/4：`0.25ms`/`0.11ms`/`0.86ms`/`1.12ms`）及独立后台 E2E 全部 PASS | `[x] PASS` |

## 最终工程验收汇总与待维护者决定事项

### 1. 同一最终集成版本实测命令与结果（均设 `GOWORK=off`、测试带 `-trimpath=false`）

| 验证项 | 执行命令 | 实际结果与证据摘要 |
|---|---|---|
| L3 全量门禁 + 交叉编译 | `make check` | **PASS**（`gofmt`、`mygo vet .` 0 告警、`mygo i18n check`、`pkg go vet`、7 项静态红线 221 包、`make check-sdk` 离线冷构建 + 12 反例、双模块全量无头单测含 `shell` 426 用例 5 分片、Windows 双模块生产与测试交叉编译全绿） |
| 合并对齐体检 | `make merge-parity` | **PASS**（两类预期提醒：T3 结构体单入口迁移与 T6 `Sleep→Ticker` 触及既有测试行且原断言零削弱；跨 `#011`/`#012` 改动 446 生产 Go 文件） |
| 严格 120FPS 预算门禁 | `PLUME_PERF_STRICT=1 GOWORK=off go test -trimpath=false -count=1 -v -run '^TestPerf120FPSBudgetsGate$' ./internal/app/shell` | **PASS（4/4，4.36s）**：`SuperLongContextScroll120FPS` avg=`0.25ms` p95=`0.58ms`；`HeavyHighResImagesScroll120FPS` avg=`0.11ms` p95=`0.19ms`；`HeavyContextAndImagesDragResize120FPS` avg=`0.86ms` p95=`4.12ms` `previewDrift=0.0px`；`ThemeTransition190msZeroRebuild` avg=`1.12ms` p95=`4.20ms` |
| `shell` 多窗与关键回归竞态 | `GOWORK=off go test -trimpath=false -race -count=1 -v -run '^(TestT1.*\|TestT2Shell.*\|TestT4.*\|TestPopout.*\|TestSessionWindowLoadingNoSwallowBidirectionalDraftToastAndDock\|TestTitleBarMenuHistoryShortcutsAndNarrowDrawer)$' ./internal/app/shell` | **PASS（22 顶层 / 34 场景，14.81s，0 data race）** |
| 受影响改动子包竞态 | `make race-changed` | **PASS**（2 个 `pkg` 子包 + 127 个根模块改动包并发 `-race` 全绿，0 data race） |
| 隔离后台 `-tags=e2e` 真实交互 | `python3 -B scripts/e2e/t6_verify.py`（实施者与 `reviewer-t7-final` 独立实跑 2 次） | **PASS（4/4 场景，12 帧 Metal PNG 全帧通过魔数/分辨率/非纯色校验，主窗 `win=1` 与副窗 `win=2` 均 `visible=false` 零抢焦，退出后零进程与零临时目录残留）** |
| 残留指标与 AST 零双轨核验 | `python3 scripts/ci/lib/audit_mygo10_leftovers.py .` + 全仓双轨 AST 扫描 | `ui_Dynamic: 3→1`（唯一保留 `kit.DiffView` 防全窗语言重建护栏）、`s_Palette: 22→49`、`theme_reactive_helpers: 3209→3181`、4 项反模式计数全 `0`；43 结构体双轨数 **`0`** |

### 2. T5 待维护者拍板的产品决定清单（现行兼容路径已全部保留并验证）

1. **`sessions.db` 旧库（v1–v4）升级与热备是否退役**：当前保留 v1–v4 升级、升级前热备与 v5/版本 0 四边界兼容（已补完整边界测试）。若未来决定拒开旧库，须先交付只读探测方案（覆盖带 WAL/SHM/rollback journal、锁竞争与未知非空库）与双语一致性备份恢复指引。
2. **旧 Electron 提供商导入入口是否下线**：当前保留 `internal/app/settings/providers` 与 `internal/core/providers/legacy_import*` 只读扫描、重新加密导入与失败保原（已补契约回归）。若决定下线，须确定替代迁移方案与用户告知方式。
3. **历史内容与偏好解码是否下线**：`encrypted` 历史字段、思考草稿 `Text`、已发送附件、`ParentImageID`（当前仍为活跃读写谱系）、`codetheme.MapLegacy`、历史 `AvatarShape` 均保持现行可用与回归通过；单项下线须由维护者逐项拍板显示变化或一次性迁移方式。
4. **对外协议变更**：供应商参数协商、插件 v2 版本协商、`.xls` 文件读取与浏览器 Cookie 解析均维持现状，不随内部重构改动。
