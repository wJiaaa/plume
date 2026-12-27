// about_release_notes.go 为「设置 › 关于」页提供当前版本更新日志的按语言切分与常驻展示卡片。
package storage

import (
	"regexp"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

var aboutEmbeddedNotes = map[string]string{
	"0.3.17": `<!-- lang:zh-Hans -->
### MyGo v1.0.0-beta.16 与细粒度响应重构
- **全站界面更轻更稳**：升级底层运行环境至 MyGo v1.0.0-beta.16，完成侧栏、设置页、主输入框、共享编辑器缓冲区与右侧面板的细粒度响应式重构，减少切换会话、开关面板与分屏调整时的不必要重建与卡顿。
- **拍档群聊升级为原生真虚拟列表**：长群聊时间线迁至原生虚拟滚动列表，降低长会话内存与渲染开销，同步修复离屏流式行释放、侧栏每行时间滴答扇出及项目/逻辑分组分页展开不重算问题。
- **多窗守卫与后台低占用**：补齐独立副窗插件关窗守卫与按窗隔离确认框，修复冷启动托盘初始化异常；内置浏览器路由同步改为卸载停钟与静置退避，并事件化任务账本刷盘，进一步降低后台闲置占用。

### 对话交互与视觉打磨
- **光学居中与卡片样式重设计**：按钮、芯片、徽章与键帽启用光学居中（TextBoxTrim）；重设计顶栏建议新标题芯片与确认浮层，以及会话暂停/异常停滞恢复行样式；统一气泡与输入框词元芯片渲染，修复会话引用暴露内部注入块与 ` + "`$`" + ` 技能补全排序。
- **交互精简与问题修复**：简化网页搜索为直接单选并移除顶部警告横幅，移除重新生成后的纯内存多版本切换；修复连接器 OAuth 登录自锁与非 OAuth 按钮误显，恢复未绑定槽位级 SurfaceID 的面板收编判定。

### 外部引擎缓存复用与平台加固
- **保留外部引擎 Prompt Cache 与准确上下文估值**：拆分外部引擎静态系统前缀与动态回合上下文（` + "`TurnContext`" + `），跨轮次保持系统前缀稳定以提升缓存命中率；修复分叉压缩缓存复用、只读记忆预览与压缩后超窗累计 Token 估值污染问题。
- **Windows 控制台防闪与沙箱加固**：消除 Windows 启动子进程时的控制台黑窗闪烁，进一步加固 Windows 沙箱边界与崩溃堆栈诊断能力。

<!-- lang:en -->
### MyGo v1.0.0-beta.16 & Fine-Grained Reactive Architecture
- **Lighter, smoother UI across the app**: Upgraded the runtime to MyGo v1.0.0-beta.16 and rebuilt the sidebar, settings pages, persistent per-pane composer, shared editor buffers, and right-hand panel on fine-grained reactive signals, cutting unnecessary rebuilds when switching sessions, toggling panels, or resizing splits.
- **Native virtualized Partners group chats**: Migrated Partners group timelines to native virtualized lists (` + "`ui.List`" + `) for smoother long threads, while fixing offscreen streaming row cleanup, sidebar tick fan-out, and paginated project/group expansion updates.
- **Multi-window guards & lower idle overhead**: Added close guards and per-window confirmation dialogs for detached plugin windows, fixed cold-start tray initialization safety, and switched built-in browser route sync and task-ledger flushing to idle-backoff and event-driven schedules.

### Chat Interactions & Visual Polish
- **Optical centering & refreshed cards**: Enabled optical centering (` + "`TextBoxTrim`" + `) on buttons, chips, badges, and keycaps; redesigned the top-bar title-suggestion chip/popover and paused/stalled session recovery row; unified token chips across chat bubbles and composer while fixing leaked internal blocks in session quotes and ` + "`$`" + ` skill completion sorting.
- **Streamlined controls & fixes**: Simplified web search to direct single selection without top warning banners, removed pure in-memory regenerate version switching, fixed connector OAuth login deadlocks and stray non-OAuth buttons, and restored panel docking for unbound surface IDs.

### External Engine Prompt Cache & Platform Hardening
- **Preserved external engine Prompt Cache & accurate context estimates**: Split external engine prompts into a stable static prefix and dynamic per-turn ` + "`TurnContext`" + ` so cache hits stay high across turns; fixed forked-compaction cache reuse, read-only memory previews, and post-compaction token estimate drift.
- **Windows console flash fix & sandbox hardening**: Eliminated flashing console windows when spawning Windows subprocesses and hardened Windows sandbox boundaries and panic diagnostics.`,
	"0.3.16": `<!-- lang:zh-Hans -->
### 智能界面
- **回答里直接出现能操作的界面**：问趋势、对比、清单、步骤、行程、测验或换算时，回答里会直接出现图表、清单和计算器。边写边显示，没写完就能用。
- **拖一拖、点一点就有结果**：改滑杆、打勾、选选项，相关的数字、表格和曲线马上跟着变；图表可以点选查看每个点的数值。改过的内容会保存，下次打开还在，复制时也按改过的内容复制。
- **随时可以关**：不需要时，在「设置 › 常规」里关闭「智能界面」。新开的对话效果最好。

### 对话交互、流式动效与模型适配
- **审批与提问搬进消息流底部**：工具审批、多题提问、计划确认和连接器表单不再弹窗打断，直接在对话底部操作；审批卡支持分体下拉选项、长代码改动就地展收和填写备注，提问卡支持多题向导、字母快捷键和自由输入，滚离时底部胶囊可一键回跳。
- **流式跟底更顺滑，首条消息秒出标题**：重做主对话流式跟底、首帧入场与步骤落定等微动效，边生成边滚动不再发飘或滞后；发出第一条消息即刻生成初始标题并平滑显影（自动过滤图片和附件占位标记）；回复操作栏右侧直接显示耗时、Token、缓存命中率与估算费用，悬停可看明细。
- **拍档群聊与关联会话状态更准**：修复群聊回复极快结束卡住、晚到整段蹦出及误播上轮内容的问题；环境区的关联会话与分叉会话统一显示准确的实时与结束状态。
- **多厂商模型自愈与插件工具优化**：增强多厂商模型协议适配、缓存路由和参数报错自动降级重试；工具改为统一按需搜索与调用，插件工具卡片自动识别展示。

### 三端界面统一，动画更稳
- **顶部合成一条**：Mac、Windows、Linux 的主窗口、拍档群聊和独立窗口，顶部都合成同一条窄栏。标题、更新按钮、面板标签和面板开关排在一行，不再占两层高度，也不再互相遮挡。
- **不再碰到系统按钮**：Windows 和 Linux 上收起侧栏、拖窄面板时，标签和按钮会给最小化、最大化、关闭让出位置；Windows 窗口最大化后，按钮图标会换成「还原」。
- **窄面板里看得清当前标签**：右侧面板变窄时，先收起项目切换器的文字，再缩短标签，当前标签的名字尽量显示完整。
- **动画逐帧打磨**：收放侧栏、打开和最大化面板、切换页面、进出全屏、展开项目和分组都平滑过渡，不再抖动、重影或闪一下；下载更新时，更新按钮的宽度保持不变。
- **群聊记录不再丢前文**：切到别的页面再回到群聊，较早的消息不会再消失。
- **预览和导出更方便**：右侧文件预览可以直接看本地 HTML 的网页效果，也能切回源码；导出会话会带上全部子会话，还能导出去掉隐私信息的诊断包。
- **对话细节修复**：切换会话时图片不再停在占位图，拖动面板时不再闪白；划选文字到边缘会自动滚动；环境区的关联会话不再串到别的会话。

<!-- lang:en -->
### Intelligent UI
- **Replies you can use, not just read**: Ask about trends, comparisons, checklists, steps, trips, quizzes, or conversions and the reply shows live charts, checklists, and calculators. They appear as the reply is written and work before it is finished.
- **Adjust and see the result**: Move a slider, tick a box, or pick an option and the related numbers, tables, and curves update at once; select any point on a chart to read its value. Your changes are saved, are still there next time, and are what you get when you copy.
- **Easy to turn off**: Switch off **Intelligent UI** under **Settings › General** if you don't want it. It works best in a new chat.

### Inline Approvals, Smoother Streaming & Model Fixes
- **Approvals and questions right in the chat stream**: Tool approvals, multi-question prompts, plan confirmations, and connector forms now appear inline at the bottom of the chat instead of interrupting in popups. Approval cards offer a split dropdown, inline expand/collapse for long diffs, and custom notes; question cards support multi-step wizards, letter shortcuts, and free text, with a jump-back pill when scrolled away.
- **Smoother streaming, instant titles & inline turn stats**: Reworked live scroll-following, first-frame entrance, and step transitions so streaming stays steady without lag. The first message immediately sets an initial title with a smooth reveal (stripping image and attachment placeholders), and turn duration, tokens, cache hit rate, and estimated cost now sit inline beside message actions with full breakdowns on hover.
- **More reliable Partners group chats & linked sessions**: Fixed group-chat replies getting stuck after ultra-fast turns, popping in all at once on late arrival, or replaying the previous reply; linked and forked sessions in the environment card now always show accurate live and final statuses.
- **Broader provider recovery & unified on-demand tools**: Improved multi-provider protocol handling, cache routing, and automatic parameter fallback on runtime errors; unified on-demand tool discovery and calls so plugin tool cards render consistently.

### One Consistent Top Bar, Smoother Motion
- **A single top bar everywhere**: The main window, Partners group chats, and separate windows now share one slim top bar on Mac, Windows, and Linux. Titles, the update button, panel tabs, and the panel toggle sit on one row instead of two, and no longer cover each other.
- **Clear of the window buttons**: On Windows and Linux, tabs and buttons now leave room for minimize, maximize, and close when you collapse the sidebar or narrow the panel; on Windows, the maximize button switches to a restore icon when the window is maximized.
- **Current tab stays readable in a narrow panel**: As the right panel gets narrower, the project switcher drops its text before tabs shrink, so the current tab keeps its full name whenever there is room.
- **Motion polished frame by frame**: Collapsing the sidebar, opening and maximizing the panel, switching pages, entering full screen, and expanding projects and groups all move smoothly, without jitter, ghosting, or flashes; the update button keeps its width while downloading.
- **Group chats keep earlier messages**: Leaving a group chat for another page and coming back no longer drops its earlier messages.
- **Easier preview and export**: The file preview panel can show local HTML files as web pages or as source; exporting a session now includes all of its child sessions, and you can export a diagnostics bundle with private details removed.
- **Chat fixes**: Images no longer stay on a placeholder when you switch sessions, or flash white while you drag the panel; selecting text to the edge scrolls automatically; linked sessions in the environment card no longer mix between sessions.`,
	"0.3.15": `<!-- lang:zh-Hans -->
### 对话体验、模型控制与侧栏分组
- **支持 GPT 快速模式（Priority）**：模型弹层底部新增「速度：标准 / 快速」切换行，按会话持久化并在新建空白会话时继承，开启后在触发器与子代理徽标显示琥珀色闪电图标；官方 OpenAI 与 ChatGPT 订阅 GPT 模型默认支持，第三方中转默认关闭且可在模型设置页按需开关，不支持时自动降级回退。
- **侧栏会话逻辑分组**：支持与项目目录解耦的纯逻辑分组，按「置顶 → 分组 → 项目 → 聊天」排布，支持新建/重命名/安全删除、组内与跨区拖拽排序及右键快速归类；可在「设置 › 常规 › 行为」中随时开关「启用会话分组」（关闭时无损还原至原列表）。
- **预览区划词引用与只读编辑器打磨**：右侧文件预览支持划选代码或文本直接引用至主会话输入框，统一只读代码编辑器的右键菜单与视觉样式；右侧面板顶栏页签统一固定截断宽度，消除切换跳宽。
- **推理强度滑杆优化与持久档位**：新增 Codex CLI 的「持久（Persistent）」思考档位并移除模型名与推理强度间的中点分隔符；推理强度点阵滑杆升级为三级响应式防重叠排版，并加宽权限模式弹出菜单避免中文说明换行。

### 内置浏览器多实例与本地服务体验
- **多实例独立浏览器窗口并排**：支持同时打开多个独立浏览器窗口并排使用，修复窗口标题隔离、开始页直达聚焦、副窗聚焦通知及切页黑闪问题。
- **本地服务访问、自签证书与网页权限**：放开 macOS 明文 HTTP 与本地服务访问限制，自动识别裸 IP、本地主机与 .local/.localhost 地址；新增会话级自签证书指纹信任、HTTP Basic/Digest 页内登录条及设备权限按需授权提示，并补齐 macOS 浏览器与弹窗的 Safari User-Agent 后缀。
- **起始页图片防护与编辑态修复**：为起始页上传图片增加读取上限、像素防护与自动缩放压缩，修复编辑态抖动时删除角标未随图标同步位移的问题。

### 插件保活、遥测底座与稳定性修复
- **外置 TSX 独立页保活与宿主轻量遥测**：为外置插件独立页新增有限保活池（切页免重复加载，离页空闲自动回收）并注入页面可见性信号，隐藏时自动让出全局审批认领；新增全窗口看图灯箱与图标着色原语并收敛声明式 UI 轻槽位体系；宿主默认在本地会话库持久化轻量遥测并保证高并发事件按会话有序投递。
- **macOS 更新重启与渲染细节修复**：修复 macOS 应用内更新重启后程序坞出现第二个图标的问题（改为退出旧进程后再原子替换并拉起新版）；修复扫光文字顶部 1px 图集渗色，以及非满宽分段选择器在纵列中被拉伸留白的问题。

<!-- lang:en -->
### Chat Controls, Model Speed & Sidebar Groups
- **GPT Fast Mode (Priority)**: Added a Speed (Standard / Fast) toggle row in the model picker footer that persists per session and carries into new blank chats, displaying an amber lightning icon on triggers and subagent badges; enabled by default for official OpenAI and ChatGPT-subscribed GPT models, opt-in per model for third-party relays, with automatic fallback on HTTP 400.
- **Logical sidebar session groups**: Added directory-independent session groups arranged as Pinned -> Groups -> Projects -> Chats, supporting create/rename/safe delete, drag reordering within or across sections, and right-click grouping, plus an **Enable session groups** toggle under **Settings › General › Behavior** that cleanly restores sessions when turned off.
- **Preview selection quotes & read-only editor polish**: Selecting text in the right-hand file preview now quotes directly into the main chat composer, with unified read-only code editor context menus and styling; locked panel header tab truncation widths to stop width jumps when switching tabs.
- **Reasoning slider layout & Persistent tier**: Added the Codex CLI Persistent reasoning tier and removed the middle dot between model name and reasoning effort; upgraded the dot-matrix slider to three-tier collision-free responsive labels and widened the permission-mode menu to prevent CJK wrapping.

### Multi-Instance Browser & Local Services
- **Side-by-side independent browser windows**: Supported multiple independent browser windows with isolated titles, direct start-page focus, popout focus notifications, and flash-free tab switching.
- **Local HTTP services, self-signed certs & web permissions**: Enabled macOS cleartext HTTP and local-network WebView access with unified bare-IP, host:port, and .local/.localhost handling; added session-scoped self-signed certificate fingerprint trust, inline HTTP Basic/Digest auth bars, on-demand device permission prompts, and Safari User-Agent suffixes on macOS.
- **Start-page image guards & edit-mode fix**: Added size caps, pixel guards, and automatic compression for uploaded start-page images, and kept delete badges aligned with jiggling icons in edit mode.

### Plugin Keep-Alive, Telemetry & Stability Fixes
- **External TSX keep-alive & host telemetry store**: Added a bounded keep-alive pool with idle eviction and surface-visibility signals for external TSX pages (releasing global approval claims while hidden), added full-window lightbox and tinted icon primitives while streamlining declarative slots, and persisted lightweight telemetry in the host session database with ordered per-session event delivery.
- **macOS relaunch & rendering fixes**: Fixed a duplicate Dock icon after macOS in-app updates by deferring atomic replacement and relaunch until the previous process exits; fixed 1px atlas bleed above masked shimmer text and unwanted stretching of non-full-width segmented controls inside columns.`,
	"0.3.14": `<!-- lang:zh-Hans -->
### MyGo v1.0.0-beta.15 与界面交互升级
- **升级底层运行环境并恢复菜单中性浅灰高亮**：升级至 MyGo v1.0.0-beta.15（含菜单高亮定制分支），接入终端可见区复制、堆栈与续行路径链接识别、选区预填终端查找、前景 WebView 高刷支持、原生截屏与看图灯箱原生分享；输入框与可选文字的右键菜单恢复与全站自绘菜单一致的中性浅灰悬停。
- **合并模型选择与推理强度入口**：模型选择菜单与推理强度调节合二为一，底栏推理档位改为统一的点阵滑杆；密码、API Key 与 Base URL 输入框默认关闭输入法，减少误输入。
- **动态标题建议与正文渲染打磨**：对话主题漂移时在顶栏弹出动态标题刷新建议与确认浮层；流式回复播完收尾后再弹出提问与审批卡；修复多段链接悬停联动、macOS 中文标点错位加宽、主题切换期链接悬停拖尾、灯箱打开首帧定锚与标注按钮配色。

### 拍档（Partners）群聊流畅度与动效
- **平滑出字、交接防抖与扫光状态**：群聊流式回复接入平滑生长容器与底边自然渐隐，按实际播完进度严格串行接力，回复中状态新增扫光动效与无空帧交叉切换；同位拍档连续回复平滑续条，多位排队成员折叠为稳定单行并在轮到时原地过渡。
- **发送与原地编辑平滑滚动到位**：发送新消息与原地编辑重发支持平滑滑到锚定位置，消除打开或取消原地编辑框时的首帧高度跳变，短群聊未填满视口时不再追加底部留白避免顶起首句，并释放已落定回复的帧订阅以降低开销。

### 插件外置化、媒体底座与性能优化
- **更多功能迁出至官方插件市场**：物理迁出内置钩子（Hooks）、LSP 语言服务、代码符号索引、调用轨迹（Trace）、拉取请求（PR）与代码审阅、AI 生图与画廊等模块，由官方市场插件按需承接；补齐外置后的市场直达打开、Cmd+K 检索、返航与浮层守卫。
- **插件契约 v2.11 与中立媒体底座 v8**：统一受管媒体内容寻址（CAS）存储与作用域归属索引，新增渐变与等宽输入原生组件及权威审批护栏；支持已签名市场单平台解包目录通过校验。
- **热路径性能与稳定性修复**：优化流式输出、输入排版、后台任务缓冲与存储查询热路径；修复重开历史会话重复显示未完成计划提示条、浮层外部点击误关父卡片与底槽图标错位，以及更新/环境/Git 菜单外部点击穿透，并将启动后首次自动检查更新延迟调整为 5 秒。

<!-- lang:en -->
### MyGo v1.0.0-beta.15 & Interface Upgrades
- **Updated runtime & restored neutral menu hover**: Upgraded to MyGo v1.0.0-beta.15 (with the menu-highlight fork), adding visible-only terminal copy, traceback/wrapped-path terminal link detection, selection-prefilled terminal search, high-refresh foreground WebViews, native screen capture, and native lightbox sharing; context menus on text fields and selectable text again use the same soft neutral gray hover as all other menus.
- **Unified model & reasoning picker**: Combined model selection and reasoning effort into one entry with a unified dot-matrix slider in the footer; disabled IME composition by default on password, API key, and Base URL fields.
- **Dynamic title refresh & rendering polish**: Added a top-bar suggestion popover when a conversation's topic drifts; deferred question and approval cards until foreground streaming finishes; fixed multi-span link hover/click sync, macOS CoreText CJK punctuation width glitches, link hover trails during theme transitions, lightbox opening anchor frames, and annotation button colors.

### Partners Group Chat Smoothness & Motion
- **Smooth streaming, relay stability & shimmer states**: Group replies now use a smooth growing container with a soft bottom fade and strictly hand off after playback settles, with shimmering replying indicators and zero-blank crossfades; consecutive replies from the same Partner continue smoothly, and queued members collapse into a stable row that transitions in place.
- **Smooth scroll-to-anchor & lighter settled rows**: Sending or editing and resending in group chats glides smoothly to the anchor without first-frame height jumps when opening or canceling inline edits; short groups that do not fill the viewport no longer append extra bottom padding that pushes the first message up, and settled replies detach per-frame subscriptions to reduce overhead.

### Externalized Plugins, Media Foundation & Performance
- **More built-ins moved to the official Marketplace**: Externalized built-in Hooks, LSP language services, symbol indexing, call trace, Pull Requests & code review, and AI image generation/gallery into official Marketplace plugins, alongside direct Marketplace links, Cmd+K discovery, back navigation, and popover guards.
- **Plugin API v2.11 & neutral media store v8**: Unified managed media content-addressed storage (CAS) and scope indexes, added native gradient and monospace input primitives with authoritative approval guards, and allowed signed single-platform unpacked Marketplace bundles to pass CLI verification.
- **Hot-path performance & stability fixes**: Sped up streaming output, composer layout, background buffers, and storage queries; fixed duplicate unfinished-plan banners on reopened sessions, outside-click dismissal of parent cards and bottom-slot icon drift, click-through on update/environment/Git popovers, and set the initial startup update check delay to 5 seconds.`,
}

var (
	aboutLangCommentRe = regexp.MustCompile(`(?i)^\s*<!--\s*(?:lang\s*:\s*)?(zh(?:-hans|-cn|-sg)?|en(?:-[a-z]+)?)\s*-->\s*$`)
	aboutLangHeadingRe = regexp.MustCompile(`(?i)^\s*#{1,3}\s*(中文|简体中文|更新日志|更新说明|zh-hans|zh|english|changelog|what's changed|release notes|en)\s*$`)
)

// SelectAboutReleaseNotes 按当前界面语言（zh-Hans / en）切分双语更新说明。
func SelectAboutReleaseNotes(raw, locale string) string {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if text == "" {
		return ""
	}
	wantZh := isZhLocale(locale)
	if sec, ok := splitAboutNotesByRe(text, aboutLangCommentRe, wantZh, 1); ok {
		return sec
	}
	if sec, ok := splitAboutNotesByRe(text, aboutLangHeadingRe, wantZh, 2); ok {
		return sec
	}
	if sec, ok := splitAboutNotesByRule(text, wantZh); ok {
		return sec
	}
	return stripAboutLangComments(text)
}

// CurrentVersionAboutNotes 返回当前运行版本对应界面语言的更新日志文本。
func CurrentVersionAboutNotes(version, locale string) string {
	clean := strings.TrimPrefix(strings.TrimSpace(version), "v")
	raw := aboutEmbeddedNotes[clean]
	if raw == "" {
		raw = aboutEmbeddedNotesHistory[clean]
	}
	if raw == "" {
		raw = aboutEmbeddedNotes["0.3.17"]
	}
	return SelectAboutReleaseNotes(raw, locale)
}

func aboutNotesMarkdownTheme(p theme.Palette) *markdown.Theme {
	winTh := ui.LightTheme()
	if p.DarkMix >= 0.5 {
		winTh = ui.DarkTheme()
	}
	th := markdown.DefaultTheme(winTh)
	th.FontSize = 12.5
	th.LineHeight = 1.55
	th.Text = p.InkMuted
	th.Strong = p.Ink
	th.StrongWeight = int(theme.WeightSemibold)
	th.Muted = p.InkFaint
	th.Link = p.Accent
	inlineSurf := markdownstyle.ResolveCompactInlineSurface(p)
	th.Code = inlineSurf.Foreground
	th.CodeBackground = inlineSurf.Background
	th.HideCodeBackground = inlineSurf.HideBackground
	th.CodePaddingX = inlineSurf.PaddingX
	th.CodeRadius = inlineSurf.Radius
	th.CodeRadiusExplicit = inlineSurf.RadiusExplicit
	th.CodeSize = 0.88
	th.InlineCodeMargin = inlineSurf.Margin
	th.InlineCodeInheritBold = inlineSurf.InheritBold
	th.BlockSpacing = 0.55
	th.ItemSpacing = 0.3
	th.ListIndent = 1.35
	th.QuoteBar = p.Line
	th.QuoteBarWidth = 2
	th.QuoteText = p.InkMuted
	th.Rule = p.LineSoft
	th.CodeBlockBackground = p.Card
	th.CodeBlockBorder = p.LineSoft
	th.Headings = [6]markdown.HeadingStyle{
		{Size: 1.12, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.7, Bottom: 0.3, LineHeight: 1.35},
		{Size: 1.06, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.65, Bottom: 0.25, LineHeight: 1.35},
		{Size: 1.0, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.55, Bottom: 0.2, LineHeight: 1.35},
		{Size: 1.0, Weight: int(theme.WeightMedium), Color: p.Ink, Top: 0.45, Bottom: 0.15, LineHeight: 1.35},
		{Size: 0.96, Weight: int(theme.WeightMedium), Color: p.InkMuted, Top: 0.4, Bottom: 0.15, LineHeight: 1.35},
		{Size: 0.94, Weight: int(theme.WeightMedium), Color: p.InkMuted, Top: 0.35, Bottom: 0.15, LineHeight: 1.35},
	}
	return th
}

func (a *view) buildAboutNotesMarkdown(key, body string) {
	r := theme.Reader()
	var onLink func(string)
	if a.host.OpenURL != nil {
		openURL := a.host.OpenURL
		onLink = func(raw string) { _ = openURL(raw, "", true) }
	}
	opts := &markdown.Options{
		Theme:  func() *markdown.Theme { return aboutNotesMarkdownTheme(r.Get()) },
		OnLink: onLink,
	}
	ui.Box().Key(key).Style(s.Width(s.Fill)).Children(func() {
		markdown.View(body, opts)
	})
}

func (a *view) buildCurrentVersionNotesSection(curVersion string) {
	cleanVer := strings.TrimPrefix(strings.TrimSpace(curVersion), "v")
	c := ui.Current()
	table.SectionBlock(func() string {
		return locales.SettingsAboutCurrentNotesSection(cleanVer)
	}, nil, func() {
		ui.DynamicOn(c.Locale, func(loc string) {
			notes := CurrentVersionAboutNotes(curVersion, loc)
			if notes == "" {
				return
			}
			ui.Column().Key("about-current-release-notes").Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(6)).Children(func() {
				a.buildAboutNotesMarkdown("about-current-release-notes-md", notes)
			})
		})
	})
}

func isZhLocale(locale string) bool {
	low := strings.ToLower(strings.TrimSpace(locale))
	return low == "" || strings.HasPrefix(low, "zh")
}

func splitAboutNotesByRe(text string, re *regexp.Regexp, wantZh bool, minMarkers int) (string, bool) {
	lines := strings.Split(text, "\n")
	var zhLines, enLines []string
	cur := ""
	found := 0
	for _, line := range lines {
		if m := re.FindStringSubmatch(line); len(m) >= 2 {
			low := strings.ToLower(strings.TrimSpace(m[1]))
			if strings.HasPrefix(low, "zh") || low == "中文" || low == "简体中文" || low == "更新日志" || low == "更新说明" {
				cur = "zh"
			} else {
				cur = "en"
			}
			found++
			continue
		}
		if cur == "zh" {
			zhLines = append(zhLines, line)
		} else if cur == "en" {
			enLines = append(enLines, line)
		}
	}
	if found < minMarkers {
		return "", false
	}
	zh := strings.TrimSpace(strings.Join(zhLines, "\n"))
	en := strings.TrimSpace(strings.Join(enLines, "\n"))
	if wantZh && zh != "" {
		return zh, true
	}
	if !wantZh && en != "" {
		return en, true
	}
	if zh != "" {
		return zh, true
	}
	if en != "" {
		return en, true
	}
	return "", false
}

func stripAboutLangComments(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if aboutLangCommentRe.MatchString(line) {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func splitAboutNotesByRule(text string, wantZh bool) (string, bool) {
	lines := strings.Split(text, "\n")
	sepIdx := -1
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if t == "---" || t == "***" {
			sepIdx = i
			break
		}
	}
	if sepIdx <= 0 || sepIdx >= len(lines)-1 {
		return "", false
	}
	left := strings.TrimSpace(strings.Join(lines[:sepIdx], "\n"))
	right := strings.TrimSpace(strings.Join(lines[sepIdx+1:], "\n"))
	leftCJK := hasAboutCJK(left)
	rightCJK := hasAboutCJK(right)
	if left == "" || right == "" || leftCJK == rightCJK {
		return "", false
	}
	if wantZh {
		if leftCJK {
			return left, true
		}
		return right, true
	}
	if !leftCJK {
		return left, true
	}
	return right, true
}

func hasAboutCJK(str string) bool {
	for _, r := range str {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
