// release_notes_history.go 保存 v0.3.19 及更早版本的内置双语更新说明，供 release_notes.go 按版本只读回查。
package ota

var embeddedReleaseNotesHistory = map[string]string{
	"0.3.19": `<!-- lang:zh-Hans -->
### 对话查找与浏览体验
- **会话内查找内容**：按 Cmd+F（Windows / Linux 为 Ctrl+F）可在当前对话中搜索关键词，在正文与代码块内高亮匹配项，并支持跨窗口与长会话自动滚动定位。
- **提问导航常显**：宽留白布局下，右侧提问导航刻痕默认保持可见，不再需要鼠标移入才出现，翻找长对话更顺手。
- **视频灯箱切换更连贯**：修复在对话里点开无封面视频到灯箱播放时首帧黑块闪现的问题。

### Windows 命令执行全面修复
- **解决命令启动与 HTTPS 报错**：移除失效的 Windows 受限令牌，彻底消除执行命令时退出码 0xc0000142 以及 curl 访问 HTTPS 证书报错的问题。
- **优先使用 Git Bash 与中文防乱码**：Windows 端优先探测并使用 Git Bash（未安装时自动回落至 PowerShell），自动将中文系统命令行输出转为 UTF-8 避免乱码，并在自动批准模式下对工作区外写入触发确认。

### 内置能力整合
- **工作树与使用统计直连原生界面**：将 Git 工作树管理与使用统计收归为应用原生内置能力，打开更快、状态更一致。

<!-- lang:en -->
### In-Chat Search & Browsing
- **Find in conversation**: Press Cmd+F (Ctrl+F on Windows and Linux) to search the active chat with highlighted matches across replies and code blocks, smooth scroll-to-match, and independent state per window.
- **Always-visible question markers**: In wide-margin layouts, the right-hand question rail markers now stay visible by default instead of hiding until hover, making long chats easier to navigate.
- **Flash-free video lightbox**: Fixed a black-frame flash when opening coverless videos from chat into the video lightbox.

### Windows Command Execution Overhaul
- **Fixed launch and HTTPS failures**: Removed the broken Windows restricted-token sandbox that caused 0xc0000142 crashes and HTTPS certificate errors in tools like curl.
- **Git Bash first, clean Chinese output & safer auto-approve**: Windows now prefers Git Bash when installed (falling back to PowerShell), decodes non-UTF-8 console code pages automatically so Chinese output stays legible, and prompts before writing outside the workspace in Auto-Approve mode.

### Native Built-In Polish
- **Native Worktrees & Usage stats**: Moved Git worktree management and usage statistics into native built-in views for faster opening and more consistent state.`,
	"0.3.18": `<!-- lang:zh-Hans -->
### 小狐狸住进 Plume
- **首页有了吉祥物**：一只像素小狐狸坐在首页输入框的右上角，会跟着鼠标看、左右张望；发送消息时，会按内容做出不同的反应，不消耗 Token。
- **首次启动动画**：在 Mac 上第一次打开 Plume，小狐狸会从桌面跳进窗口，变成像素的样子坐好。
- **首页随节日换装**：冬日、新年和春节期间，首页会摆上应景的布置，小狐狸也会戴上节日小帽。不需要时，在「设置 › 插件」里关闭「节日氛围」。

### 国内也能顺畅下载和更新
- **更新自动选线路**：检查和下载更新时，中国大陆使用国内线路，其他地区使用 GitHub；一条不通会自动换另一条，已下载的部分不用重来。
- **新的官网下载页**：打不开 GitHub 时，可以从 plume.07230805.xyz 下载安装包。

### 对话与预览
- **对话里直接看视频**：消息、工具输出和回答里的视频可以就地播放，也能放大观看，或带着进度转到右侧预览。
- **往回翻更顺手**：滚到顶部会自动加载更早的对话，不用再点按钮。
- **回答重复会自动停下**：模型开始反复说同样的话时，会自动停止并去掉重复的部分。
- **工具卡片更统一**：六类工具卡片换成同一套更轻的样式；对话运行中调整推理强度，会提示下一轮生效。

### 编程助手与稳定性
- **读写文件更稳**：文件在外部改过后也能准确接着编辑，支持 UTF-16 和 GBK 编码；搜索可以只列文件名、统计数量或跨行匹配。
- **长对话压缩后记得更牢**：压缩上下文时会保留你提过的要求，以及正在处理的文件和任务。
- **问题修复**：修复工具调用期间正文闪白重播、计划卡片折叠塌陷、侧边聊天欢迎提示跳动、插件角标不实时更新，以及子智能体失败时不显示原因。

<!-- lang:en -->
### A Little Fox Moves into Plume
- **A mascot on the home page**: A pixel fox sits at the top-right corner of the home composer, follows your pointer, and looks around. It reacts to what you send without using any tokens.
- **First-launch animation**: The first time you open Plume on a Mac, the fox leaps from the desktop into the window and turns into pixels.
- **Seasonal home pages**: The home page dresses up for winter, New Year, and Spring Festival, and the fox puts on a holiday hat. Turn off **Festival** under **Settings › Plugins** if you don't want it.

### Downloads and Updates That Work Everywhere
- **Updates pick the right route**: Update checks and downloads use a local mirror in mainland China and GitHub everywhere else. If one route fails, Plume switches to the other and keeps what was already downloaded.
- **A new download page**: If GitHub is out of reach, get the installers from plume.07230805.xyz.

### Chat & Preview
- **Watch videos in the chat**: Videos in messages, tool output, and replies play in place. Enlarge them, or move them to the preview panel without losing your position.
- **Easier scrollback**: Earlier messages load automatically when you reach the top.
- **Repeating replies stop on their own**: When a model starts looping, Plume stops the reply and trims the repeated text.
- **More consistent tool cards**: Six kinds of tool cards share one lighter style, and changing the reasoning effort mid-run tells you it applies from the next turn.

### Coding Agent & Stability
- **More reliable file edits**: Edits still land correctly after a file changes outside Plume, UTF-16 and GBK files are supported, and search can list files, count matches, or match across lines.
- **Long chats remember more after compaction**: Compacting context keeps your stated requirements and the files and tasks in progress.
- **Fixes**: Text no longer flashes and replays during tool calls, collapsed plan cards keep their height, the side chat greeting no longer jumps, plugin badges update live, and failed sub-agents show why they stopped.`,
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
	"0.3.13": `<!-- lang:zh-Hans -->
### 插件生态、SSH 外置化与原生 TSX 宿主
- **内置 SSH 迁出至插件市场，沉淀跨插件原生原语**：物理清退内置 SSH 后端与视图，转为由官方插件市场 ` + "`com.plumeai.ssh`" + ` 承接；同步沉淀跨插件 TSX 侧栏、嵌入式聊天窗格、流式终端（含字号热更新与密码掩码）及精准审批卡等通用能力。
- **原生 TSX 宿主与安全闭环**：补齐表单、弹窗、滚动与图片飞行等原生 TSX 组件，支持 9 类槽位挂载、弹窗退场动效、异步选图手势刷新、外链路由与静态安全预检；新对话空白页同步挂载顶栏工具槽位，并修复外部供应商冷启动自锁与默认模型被覆写问题。
- **收敛外部引擎超时归属**：移除外部引擎流式回合宿主侧空闲/硬超时双轨，长耗时交互回合不再被宿主误中断。

### 重启恢复与外部引擎子任务
- **子会话、任务账本与内置浏览器重启恢复**：子会话（侧边聊天、子智能体、SSH 运维助手）统一按需水合，消除首帧空态闪烁；任务账本迁入 SQLite 并自动收敛残留活跃态；内置浏览器支持休眠标签持久化与按需懒唤醒。
- **外部引擎子任务展示与实时刷新**：修复外部 ACP 引擎（如 Antigravity）调用子代理时任务卡角色被覆写为 ` + "`general`" + `、内部注册名泄露及步骤重复的问题；子任务进度按会话实时刷新，右侧面板改为结构化状态步骤列表，并修复子会话观测断链与上下文交接。

### 拍档群聊协作优化
- **轮流发言与固定队列位置**：拍档群聊默认一次由一位成员发言，自动把前序刚发出的回复带入上下文并推进已读进度；排队成员折成单行并原地切换为回复中，进行中接力行同步显示「接力自」并跳过排队中成员。

### 对话流、导航与视觉细节
- **触控板双指水平滑动历史导航**：支持通过触控板双指横滑触发弹性前进/后退导航与回拉撤回。
- **深浅色对比度与字体平滑**：提亮深色模式主前景与 Markdown 正文对比度，加深浅色模式文字色阶并默认沿用 macOS 原生字体平滑。
- **防抖动、窄屏留白与微交互修复**：修复虚拟列表折叠动画期间整屏 1px 抖动、子会话动态宽度与侧栏胶囊省略号闪烁；统一窄屏对话列左右留白触底 24px 并在窄留白下自动隐藏提问指示条；回复操作栏收口为单轨且仅在真实指针移动后悬停弹出，不可调推理强度模型自动隐藏推理按钮；修复看大图关闭延迟与环境卡片引用图片缩略图刷新。

<!-- lang:en -->
### Plugins, External SSH & Native TSX Host
- **Built-in SSH moved to the Marketplace with shared native primitives**: Removed the built-in SSH backend and views in favor of the official ` + "`com.plumeai.ssh`" + ` Marketplace plugin, while promoting reusable cross-plugin TSX primitives for sidebars, embedded chat panes, streaming terminals (with live font-size updates and password masking), and targeted approval cards.
- **Native TSX host & security checks**: Added native TSX form, dialog, scroll, and image-flight controls across 9 mountable slots with modal exit animations, async image-picker gesture refresh, link routing, and static security pre-checks; mounted the session toolbar on blank new chats and fixed external provider cold-start deadlocks and default-model overwrites.
- **Cleaner external engine timeouts**: Removed duplicate host idle/hard timeouts on interactive streaming turns so long-running external engine turns are no longer interrupted prematurely.

### Restart Recovery & External Subagents
- **Restart recovery for sub-sessions, task ledger, and built-in browser**: Sub-sessions (side chat, local subagents, SSH assistant) now hydrate on demand without first-frame empty flicker; the task ledger moved to SQLite with stale active-state reconciliation; built-in browser tabs persist in dormant state and wake lazily on demand.
- **External ACP subagent metadata & live refresh**: Fixed external ACP engines (such as Antigravity) overwriting subagent card roles with ` + "`general`" + `, leaking internal engine IDs, or duplicating step rows; subagent progress now refreshes live per session with a structured step list in the side panel, alongside sub-session observation and context-handoff fixes.

### Partners Group Chat Polish
- **Turn-taking & anchored queue layout**: Partners group chats now let one member reply at a time while feeding preceding replies into context and advancing read state; queued members collapse into a single row and transition in place when replying, with active relays showing who handed off and skipping already queued members.

### Chat, Navigation & Visual Polish
- **Two-finger trackpad history navigation**: Added springy horizontal two-finger swipe navigation for history back/forward with pull-back cancellation.
- **Light/dark contrast & font smoothing**: Brightened dark-mode foreground and Markdown body contrast, deepened light-mode text tones, and adopted native macOS font smoothing by default.
- **Jitter, narrow-layout & micro-interaction fixes**: Eliminated 1px full-viewport jitter during virtual-list collapse animations, sub-session width drift, and sidebar pill ellipsis flicker; unified narrow-column margins to a smooth 24px floor and auto-hid the question nav when space is tight; consolidated reply actions onto a single hover-only footer triggered by real pointer movement, hid reasoning controls on fixed-effort models, and fixed lightbox close latency plus environment card thumbnail refreshes.`,
	"0.3.12": `<!-- lang:zh-Hans -->
### 已保存的 API Key 与 SSH 主机
- **修复配置好的模型报「鉴权失败（401）」**：v0.3.11 把密钥库主密钥改存到系统钥匙串，却没有迁移原有主密钥，导致已保存的 API Key 读不出来，对话和拍档群聊里配置好的模型都会报「missing or wrong API key」。现已恢复使用数据目录里的原主密钥，v0.3.11 之前保存的 API Key 和 SSH 主机升级后自动恢复，无需重新填写。
- v0.3.11 期间填写或修改的 API Key、添加的 SSH 主机读不出来，需要重新填写。

### 拍档（Partners）消息与界面对齐
- **原地编辑重发与精简操作栏**：拍档群聊中自己发出的消息支持原地编辑后重新发送，自动撤回之后的回复并让拍档按新内容重新回答；拍档回复的操作栏仅保留「复制」，并改为悬停才显示（最后一轮也不再常驻），同一位拍档连续回复会合并头像、名称与时间并共用段末复制。
- **对齐主对话视觉与排版**：拍档顶栏去掉分隔线，消息区增加与主对话一致的上下渐隐；正文、附件条、消息附件、工具卡片、流式节奏、失败重试卡片、看大图左右翻页与回到底部按钮全部对齐主对话，并消除打开右侧面板时的消息跳动。
- **工作项目协作与就地处理请求**：群聊支持绑定多个工作项目（自动识别消息提到的项目并加入或先询问确认，多人同时改同一项目时各自在独立工作树中并行，同群共用已批准的网站来源）；拍档需要批准、提问或确认计划时，直接在群输入框上方就地处理。
- **配置弹窗、侧栏与右侧面板**：群配置与拍档配置改为浅底白卡弹窗，移出成员与项目改成就地确认；左栏拍档与群组行对齐会话列表样式，支持悬停卡片、置顶、重命名、拖拽排序与群组归档；群聊借用主对话右侧面板，可按项目切换文件、Git 与预览，并在「后台任务」中分组汇总各拍档任务与开着的终端。

### 主对话、权限与卡片交互
- **编辑框与回复操作栏一致化**：主对话编辑消息的输入框改为与底部输入框同款的卡片、内边距与发送键，聚焦时不再加深描边；最后一轮回复的操作按钮也改为悬停才显示。
- **权限档位即时生效与减少打扰**：「完全访问」与「帮我批准」不再弹出批准卡（「帮我批准」会自动拦下危险操作并在工具卡片标明原因），一轮进行中切换权限档位立即生效并重判挂起的批准卡。
- **批准卡、提问卡与工具行微交互**：批准卡不再重复显示命令，无输入焦点时支持 Enter 允许、Esc 拒绝，排队提示「还有 N 条」随数量滚动更新；工具行新增等批准盾牌状态与完成对勾动效，修复工具组满 8 行滑动叠印；提问卡补齐选中对勾动效与按键反馈，并修复 ` + "`ask_user`" + ` 自定义输入行垂直未对齐的问题。
- **修复深色模式显示与滚动抖动**：行内芯片正文与图标改用响应式主题色，修复切到深色模式时出现暗底暗字；以真实末行底边判定距底，消除「回到最新」按钮和底部渐隐闪烁；预热工作区文件索引与末轮交付摘要并收紧静态会话跟底动画，消除首次打开图标缺失、底部交付栏假入场与开关右侧面板时的列宽滞后。

### 插件市场、闹钟与扩展生态
- **多源插件市场与手动更新**：插件市场支持订阅自定义 HTTPS 源、GitHub 源与官方源镜像，新增多源筛选条、「管理插件源」与第三方插件安装前权限确认弹窗；第三方源与官方源隔离运行，后台不再静默覆盖更新，改为由你手动点击更新。
- **通用闹钟与通知中心（移除内置定时任务）**：新增跨插件通用持久化闹钟与顶栏通知中心，SSH 待审批通知已统一迁入通知中心；原内置定时任务已移除，改为由市场插件承接。
- **外部插件原生视图与样式统一**：外部插件现支持用声明式大表面控件和 TSX 原生视图直接渲染（无需加载 WebView），隔离 WebView 补齐官方 Satin 基础样式表与完整主题色令牌，并恢复插件浮层满宽分段条的常规高度。
- **托管默认模型与 MCP 同步（移除内置 Magpie）**：支持外部插件读写全局默认模型、批量同步托管 MCP（可在市场详情页授权或撤销）及只读扫描技能目录；原内置 Magpie 网关已移除，改为由市场插件承接。

### 菜单与权限设置
- **右键菜单悬停改成中性浅灰**：输入框和可选文字的右键菜单（剪切、复制、粘贴、全选）悬停时不再是蓝底白字，和其他菜单一致。
- **「以后不再问」改成可管理的清单**：常规页新增「权限」分组，放「默认权限模式」和「以后不再问」。这一行只显示记住了几项，点「管理」打开完整清单：按网站、文件、命令、其他分组，用「访问 github.com」「读取 Downloads」这样的说法代替原始记录；路径以 ~ 开头、过长时省略中段（悬停看完整路径），并注明授权给了谁：Plume 自己、哪个插件或哪个 MCP 服务。授权多时可以搜索，「全部撤销」会先确认。

### 多窗口、环境卡片与设置细节
- **多窗口与侧聊划词引用隔离**：每个窗口与侧聊各自管理划词引用浮条的显示与收起，互不干扰；空会话下禁用侧边聊天与子 Agent 斜杠命令并给出提示。
- **环境卡片精简与改动统计**：环境卡片的审查入口直接显示工作区增删行数，移除「已用技能」分节并修复主体滚动区域底部多余留白。
- **托管供应商表单与引擎重试去重**：只读托管供应商卡片对齐普通供应商三行表单样式，修复聚合网关被误标为单一品牌图标；支持外部引擎在流式重试时先清空未保存的思考与正文草稿，避免重复输出。

<!-- lang:en -->
### Saved API Keys & SSH Hosts
- **Fixed "auth failed (401)" on configured models**: v0.3.11 moved the vault master key to the system keychain without migrating the existing key, so saved API keys could not be read and configured models failed with "missing or wrong API key" in chats and Partners groups. Plume uses the original master key in the data folder again, so API keys and SSH hosts saved before v0.3.11 come back automatically after updating, with nothing to re-enter.
- API keys entered or changed on v0.3.11 and SSH hosts added on v0.3.11 can't be read and need to be entered again.

### Partners Messages & Interface Alignment
- **In-place edit & simplified actions**: Messages you send in Partners groups can now be edited in place and resent, automatically rolling back later replies so Partners respond to the updated prompt; Partner reply actions now keep only Copy and appear on hover (including the latest turn), while consecutive replies from the same Partner merge their avatar, name, and timestamp with one shared Copy button.
- **Visual and layout parity with main chat**: Removed the divider under the Partners header and added matching top/bottom scroll fades; Markdown rendering, composer attachment strips, message attachments, tool cards, streaming cadence, failure retry cards, lightbox paging, and back-to-bottom controls now match main chat while eliminating message jumps when opening the right panel.
- **Multi-project collaboration & inline requests**: Partners groups now support multiple working projects (auto-detecting mentioned projects to add or ask first, isolating concurrent Partners in separate Git worktrees, and sharing approved website origins within the same group); approval, question, and plan requests now appear inline above the group composer.
- **Config modal, sidebar & right panel**: Group and Partner settings now open in light white-card modals with inline confirmation for removals; sidebar Partner and group rows share main-chat row styling with hover cards, pinning, renaming, drag-to-reorder, and group archiving; groups share the right panel with per-project Files, Git, and Preview tabs plus grouped Partner tasks and active terminals under Background Tasks.

### Main Chat, Permissions & Card Interactions
- **Consistent edit box & hover-only reply actions**: Editing a message in main chat now uses the same card, padding, and send button as the bottom composer without darkening the border on focus; action buttons on the latest reply also appear only on hover.
- **Live permission changes & fewer prompts**: Full Access and Auto-Approve no longer show approval cards (Auto-Approve blocks risky actions automatically and shows the reason on the tool card), and switching permission modes mid-turn takes effect immediately and re-evaluates pending approval cards.
- **Approval, question & tool-row polish**: Approval cards no longer repeat the command twice, support Enter to allow and Esc to deny when no input is focused, and roll the "N more" queue count smoothly; tool rows add a waiting-for-approval shield state and completion checkmarks while fixing 8-row sliding overlap; question cards add checkmark and keycap press feedback and fix vertical alignment in the ` + "`ask_user`" + ` custom input row.
- **Dark-mode & scroll flicker fixes**: Inline chip text and icons now follow reactive theme colors, fixing dark text on dark backgrounds in dark mode; bottom detection uses the real last-row edge to stop "Back to latest" and bottom-fade flicker; prewarming workspace file indexes and last-turn delivery summaries while tightening static follow animations removes missing first-frame icons, false delivery-card entrances, and column-width lag when toggling the right panel.

### Marketplace, Alarms & Extension Ecosystem
- **Multi-source Marketplace & manual updates**: The Marketplace now supports custom HTTPS feeds, GitHub repositories, and official-feed mirrors with source filter tabs, a Manage Sources dialog, and pre-install permission confirmations for third-party plugins; third-party sources run isolated from official signed plugins and background checks no longer silently overwrite installed extensions.
- **General alarms & notification center (built-in Scheduled Tasks removed)**: Added persistent cross-plugin alarms and a shared top-bar notification center (SSH approval notices now route through it); the built-in Scheduled Tasks plugin has been removed in favor of Marketplace plugins.
- **Native plugin views & unified styling**: External plugins can now render directly with declarative rich controls and TSX native views without WebViews, isolated WebViews gain the official Satin base stylesheet and full theme tokens, and full-width segmented controls in plugin popovers return to regular height.
- **Managed default model & MCP sync (built-in Magpie removed)**: External plugins can now read/write the global default model, batch-sync managed MCP servers (with explicit grant/revoke in Marketplace details), and expose read-only skill folders; the built-in Magpie gateway has been removed in favor of Marketplace plugins.

### Menus & Permission Settings
- **Neutral hover in context menus**: The context menu of text fields and selectable text (Cut, Copy, Paste, Select All) no longer highlights in blue with white text; it uses the same soft gray as every other menu.
- **"Always allow" is now a list you can manage**: General settings has a new Permissions group with the default permission mode and "Always allow". The row shows how many approvals are saved, and Manage opens the full list grouped into sites, files, commands and other, in plain words such as "Visit github.com" or "Read Downloads" instead of raw records. Paths start with ~ and shorten in the middle (hover for the full path), and each entry says who it was granted to: Plume itself, a plugin or an MCP server. Long lists can be searched, and Revoke all asks first.

### Multi-Window, Environment Card & Settings Polish
- **Isolated selection-quote bars across windows**: Each window and side chat now independently manages showing and dismissing selection-quote popovers without cross-window interference; side-chat and sub-agent slash commands are disabled in empty sessions with clear hints.
- **Streamlined environment card & diff stats**: The review entry on the environment card now displays workspace added/removed line counts, removes the Used Skills section, and trims extra bottom padding in the scrolling body.
- **Managed provider form & retry deduplication**: Read-only managed provider cards match the standard three-row form and stop mislabeling aggregate gateways with a single brand icon; external engines can now clear unsaved thinking/text drafts on streaming retries to avoid duplicate output.`,
	"0.3.11": `<!-- lang:zh-Hans -->
### 拍档（Partners）与多智能体协作
- **新增「拍档」私聊与群聊**：左栏快捷列表默认提供「拍档」入口，支持为每个智能体独立配置模型、记忆开关与技能（含私聊内草稿处理与即时保存配置页）；群聊支持建群时选择成员或即建即用、不 @ 时由群主判断回复人选、按成员展示回复进度并落盘，以及重启后保留状态与一键重试。
- **插件清单与共用输入框**：插件分类、图标与入口文案统一改由清单声明；新增基座共用输入框供主对话与群聊复用，并同步支持子会话角色策略落盘与重启恢复。

### 下拉与右键菜单统一
- **菜单统一改为应用内弹层**：设置页的下拉选择，以及文件树、附件、引用、生图卡片、面板标签页、交付浮层与文件链接的右键菜单，统一改为与应用风格一致的应用内弹层，不再弹出系统菜单；下拉支持方向键与回车选择、Esc 或点击外部关闭，长列表可滚动，外观跟随浅色与深色主题。
- **输入框右键菜单与编辑器图标**：各处输入框的剪切、复制、粘贴等右键菜单换成同一套样式；设置中的默认编辑器下拉会显示各编辑器的应用图标。

### 检查更新与发版稳定性修复
- **检查更新不再误报网络失败**：当本地运行版本高于线上最新发布版本时，点击「检查更新」现在会准确提示「当前已是最新版本」，不再误报「检查或下载更新失败，请检查网络后重试」；底层防降级校验保持不变，并补齐降级拦截的双语友好错误提示。
- **完整包含 v0.3.10 与 v0.3.9 更新内容**：v0.3.9 与 v0.3.10 因 CI 门禁中的存量测试缺陷与并发调度抖动未发布正式安装包；本次已彻底修复上述问题并恢复全绿自动发版，直接包含此前全部全站界面规范统一、Satin 视频播放器与全屏过渡、右侧面板开合顺滑度、待办清单与对话流吸底、以及工具胶囊光学居中修复。

### 运行时与设置细节优化
- **升级 MyGo 运行时至 v1.0.0-beta.14**：同步收编高价值原生替换与跨线程语言补丁缓存，进一步提升渲染与交互稳定性；修复浏览器切页前过期请求回写标题与活跃页缓存的问题。
- **精简索引库统计卡片**：移除冗余副文案与空态语言占位提示，页面信息更聚焦。

<!-- lang:en -->
### Partners & Multi-Agent Collaboration
- **New Partners DMs and group chats**: Added a default Partners shortcut in the left rail with per-agent model selection, memory toggles, and skills (including in-chat draft handling and instant-save settings). Group chats support selecting or creating agents on the fly, host-routed replies when unmentioned, persisted per-member reply progress, and one-click retry on failure.
- **Manifest-declared plugins & shared composer**: Plugin categories, icons, and entry labels are now driven by manifests; introduced a shared base composer reused by main chat and group chats, alongside persisted sub-session role policies across restarts.

### Unified Dropdowns & Context Menus
- **In-app popovers for all menus**: Dropdowns in Settings and right-click menus on the file tree, attachments, quotes, generated images, panel tabs, the delivery popover, and file links now open as in-app popovers that match Plume's look instead of system menus. Dropdowns support arrow keys and Enter, close with Esc or a click outside, scroll for long lists, and follow light and dark themes.
- **Consistent text menus & editor icons**: Cut, copy, and paste menus in text fields now share one style, and the default editor dropdown in Settings shows each editor's app icon.

### Update Checker & Release Reliability Fixes
- **Accurate up-to-date status when ahead of latest release**: Checking for updates on a local build newer than the latest published release now reports that Plume is already up to date instead of showing a misleading network error, while keeping underlying downgrade protection intact and adding a clear downgrade-blocked error message.
- **Includes all v0.3.10 and v0.3.9 changes**: Because v0.3.9 and v0.3.10 were held back by pre-existing CI test issues and parallel scheduling contention, this release restores the full green release pipeline and delivers all prior design-system unification, Satin video player and fullscreen FLIP transition, side-panel slide, todo/auto-follow, and optical centering fixes.

### Runtime & Settings Polish
- **Upgraded MyGo runtime to v1.0.0-beta.14**: Adopted native replacements and content-hashed locale patch caching for improved runtime and UI stability, and discarded stale browser state responses emitted before tab switches.
- **Cleaner search index summary card**: Removed redundant secondary copy and empty-state language placeholder hints.`,
	"0.3.10": `<!-- lang:zh-Hans -->
### 全站界面规范统一与设置体验升级
- **净白卡片与统一表单表面**：将全站设置页与声明式插件卡片统一为浅色纯白浮卡与深色柔和提亮底，去除生硬的贯穿分割线；下拉框、搜索框与多行输入框统一使用纯白输入表面并优化主按钮禁用态对比度。
- **液态分段切换与滑块动效**：收敛全站 25 处分段切换至统一液态双沿差速滑块组件（涵盖交互动效、阅读排版、流式对话预设栏、预览条与全部调参项），增强槽底微描边与滑块投影，修复动效预览区页签栏右侧空槽。
- **定高预览舞台与自研滚动条**：「阅读排版」与「流式对话」预览卡片统一锁定定高并接入自研防穿透浮层滚动条（切换场景或语言自动归零），消除切换预设、拖动行高或流式输出时下方控制台上下跳动；代码块横向滚动同步隐藏系统原生滚动条。
- **官方高清品牌徽章与精简状态展示**：移除模型设置页哈希彩块单字母头像（自动匹配官方高清矢量标，未知供应商回落 Lucide 线形图标），复用插件市场官方高清矢量标并清理 PR 头像与浏览器无图标标签兜底首字母；移除多处孤立状态点，统一单模型测速按钮为线形图标，并将已安装连接器操作钮移至顶栏悬停浮现。

### 视频播放器与对话流交互修复
- **Satin 视频播放器与全屏过渡**：升级视频播放器为 Satin 风格，新增应用内全屏共享元素缩放过渡、景深阴影、半途折返无缝衔接与底栏错峰淡入，补齐全屏、倍速、循环与音量微交互。
- **右侧面板开合顺滑度**：消除面板开合时顶栏按钮反向回弹与瞬移、关闭唯一标签的首帧闪白、顶栏按钮竖切与媒体预览拉门帘现象；滑行期间锁定左侧对话正文折行宽度防止逐帧跳行。
- **待办清单与对话流吸底**：修复待办卡片间距与退场抖动、宽屏右侧停靠待办漏订阅导致进度冻结瞬跳、发送消息插入工具胶囊后对话流未吸底，以及交付条省略 ` + "`−0`" + ` 等细节。

<!-- lang:en -->
### Unified Design System & Settings Polish
- **Crisp cards & consistent form surfaces**: Standardized settings pages and declarative plugin cards to clean pure-white surfaces in light mode and gently lifted surfaces in dark mode without harsh full-bleed dividers; unified selects, search boxes, and multiline text areas onto the clean input surface with clearer disabled primary-button contrast.
- **Liquid segmented controls**: Consolidated 25 segmented controls across Interaction Motion, Reading & Typography, and Streaming (preset bars, preview toggles, and tuning rows) onto the shared dual-edge liquid slider component with subtle track borders and indicator shadows, fixing the stretched empty track in the motion preview tabs.
- **Fixed-height preview stages & native overlay scrollbars**: Locked preview card heights in Reading & Typography and Streaming (plus narrow Motion layouts) with our nested-scroll-guarded overlay scrollbar that resets on scene or language changes, keeping controls stationary while tuning; hid default system horizontal scrollbars on Markdown code blocks.
- **Official brand badges & cleaner status cues**: Replaced hashed single-letter provider avatars with official vector brand marks (and crisp Lucide icons for custom relays), refreshed marketplace vector logos, and removed leftover initial-letter fallbacks in PR rows and browser tabs; cleared isolated status dots, switched the model test action to an outline play icon, and moved connector secondary actions to hover-revealed card headers.

### Video Player & Chat Interaction Fixes
- **Satin video player & fullscreen FLIP transition**: Redesigned the video player in Satin style with shared-element fullscreen expand/collapse transitions, depth shadows, interruptible mid-flight reversal, staggered control-bar fades, and animated icon micro-interactions.
- **Smoother side-panel slide**: Eliminated header button bounce and jumps, first-frame flash when closing the last tab, clipped top-bar actions, and curtain-like media slicing; locked transcript column width while sliding to prevent line-reflow jitter.
- **Todo list & chat auto-follow**: Fixed todo card spacing and exit flicker, right-docked todo progress stalling until completion, transcript failing to stay anchored at the bottom after inserting tool pills, and omitted ` + "`−0`" + ` diff counts in delivery cards.`,
	"0.3.9": `<!-- lang:zh-Hans -->
### 对话界面垂直对齐与视觉细节修复
- **工具摘要胶囊与工具行光学居中**：修复工具调用胶囊与单条工具行内文字相对图标和容器整体偏下的问题，按当前字体的真实行框度量自动居中，并规整胶囊高度消除亚像素偏移。
- **增删行统计符号对齐**：调整工具胶囊句尾 ` + "`+N`" + ` / ` + "`−N`" + ` 中加减号的垂直位置，与同行数字保持同一视觉中线，不再下沉。
- **工具品牌徽章统一圆径与居中**：修复右侧重叠彩色徽章外框内空不足导致的整体下沉，并将全部工具品牌徽章统一为一致的正圆口径与居中重心。
- **正文行内文件引用图标对齐**：修正对话正文中文件链接左侧文档小图标的基线偏移，与同行中英文视觉中线齐平。

<!-- lang:en -->
### Chat Vertical Alignment & Visual Polish
- **Tool summary pill & row optical centering**: Fixed summary pill and tool-row labels sitting lower than adjacent icons by computing optical vertical alignment from active font metrics and snapping pill heights to integer pixels.
- **Diff sign alignment**: Aligned ` + "`+N`" + ` and ` + "`−N`" + ` signs vertically with their digits in tool call summaries without inflating line height.
- **Uniform circular tool badges**: Fixed overflow-induced downward shift in overlapping tool brand badge frames and standardized all tool badges to a consistent circular footprint and centered geometry.
- **Inline file-link icon alignment**: Adjusted inline file reference icon baseline offsets in chat Markdown so icons align cleanly with surrounding Latin and CJK text.`,
	"0.3.8": `<!-- lang:zh-Hans -->
### 插件安全与扩展能力
- **插件协议升级至 v2.6**：支持插件仅观察自身归属会话（` + "`owned`" + ` 作用域）并收紧多会话协作权限边界，提升第三方与内置扩展运行隔离性。
- **插件页面与侧栏完善**：补齐外部声明式侧栏视图自动挂载、页面卸载前状态落盘与更多扩展图标，减少插件页面切换丢状态问题。

### 工作树与交互稳定性
- **独立工作树安全边界**：要求在独立工作树中运行的会话，若检出失败不再静默回退到主工作目录，避免误改主分支文件。
- **插件页面逐出防卡顿**：将后台插件页面逐出前的落盘握手移至异步执行，消除关闭或切换页面时对主界面的阻塞。
- **会话与窗口状态收敛**：统一会话列表并发写入边界与多窗口、面板及资源回收清理链路，减少边界竞态与状态残留。

<!-- lang:en -->
### Plugin Security & Extensions
- **Plugin API v2.6**: Added ` + "`owned`" + ` session observation scopes and stricter multi-session permission boundaries to improve isolation across built-in and external plugins.
- **Plugin views & sidebars**: Added automatic mounting for external declarative page sidebars, pre-unmount state flushing, and additional extension icons to prevent lost view state when switching pages.

### Worktrees & Runtime Stability
- **Strict worktree isolation**: Sessions that require an isolated Git worktree no longer silently fall back to the main working directory when checkout fails, protecting files on the main workspace.
- **Non-blocking page eviction**: Moved plugin page pre-unmount flush handshakes off the UI thread so evicting or closing views never stalls the main interface.
- **Session & window state convergence**: Unified session-list write boundaries and multi-window/panel cleanup paths to eliminate edge-case races and leftover state.`,
	"0.3.7": `<!-- lang:zh-Hans -->
### 文档预览与界面体验
- **Word / PPT 预览升级**：全面提升 Word 与 PPT 预览排版保真度（主题色、样式、合并表格、图形与分页），长文档支持按视口懒渲染。
- **已归档聊天分组折叠**：「设置 › 已归档」支持按项目分组折叠与滚动贴顶标题栏，便于浏览大量历史会话。
- **外观体系与插件宿主整合**：移除旧版内置换肤工坊，统一收敛至新版外观底座（含全通道 WCAG 对比度校验、冷启动快照与壁纸协调），并完成主壳组合根收敛与插件五宿主拆分。
- **内置浏览器细节优化**：修复内置浏览器地址栏聚焦同步问题，补齐缩放按钮无障碍标签。

### 对话稳定性与定时任务修复
- **插话与撤销发送防丢**：修复外部引擎已受理插话在本地保存失败后重开消失或残留队列复活的问题，启动与重开会话自动原子对账恢复；修复文件撤销期间发送消息丢失草稿与队首任务的问题。
- **首轮停止与草稿隔离**：修复新对话首轮绑定会话时停止卡在生成中或失效接管迟发的问题；修复清空独立会话窗输入后残留草稿冲掉下次发送的问题；收紧发送时面板与浏览器上下文脱敏。
- **定时任务与配置迁移**：定时任务绑定单次执行代次，防止同会话追问覆盖调度结果并修复误报运行态；延后清理旧版插件设置，避免启动中断或部分失败导致配置丢失。
- **并发与同步修复**：修复目录变更时的 MCP 同步竞态、侧聊默认模型并发回写与删除会话时的冗余派发。

<!-- lang:en -->
### Document Preview & UI Experience
- **Word & PPT preview upgrades**: Improved layout fidelity for Word and PowerPoint previews (theme colors, styles, merged tables, shapes, and pagination) with viewport-based lazy rendering for long documents.
- **Collapsible archived groups**: Added per-project collapsible groups and sticky headers in **Settings › Archived** for easier browsing.
- **Unified appearance & plugin hosts**: Replaced the legacy built-in Skin Studio with a streamlined appearance core (WCAG contrast checks, cold-start snapshots, and wallpaper coordination), and split the shell into focused plugin hosts.
- **In-app browser polish**: Fixed address-bar focus synchronization and added accessibility labels for zoom buttons.

### Chat Stability & Scheduled Tasks
- **Protected steered messages & undo sends**: Preserved external-engine accepted steer messages when local persistence fails and reconciled them on startup or reopen; fixed losing drafts or queued head items while reverting files.
- **First-turn stop & draft isolation**: Fixed stopping during first-turn session binding getting stuck or firing stale handoffs; fixed cleared detached-window inputs being overwritten by stale drafts; tightened panel and browser context redaction on send.
- **Scheduled tasks & settings migration**: Bound each scheduled run to a single execution generation so follow-up messages never overwrite run results, fixed stale running states, and deferred legacy plugin-setting cleanup to prevent config loss.
- **Concurrency fixes**: Resolved MCP sync races on directory changes, concurrent default-model writes in side chat, and redundant dispatches when deleting sessions.`,
	"0.3.6": `<!-- lang:zh-Hans -->
### 阅读排版与 Markdown 渲染
- **新增「设置 › 阅读排版」**：内置通透（默认）、清雅、纯净、紧凑与自定义 5 套预设，支持实时浅/深与三场景预览、拖动草稿预览及折叠进阶参数。
- **全站统一排版与暖底保护**：统一接入对话、文档、气泡、思考区与更新日志；暖色皮肤行内代码按前景柔化并保障 >= 4.5:1 合成对比度。
- **代码块风格与外观收口**：支持顶栏卡片、悬浮极简、无框轻底、终端风格及空语言藏顶栏；「外观」页收口行内代码项并保留快捷入口。
- **换肤工坊与 AI 提示词**：皮肤清单新增可选 markdown 排版建议字段，补齐代码合成对比度校验、12 套内置皮肤微调与 AI 换肤提示词升级。

### 交互修复
- **更新浮层防误触**：下载中与已暂停态左侧按钮改为轻权重「关闭」，仅收起浮层不中断下载；取消下载保留在「设置 › 关于」与更新弹窗。
- **修复新发消息按钮消失**：新发用户消息落盘回填序号后，撤销、编辑与分支操作按钮原地响应式出现，不再需要切换会话或重启。

<!-- lang:en -->
### Reading & Markdown Typography
- **Reading & Typography settings**: Added 5 presets (Airy, Crisp, Minimal, Compact, Custom) with live preview, draft dragging, and advanced controls.
- **Unified rendering & contrast guard**: Unified chat, docs, bubbles, thinking, and release notes with warm-canvas tint softening and >= 4.5:1 contrast.
- **Code block styles & Appearance**: Added Card, Floating, Borderless, and Terminal styles; moved inline code styling behind a shortcut in Appearance.
- **Skin Studio & AI prompts**: Added optional markdown suggestions in skin manifests, code-token contrast checks, preset tuning, and updated AI prompts.

### Interaction Fixes
- **Safer update popover**: Changed Downloading/Paused popover cancel to a subtle Close button that keeps downloads running; cancel stays in About/dialog.
- **New message actions fix**: Revert, edit, and fork buttons now mount reactively after a newly sent user message persists its sequence number.`,
	"0.3.5": `<!-- lang:zh-Hans -->
### 更新胶囊与顶栏布局优化
- **自然宽度与紧凑文案**：取消顶栏更新胶囊的固定底宽，改为由图标与文字自然撑开并保持右缘贴齐；下载态文案升级为「下载中 65%」，搭配等宽数字彻底消除左右大片空白与刷新抖动。
- **右侧面板展开跟随主区**：macOS 下展开或拖拽右侧面板时，更新胶囊平滑跟随主对话区顶行最右端并停在竖直分隔线紧左侧，完整释放面板标签栏空间；面板最大化时自动回落至右上角开关紧左侧，布局变化时自动收起已展开浮层且不再误触发重开冷却。

### SSH 主机导入修复
- **修复导入本机 ~/.ssh/config 无反应**：修复结构化导入误跳过无明文密码主机（auto / key / agent）与漏传认证方式、私钥路径、口令及跳板机字段的问题，并补齐公式注入校验。
- **完善反馈与清理重复按钮**：接通宿主 Toast 提示与防连点状态，导入成功、无新主机、跳过或报错均给出清晰反馈（同步修复工作区错误未渲染的问题）；移除 SSH 侧栏空状态中多余的第二个「导入本机 ~/.ssh/config」按钮。

<!-- lang:en -->
### Update Pill & Top-Bar Polish
- **Natural width & compact copy**: Removed the fixed minimum width on the header update pill so it hugs its icon and text cleanly while staying right-aligned. Downloading now reads **Updating 65%** with tabular numerals, eliminating excess blank padding and jitter.
- **Follows main stage when panel opens**: On macOS, opening or resizing the right panel keeps the pill anchored to the trailing edge of the main chat top bar right beside the vertical divider, freeing panel tab space. Maximizing moves it back beside the toggle button, and open popovers dismiss without reopen cooldown.

### SSH Config Import Fixes
- **Fixed silent ~/.ssh/config import**: Stopped skipping passwordless hosts (auto / key / agent) during structured import, preserved auth type, key path, passphrase, and jump host fields, and extended formula-injection checks.
- **Clear feedback & cleaner empty state**: Wired toast feedback and double-click guards for import success, empty/skipped results, and errors (surfacing previously hidden workspace errors), and removed the duplicate **Import local ~/.ssh/config** button from the empty sidebar state.`,
	"0.3.4": `<!-- lang:zh-Hans -->
### 插件运行与外部引擎升级
- **单轨受控启动与干净升级**：外部插件统一收口至受控启动链路，按插件短名命名运行副本并自动清理升级遗留旧文件；模型目录改为首次安装拉取后按需手动刷新，避免后台反复探测。
- **外部引擎续聊与生命周期加固**：续聊时精准补发未受理的用户消息与附件且不重复生成气泡，隔离告警事件避免干扰续跑判断；完善插件启停、页面关闭与设备服务回收隔离，修复插件详情页首次打开配置与引擎区不刷新问题。

### 阅读排版与日常修复
- **全宽代码块顶栏与全套皮肤对比度**：优化行内代码胶囊比例、全宽代码块轻顶栏及全部内置皮肤字色对比度；精简「设置 › 关于」页，移除冗余运行环境展示项。
- **定时任务与内置浏览器修复**：统一定时任务调度规则与周期锚点，批量核对会话存在性并消除重复刷新；修复 macOS Chrome v124+ 未分区 Cookie 误判为分区导致同步为 0 的问题。

<!-- lang:en -->
### Plugin Runtime & External Engines
- **Unified controlled launch & clean upgrades**: Consolidated external plugins onto a single controlled launch path with short-name staging binaries and automatic stale-copy cleanup; engine model catalogs now load on first install and refresh manually on demand.
- **Resilient continuation & lifecycle isolation**: Continuation accurately replays unaccepted user prompts and attachments without duplicating bubbles while isolating warning events; hardened plugin/view/device teardown isolation and fixed external plugin detail tabs not refreshing on first open.

### Typography & Everyday Fixes
- **Full-width code block headers & skin contrast**: Refined inline code capsule proportions, full-width code block top bars, and text contrast across all built-in skins; simplified **Settings › About** by removing redundant runtime environment rows.
- **Scheduled tasks & in-app browser fixes**: Unified scheduled task rules and period anchors with batched session existence checks to eliminate redundant refreshes; fixed macOS Chrome v124+ unpartitioned cookies being misclassified as partitioned and syncing zero entries.`,
	"0.3.3": `<!-- lang:zh-Hans -->
### 更新交互与视觉精简
- **唯一更新入口**：移除侧栏左下角重复的「应用更新」圆钮，统一收敛至顶栏右上角更新胶囊与「设置 › 关于」。
- **胶囊稳宽与点击弹出**：取消按压缩放与悬停自动弹浮层，改为悬停柔和反馈与原生提示气泡、点击展开浮层（点下载后自动收起）；同语言同版本五态恒定宽度，数字刷新零抖动。
- **极简浮层与单行排版**：去除重复标题与冗余灰底横条，保留顶行版本演进与右齐「查看更新日志」；下载/暂停态采用细进度条与严格单行紧凑进度及操作按钮，长数字亦不换行。
- **顶栏防遮挡与深色对比度**：全平台顶栏加装外层裁剪护栏，消除分屏与面板展开下的双倍留白；优化双主题全态胶囊混色与深色进度条底槽，确保全态清晰易读。

### 发版流水线与下载指引
- **六平台 CI/CD 提速**：拆分轻量规划节点让三端打包与校验并行，macOS 双架构统一使用 Apple Silicon 运行器并复用预编译差分工具，移除冗余 zip 包并并行生成 DMG 与 OTA 产物。
- **新版 Release 下载指南**：按实际产物动态生成中英直链下载表、真实文件体积、系统架构识别方法与独立双语更新日志，同时保持 OTA 清单文案纯净。

<!-- lang:en -->
### Update UI & Visual Polish
- **Single update entry**: Removed the duplicate bottom-left sidebar update button, keeping the top-right update pill and **Settings › About** as the only entry points.
- **Stable-width pill & click-to-open**: Removed press scaling and hover-triggered popovers; hovering shows subtle tint feedback and a native tooltip while clicking toggles the popover (auto-closing on download). Width stays locked across all five states with tabular numerals.
- **Minimal single-line popover**: Dropped the redundant heading and gray banner, aligning **Release notes** flush with actions below. Downloading and paused states use a slim bar above a strict single-line transfer summary and buttons with zero wrapping.
- **Top-bar clipping & dark contrast**: Added structural clipping across macOS, Windows, and Linux headers, fixed double right padding in split/panel views, and tuned Oklab pill colors plus dark progress tracks for clear contrast across every state.

### Release Pipeline & Download Guide
- **Faster 6-platform CI/CD**: Split a lightweight plan job so builds run in parallel with verification, moved both macOS architectures to Apple Silicon runners with a prebuilt delta tool, removed redundant zip archives, and parallelized DMG and OTA generation.
- **Dynamic Release download guide**: Renders bilingual direct-download tables with verified file sizes, OS architecture tips, and split changelogs from actual artifacts while keeping OTA manifest notes clean.`,
	"0.3.2": `<!-- lang:zh-Hans -->
### 在线更新体验升级
- **顶栏更新胶囊与实时进度浮层**：下载态精简为轻量进度底槽与实时百分比（如 ` + "`42%`" + `），鼠标悬停胶囊即刻展开进度浮层，跨入浮层平滑保活不闪关；点击可固定展开以便暂停、继续或查看更新日志。
- **统一「重启后更新」与二次确认保护**：更新就绪后全站入口统一展示「重启后更新」，点击前必须经过二次确认弹窗；若检测到正在运行的 AI 对话、后台任务或活跃终端，会醒目提醒避免误中断。
- **标准 Markdown 更新日志**：独立更新弹窗与「设置 › 关于」页面全面升级为原生 Markdown 渲染，支持小标题、加粗、列表、行内代码与外链点击，并同步推送完整双语更新说明。

### 网络与细节优化
- **系统代理与弱网自愈**：OTA 检查与下载自动继承 macOS / Windows 系统代理设置，遇瞬时网络波动或失效代理时自动重试与安全直连回落；底层超时及网络报错统一转为清晰友好的中文提示。
- **设置页去重**：修复「设置 › 关于」检查更新时左侧版本号与右侧按钮同时显示「检查中」的重复提示。

<!-- lang:en -->
### Update Experience Upgrades
- **Top-bar update pill & live hover progress**: Downloading now shows a compact progress fill with live percentage (e.g. ` + "`42%`" + `). Hovering the pill smoothly opens the progress popover with a hover bridge so moving into the popover never flickers closed; clicking pins it for pause, resume, or changelog access.
- **Unified "Restart to Update" with confirmation guard**: Ready-to-apply actions across the app now consistently say **Restart to Update** and always ask for confirmation first, warning clearly when an active AI turn, background job, or live terminal is running.
- **Native Markdown release notes**: Both the standalone update dialog and **Settings › About** now render release notes with Plume's native Markdown engine (headings, bold, lists, inline code, and clickable links), backed by full bilingual release notes in OTA manifests.

### Networking & Polish
- **System proxy & resilient retries**: OTA manifest checks and downloads automatically follow macOS / Windows system proxy settings, retry transient failures, and safely fall back to direct connections when a stale proxy fails, while translating raw network/timeout errors into clear user-friendly messages.
- **About page cleanup**: Removed the duplicate "Checking for updates..." subtitle next to the version label while the button already indicates progress.`,
	"0.3.1": `<!-- lang:zh-Hans -->
- 跨平台 OTA 二进制增量更新与顶栏极简更新胶囊：macOS / Windows / Linux 全端接入 Ed25519 验签差分更新、断点续传与失败自动降级全量包，主窗口顶栏新增克制主题色更新胶囊与 320px 轻浮层（覆盖发现新版本、实时进度底槽、暂停/继续、失败一键重试与重启应用全态）。
- SSH 远程主机管理生产级升级：支持一键导入本机 ~/.ssh/config、四类认证与跳板机测试连接、双端 ssh-agent 与保活终端、SFTP 增强传输与 AI 运维助手 ssh_connect 闭环体验。
- 「自定义侧栏导航」浮层重做：取消静息态杂乱操作图标，升级为原位三区原生指针拖拽排序（顶部固定 / 快捷入口 / 更多）与键盘微调，并打磨全站深色柔和 Tooltip。
- 嵌入式审批/问答卡、流式特效崩溃与 Windows 沙箱加固：根治嵌入式窄侧栏多行审批/问答卡高度自激震荡跳动，修复 Pixel trail / Decode 流式文字特效遇 Markdown 标题时的主线程崩溃并新增 crash.log 崩溃堆栈落盘，完善 Windows 沙箱与完全访问免打扰体验。

<!-- lang:en -->
- Cross-platform signed delta OTA & header update pill: Ed25519-verified binary delta patching, resumable HTTP Range downloads, automatic full-archive fallback, and a restrained top-bar update pill with a 320px popover (available, live progress fill, pause/resume, error retry, and relaunch).
- Production-grade SSH host management: one-click ~/.ssh/config import, four auth modes with jump-host connection testing, cross-platform ssh-agent & keepalive terminals, SFTP enhancements, and AI ops assistant ssh_connect integration.
- Redesigned "Customize Sidebar" popover: clean idle rows without button clutter, native three-zone drag-and-drop reordering (Pinned / Shortcuts / More) with keyboard controls, and refined dark-surface tooltips.
- Stability & Windows sandbox hardening: eliminated approval/ask card height ping-pong in embedded child panes, fixed main-thread crash when rendering headings with Pixel trail / Decode stream effects plus crash.log persistence, and hardened Windows sandbox & Full Access workflows.`,
	"0.3.0": `<!-- lang:zh-Hans -->
- 全站滑块丝滑重构与全新「设置 › 交互动效」页：拖动滑块按像素连续跟手且拖动期零落盘，默认升级为原位零跳动的「清透」统一动效方案（内置清透/轻息/聚焦/瞬切 + 自定义），内置可互动微型工作台并支持皮肤插件声明推荐动效。
- 插件安全执行与多引擎协作升级：新增可信来源插件直跑授信与宿主统一权限裁决，补齐直跑登录环境、Plan 同会话续跑与协作模型覆盖，消除外部插件超限自激卡死并优化引擎目录缓存。
- 切页与阅读体验全面打磨：重设计骨架屏五态宽限交接与跨切页视图缓存，优化助手回复 Markdown 段落、标题、行内代码与表格排版，修正系统深色与自定义深色外圈层次。
- 对话流与浮层交互修复：优化浮动审批卡为纯浮层、消除空辅助槽虚占高与流式跟底滑行重置、修复灯箱左右切图重影与贴底展开折叠块标题跳动。

<!-- lang:en -->
- Silky sliders & new "Settings › Interaction Motion" page: pixel-smooth slider dragging with zero disk writes mid-drag, unified zero-jump "Clear" default motion preset (Clear / Breathe / Focus / Instant + Custom), live interactive mini-workspace preview, and declarative motion suggestions for skin plugins.
- Plugin trust & multi-engine collaboration upgrades: trusted direct-execution approval with unified host permission governance, direct-run login environment support, same-session Plan continuation, collab model overrides, runaway plugin loop protection, and optimized engine catalog caching.
- Smoother navigation & reading typography: redesigned five-state skeleton handoff with cross-page view caching, refined Markdown paragraph/heading/inline-code/table styling, and calibrated light/dark outer chrome contrast.
- Chat stream & overlay fixes: pure-overlay floating approval cards, eliminated empty auxiliary strip gap and follow-scroll animation resets, fixed lightbox slide ghosting and bottom-anchored collapsible header jumps.`,
	"0.2.0": `<!-- lang:zh-Hans -->
- 全新插件市场 Arc UI 体验：垂直三段式画廊卡片、全链路原生骨架屏 180ms 交叉淡出、浅色全圆角胶囊连体按钮组与展开式搜索推荐面板，支持重进页面静默增量刷新。
- 全内置能力升级为纯契约原生视图：拉取请求、定时任务、SSH 终端主机、内置浏览器、Web 预览、工作树、代码审查与父子会话协作全面接入统一微内核。
- 修复内置浏览器 about:blank 占位覆写、SPA 登录后地址栏不更新、窄分栏视口缩放闪跳及受阻审批横幅文案错误/重复堆叠/不自动清理问题。
- 全面加固弹窗与浮层暗幕防穿透护盾，根治 Windows 10 及全平台下弹窗、侧栏抽屉、看图器工具栏、Toast 与环境卡片点空白误关闭问题。

<!-- lang:en -->
- Redesigned Marketplace with Arc UI: three-band gallery cards, native 180ms cross-fade skeletons, pill button groups, expanding search with live suggestions, and silent incremental revalidation.
- Pure-contract native views across built-in plugins: pull requests, scheduled tasks, SSH terminals, in-app browser, web preview, worktrees, code review, and multi-session collaboration.
- Fixed in-app browser about:blank overwrites, stale SPA URL bars after login, narrow-pane viewport flicker, and approval banner messaging, deduplication, and auto-cleanup.
- Hardened backdrop click-through shields across modals, settings, sidebar drawer, lightbox toolbars, toasts, and floating environment cards on Windows 10 and all desktop platforms.`,
	"0.1.0": `<!-- lang:zh-Hans -->
- 原生 Go/MyGo 桌面界面，支持浅色与深色主题独立配色、自定义强调色与代码外观调节。
- 接入多模型供应商与 Magpie 双向网关管理，支持本地加密凭据存储与实时连接测速。
- 新增扩展中心（技能、MCP 连接器、OAuth 登录与取消、插件 .mcp.json 变量配置）与长期记忆自动整理。
- 内置应用内增量检查更新、下载进度反馈与独立更新对话窗口。

<!-- lang:en -->
- Native Go/MyGo desktop UI with independent light and dark theme presets, custom accents, and code typography controls.
- Multi-provider model management and bidirectional Magpie gateway editing with encrypted local credentials and connection tests.
- Extensions hub featuring skills, MCP connectors (including OAuth cancel and plugin .mcp.json variable slots), and automatic memory summarization.
- Built-in update checker with live download progress and a standalone update dialog.`,
}
