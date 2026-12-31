// release_notes.go 提供当前版本更新日志的嵌入式双语读取与按界面语言（zh-Hans / en）切分能力。
package ota

import (
	"regexp"
	"strings"
	"unicode"
)

const (
	LocaleZhHans = "zh-Hans"
	LocaleEn     = "en"
)

// embeddedReleaseNotes 按版本号（不含前导 v）保存应用内置双语更新说明，供关于页与更新弹窗常驻展示。
var embeddedReleaseNotes = map[string]string{
	"0.3.26": `<!-- lang:zh-Hans -->
### 智能界面能画三维了
- **火箭飞在地球上空**：火箭、尾焰和星空换成有光影的三维画面，按住拖动就能换角度看。
- **能画黑洞**：光线绕着它弯曲、吸积盘一边亮一边暗，都按物理规律算出来，同样可以拖动着看。
- **分子、晶体和轨道立体呈现**：小球有光照和前后遮挡，拖动就能转着看；让它讲甲烷、DNA 或食盐的结构试试。

### 小狐狸准时登场，也会打盹
- **第一次打开 Plume，能看到小狐狸开场了**：以前在一些 Mac 上刚要播就被打断，直接进了应用。Windows 也会播；较老的显卡第一次打开要在后台准备一会儿，小狐狸到第二次打开才登场。
- **没人理它就睡着**：一分钟没有操作，小狐狸会睡着，画面停下来，占用的内存随之降低；动一下鼠标或打字，它就醒。

### 主对话一停，子智能体跟着停
- **暂停主对话会一起停下它派出的子智能体**：排队的不再启动，正在跑的显示「停止中」，直到真正停下；侧边聊天不受影响。
- **停下的子智能体可以原地继续**：在它的窗格里点「接着跑」就行，不用重新派一个。

### 输入更干净
- **粘贴网页文字不再跑到中间**：从网页复制一句标题，粘进来就是普通文字，不带居中和加粗；整篇内容里的标题、列表和重点照样保留。
- **全选删除就是清空**：删光后光标回到开头，不会剩下圆点或居中的空行。

### Windows 更顺
- **第一次显示动态画面更快**：天气、三维这类画面的准备工作提前做好、随安装包带上，不用再等它在你的电脑上现做。

<!-- lang:en -->
### Intelligent UI Goes 3D
- **Rockets fly above the Earth**: The rocket, its flame, and the stars are now a lit 3D scene. Drag to look from another angle.
- **Black holes**: Light bends around the hole and one side of the disk glows brighter, both computed from the physics. Drag to look around it.
- **Molecules, crystals, and orbits in depth**: Balls are lit and hide what is behind them, and you can drag to turn them. Try asking about methane, DNA, or table salt.

### The Fox Shows Up on Time, and Naps
- **The fox intro now plays the first time you open Plume**: On some Macs it was cut off just as it started, and the app opened straight away. It plays on Windows too. Older graphics cards need a moment to get ready in the background, so there the fox makes its entrance the second time you open Plume.
- **It falls asleep when left alone**: After a minute without activity the fox dozes off and the picture stops moving, which lowers memory use. Move the mouse or type to wake it.

### Stopping a Chat Stops Its Subagents
- **Pausing the main chat also stops the subagents it started**: Queued ones no longer start, and running ones show "Stopping" until they really have. Side chats are not affected.
- **Continue a stopped subagent in place**: Choose Continue in its pane to pick up where it left off instead of starting a new one.

### Cleaner Typing
- **Text pasted from web pages stays put**: A headline copied from a page now comes in as plain text, without its centering or bold. Headings, lists, and emphasis in longer content are still kept.
- **Select all and delete really clears the box**: The cursor returns to the start, with no leftover bullet or centered line.

### Smoother on Windows
- **Moving visuals appear sooner the first time**: The preparation for weather, 3D, and similar visuals now ships with the installer instead of being done on your computer.`,
	"0.3.25": `<!-- lang:zh-Hans -->
### 流程图边写边画，长图也能看全
- **流程图跟着回答一步步画出来**：模型每写完一行就往下画一步，不再先冒出一屏源码、再突然换成一张大图；写完就停在原处，页面不会跳走。状态图也一样。
- **其他图写完再展开**：时序图、饼图等途中只显示一行「正在画图…」，写完后从上往下展开；还不支持的类型直接显示源码。
- **很长、很宽的图能完整显示**：以前图太大时只剩一块空白，高分屏上更容易遇到；现在会完整画出来，文字和线条保持清晰。
- **智能界面里的流程图从起点逐层画出**：不再先临时横排，再突然整体飞到新位置。

### 聊天内容搜得到，原地打转停得快
- **Cmd+K 能搜到聊过的内容**：输入两个字以上，结果里会多出「消息记录」，点一下就到那个对话（Windows / Linux 为 Ctrl+K）。
- **模型陷入重复输出时几秒内停下**：有些模型把内容一条条写成零碎的代码块，一直写到上限；现在会很快停下并提示，点「继续」就能接着做。反复改了又改回去、同一个错误来回出现时，也会提醒并停下。
- **「回到最新」显示生成状态**：对话还在回复时，按钮显示三点流动，鼠标移上去切回箭头。

### 规范和记忆直接改、边写边高亮
- **每个对话都有「规范」入口**：在环境卡片里可直接编辑「项目成员共用」和「仅自己」两套项目规范；没绑定项目的对话也能直接改全局规范，并在内置对话和外部引擎中生效。
- **按条管理记忆**：环境卡片新增「记忆」弹窗，支持单条查看、编辑、删除与恢复；设置里的记忆选项简化为一个开关。
- **Markdown 边写边高亮与预览**：规范、记忆和自定义指令支持实时高亮、回车续写列表，以及 Cmd+B 加粗、Cmd+I 斜体、Cmd+E 切换预览（Windows / Linux 为 Ctrl）。

### 更顺手，也更稳
- **聊天很多时侧栏更清爽**：没归到项目里的聊天默认先显示 20 条，点「展开显示」继续看。
- **用量统计切换筛选更快**：换时间和指标不用每次重新读取，自动刷新时也不会打断正在看的图表。
- **侧边聊天草稿和引文不再串味**：发送后或手动删掉的引文，切换标签页回来不会再冒出来；切走时草稿自动保存。
- **只读子智能体与内置浏览器修复**：修复探索、评审等只读角色正常交稿被拦截或误报的问题；内置浏览器操作不再卡住界面。
- **升级时会整理一次对话数据**：升级前自动备份；升级后这份数据不能再用旧版 Plume 打开。

<!-- lang:en -->
### Flowcharts Draw as They Are Written
- **Flowcharts grow with the reply**: Each finished line adds the next step, instead of showing a screen of source code and then swapping in one big picture. When the reply ends, the diagram simply stays where it is. State diagrams work the same way.
- **Other diagrams unfold once ready**: Sequence diagrams, pie charts, and others show a single "Drawing the diagram…" line, then open smoothly from top to bottom. Types that are not supported yet show their source from the start.
- **Very tall or wide diagrams now show in full**: Oversized diagrams used to leave a blank area, especially on high-resolution displays. They now render completely with sharp text and lines.
- **Intelligent UI flowcharts draw layer by layer**: Nodes no longer line up in a temporary row and then jump into place all at once.

### Search Your Chats, Stop Runaway Replies
- **Cmd+K now finds what was said**: Type two or more characters to see matching messages and jump straight to that chat (Ctrl+K on Windows and Linux).
- **Runaway replies stop within seconds**: Some models wrote endless fragments as separate code blocks until they hit the output limit. Plume now stops quickly and tells you; choose Continue to carry on. It also steps in when a model keeps undoing its own edits or hitting the same error.
- **Live indicator on Back to Latest**: Shows three flowing dots while a reply is streaming and switches back to an arrow on hover.

### Edit Rules & Memory with Live Markdown Highlighting
- **Rules in every chat**: Open Rules from the environment card to edit shared project rules and your personal project rules, or edit your global rules when a chat is not linked to a project. Both apply to built-in chats and external engines.
- **Manage memory item by item**: Open Memory from the environment card to view, edit, delete, or restore individual entries, while Memory settings are simplified to a single switch.
- **Live Markdown highlighting and preview**: Rules, memory, and custom instructions highlight as you type and continue lists on Enter. Use Cmd+B for bold, Cmd+I for italic, and Cmd+E to toggle preview (Ctrl on Windows and Linux).

### Smoother and More Reliable
- **A tidier sidebar for long chat lists**: Chats outside projects show the first 20, with Show more for the rest.
- **Faster usage filters**: Switching time ranges and metrics no longer rereads everything, and automatic refreshes no longer interrupt the chart you are viewing.
- **No more ghost quotes or lost drafts in side chats**: Sent or removed quotes no longer reappear after switching tabs, and drafts are saved when you leave a tab.
- **Read-only subagent and built-in browser fixes**: Read-only explore and review subagents no longer have their final handoff blocked or misreported, and built-in browser actions no longer stall the window.
- **One-time chat data upgrade**: Plume backs up your chat data automatically before upgrading it. After the upgrade, older versions of Plume can no longer open it.`,
	"0.3.24": `<!-- lang:zh-Hans -->
### 长流程图不再空白，失控输出及时停下
- **很长、很宽的流程图能完整显示**：以前图太大时只剩一块空白，高分屏上更容易遇到；现在会完整画出来，文字和线条保持清晰。
- **模型陷入重复输出时几秒内停下**：有些模型不去执行操作，而是把内容一条条写成零碎的代码块，一直写到上限；现在会很快停下并提示，点「继续」就能接着做，零碎内容也不会留在对话里影响后面的回答。

### 规范和记忆直接改、边写边高亮
- **每个对话都有「规范」入口**：在环境卡片里可直接编辑「项目成员共用」和「仅自己」两套项目规范；没绑定项目的对话也能直接改全局规范，并在内置对话和外部引擎中生效。未保存切换会先确认，文件在外部改过时不会误覆盖。
- **按条管理记忆**：环境卡片新增「记忆」弹窗，支持单条查看、编辑、删除与恢复；设置里的记忆选项简化为一个开关。
- **Markdown 边写边高亮与预览**：规范、记忆和设置里的自定义指令支持实时高亮、回车续写列表，以及 Cmd+B 加粗、Cmd+I 斜体（Windows / Linux 为 Ctrl）；规范弹窗和设置页可一键或按 Cmd+E（Ctrl+E）切换预览，切回保留光标和撤销记录。

### 流程图和对话更顺眼
- **流程图从起点逐层画出**：生成途中只显示一行提示，写完后按连线逐层淡入、画布高度随进度自然展开，不再先临时横排再突然整体飞位。
- **「回到最新」显示生成状态**：对话还在回复时，按钮显示三点流动，鼠标移上去切回箭头。

### 协作、侧边聊天与稳定性修复
- **侧边聊天草稿和引文不再串味**：发送后或手动删掉的引文，切换标签页回来不会再重新冒出；切走时草稿自动保存，删掉侧聊会话会同步清理残留。
- **只读子智能体与会话恢复修复**：修复探索、评审等只读角色正常交稿被拦截或误报为「未完成的回报」的问题，并保留恢复会话时的思考深度设置。
- **浏览器、安全与底层稳定性**：内置浏览器操作改为异步避免界面卡顿，修复副窗灯箱与文件确认弹窗问题，加固工作区软链写入防护，并升级底层界面框架。

<!-- lang:en -->
### Large Flowcharts Render Fully, Runaway Output Stops Early
- **Very tall or wide flowcharts now show in full**: Oversized diagrams used to leave a blank area, especially on high-resolution displays. They now render completely with sharp text and lines.
- **Runaway replies stop within seconds**: Some models wrote endless fragments as separate code blocks instead of running the action, until they hit the output limit. Plume now stops quickly and tells you; choose Continue to carry on, and the fragments no longer stay in the chat to affect later answers.

### Edit Rules & Memory with Live Markdown Highlighting
- **Rules in every chat**: Open Rules from the environment card to edit shared project rules and your personal project rules, or edit your global rules when a chat is not linked to a project. Both apply to built-in chats and external engines, with confirmation before discarding unsaved edits and protection against overwriting external file changes.
- **Manage memory item by item**: Open Memory from the environment card to view, edit, delete, or restore individual memory entries, while Memory settings are simplified to a single switch.
- **Live Markdown highlighting and preview**: Rules, memory, and custom instructions highlight Markdown as you type, continue lists on Enter, and support Cmd+B / Cmd+I (Ctrl on Windows and Linux) for bold and italic. Toggle preview from the toolbar or with Cmd+E (Ctrl+E) while keeping your cursor and undo history.

### Smoother Flowcharts and Chat Navigation
- **Flowcharts draw layer by layer from the start**: Shows a single status line while generating, then fades in nodes and edges in order as the canvas grows smoothly instead of laying nodes out flat and jumping all at once.
- **Live indicator on Back to Latest**: Shows three flowing dots while a reply is streaming and switches back to an arrow on hover.

### Collaboration, Side Chat & Stability Fixes
- **No more ghost quotes or lost drafts in side chats**: Sent or removed quotes no longer reappear after switching tabs, drafts save cleanly when leaving a tab, and deleting a side chat clears its leftover state.
- **Read-only subagent & session resume fixes**: Fixed read-only explore/review subagents having their final handoff blocked or misreported as incomplete, and preserved thinking effort when resuming a session.
- **Browser, security & runtime polish**: Made built-in browser host actions asynchronous to prevent UI stalls, fixed detached-window lightboxes and file approval dialogs, hardened workspace symlink write checks, and updated the underlying UI framework.`,
	"0.3.23": `<!-- lang:zh-Hans -->
### 规范和记忆直接改、边写边高亮
- **每个对话都有「规范」入口**：在环境卡片里可直接编辑「项目成员共用」和「仅自己」两套项目规范；没绑定项目的对话也能直接改全局规范，并在内置对话和外部引擎中生效。未保存切换会先确认，文件在外部改过时不会误覆盖。
- **按条管理记忆**：环境卡片新增「记忆」弹窗，支持单条查看、编辑、删除与恢复；设置里的记忆选项简化为一个开关。
- **Markdown 边写边高亮与预览**：规范、记忆和设置里的自定义指令支持实时高亮、回车续写列表，以及 Cmd+B 加粗、Cmd+I 斜体（Windows / Linux 为 Ctrl）；规范弹窗和设置页可一键或按 Cmd+E（Ctrl+E）切换预览，切回保留光标和撤销记录。

### 流程图和对话更顺眼
- **流程图从起点逐层画出**：生成途中只显示一行提示，写完后按连线逐层淡入、画布高度随进度自然展开，不再先临时横排再突然整体飞位。
- **「回到最新」显示生成状态**：对话还在回复时，按钮显示三点流动，鼠标移上去切回箭头。

### 协作、侧边聊天与稳定性修复
- **侧边聊天草稿和引文不再串味**：发送后或手动删掉的引文，切换标签页回来不会再重新冒出；切走时草稿自动保存，删掉侧聊会话会同步清理残留。
- **只读子智能体与会话恢复修复**：修复探索、评审等只读角色正常交稿被拦截或误报为「未完成的回报」的问题，并保留恢复会话时的思考深度设置。
- **浏览器、安全与底层稳定性**：内置浏览器操作改为异步避免界面卡顿，修复副窗灯箱与文件确认弹窗问题，加固工作区软链写入防护，并升级底层界面框架。

<!-- lang:en -->
### Edit Rules & Memory with Live Markdown Highlighting
- **Rules in every chat**: Open Rules from the environment card to edit shared project rules and your personal project rules, or edit your global rules when a chat is not linked to a project. Both apply to built-in chats and external engines, with confirmation before discarding unsaved edits and protection against overwriting external file changes.
- **Manage memory item by item**: Open Memory from the environment card to view, edit, delete, or restore individual memory entries, while Memory settings are simplified to a single switch.
- **Live Markdown highlighting and preview**: Rules, memory, and custom instructions highlight Markdown as you type, continue lists on Enter, and support Cmd+B / Cmd+I (Ctrl on Windows and Linux) for bold and italic. Toggle preview from the toolbar or with Cmd+E (Ctrl+E) while keeping your cursor and undo history.

### Smoother Flowcharts and Chat Navigation
- **Flowcharts draw layer by layer from the start**: Shows a single status line while generating, then fades in nodes and edges in order as the canvas grows smoothly instead of laying nodes out flat and jumping all at once.
- **Live indicator on Back to Latest**: Shows three flowing dots while a reply is streaming and switches back to an arrow on hover.

### Collaboration, Side Chat & Stability Fixes
- **No more ghost quotes or lost drafts in side chats**: Sent or removed quotes no longer reappear after switching tabs, drafts save cleanly when leaving a tab, and deleting a side chat clears its leftover state.
- **Read-only subagent & session resume fixes**: Fixed read-only explore/review subagents having their final handoff blocked or misreported as incomplete, and preserved thinking effort when resuming a session.
- **Browser, security & runtime polish**: Made built-in browser host actions asynchronous to prevent UI stalls, fixed detached-window lightboxes and file approval dialogs, hardened workspace symlink write checks, and updated the underlying UI framework.`,
	"0.3.22": `<!-- lang:zh-Hans -->
### 会话链接点了就跳
- **刚打开的插件页也能跳**：插件页面还在加载时点会话链接，现在会直接打开对应的会话。之前可能没有反应。

### 预览表格更方便
- **能搜索**：预览表格时可以搜索单元格内容，在匹配结果之间前后跳转。
- **能复制单元格**：选中单元格就能看到完整内容，一键复制。
- **合并单元格显示正确**：合并过的单元格按原表的样子显示。

### v0.3.21 已经带上、当时没写的改动
- **Git 操作先确认**：在环境卡片里提交、推送或拉取前，会先说明要做什么，你确认后才执行。
- **侧边聊天能用外部引擎**：在侧边聊天和计划模式里使用外部引擎，不再被误拒。
- **表情符号正常显示**：模型在回复里用到的表情符号不会再被去掉。
- **插件可以调整回答风格**：拿到相应权限的插件能改写回答风格，安全规则始终不受影响。

<!-- lang:en -->
### Session Links Open Right Away
- **Works while a plugin page is still loading**: Clicking a session link just after opening a plugin page now takes you to that session. Before this fix, it could do nothing.

### Easier Spreadsheet Previews
- **Search**: Search cell contents in a spreadsheet preview and step through the matches.
- **Copy a cell**: Select a cell to see its full contents and copy it in one click.
- **Merged cells look right**: Merged cells now appear as they do in the original spreadsheet.

### Already in v0.3.21, Missing from Its Notes
- **Git actions ask first**: Committing, pushing, or pulling from the environment card now tells you what will happen and waits for you to confirm.
- **External engines in side chats**: External engines are no longer wrongly blocked in side chats and plan mode.
- **Emoji show up in replies**: Emoji the model uses in a reply are no longer removed.
- **Plugins can adjust the reply style**: Plugins with the right permission can change how replies are written. Safety rules always stay in place.`,
	"0.3.21": `<!-- lang:zh-Hans -->
### 修复拍档无法新建
- **重装后马上能用**：插件卸载后再装回来，不用重启 Plume 就能正常使用。之前会提示“is disabled”，新建不了拍档。

### 对话和输入更顺手
- **滚动条拖到底就停在底**：在长对话里来回拖动滚动条，位置不再漂移，拖到底部也不会弹回去。
- **提示气泡不再残留**：鼠标移开链接和文件图标后，提示会正常消失。
- **多行输入框不再溢出**：导入配置等固定高度的输入框，文字和滚动条都留在框内。

<!-- lang:en -->
### Fixed: Couldn't Create a Partner
- **Works right after reinstalling**: Plugins you uninstall and install again now work without restarting Plume. Before this fix, creating a partner could fail with an "is disabled" error.

### Smoother Chats and Input
- **The scrollbar stays where you drag it**: Dragging back and forth in a long chat no longer drifts, and it stays at the bottom when you reach it.
- **No more leftover tooltips**: Tooltips on links and file icons now go away when you move the pointer.
- **Multi-line fields stay in bounds**: Text and scrollbars no longer spill out of fixed-height fields, such as when importing a configuration.`,
	"0.3.20": `<!-- lang:zh-Hans -->
### 智能界面更好看、更跟手
- **图和练习融进回答**：函数图、几何图、天气、单词卡片、测验和流程图与正文同宽同底色，不再有多余的边框和按钮。复制图片、在侧栏打开等操作放进了右键菜单。
- **拖动时跟手**：拖动滑块，数字和图形同步变化，标注不再乱跳。
- **答完就有分数**：测验做完直接显示得分和解析；单词卡片带上了音标。
- **长对话更稳**：打开和滚动有很多图的对话时，画面不再跳动或闪烁。

### 小狐狸一直陪着你
- **对话里也在**：进入对话后，小狐狸会继续坐在输入框上，不再消失；需要你确认操作时，它会自己让开。
- **看不见时就休息**：被全屏面板盖住时，小狐狸会停下来，减少耗电。
- **重播首次启动动画更顺**：在 Mac 上从设置里重播时，会先关掉设置窗口。

### 拍档和节日氛围改为插件
- **需要的再装**：拍档和节日氛围不再内置。拍档可以在插件市场安装，节日氛围会稍后上架。
- **新建拍档更简单**：选个头像、起个名字，说一句希望它帮你做什么就行。在群里点一下头像就能叫它回复。
- **之前的内容都保留**：你建过的拍档和聊天记录仍在本机，装上拍档插件就能接着用。

### 插件能做更多
- **更多原生控件**：插件界面可以直接使用 Plume 的模型选择、会话确认卡片和侧边面板。

<!-- lang:en -->
### A Smoother, Better-Looking Intelligent UI
- **Figures and exercises blend into the reply**: Function plots, geometry, weather, word cards, quizzes, and flowcharts share the reply's width and background, without extra frames or buttons. Copy as image, open in the side panel, and more are in the right-click menu.
- **Dragging keeps up with you**: Numbers and figures change together as you drag, and labels no longer jump around.
- **Scores right after you answer**: Quizzes show your score and explanations as soon as you finish, and word cards now include pronunciation.
- **Steadier long chats**: Chats full of figures no longer jump or flicker when you open or scroll them.

### The Fox Stays with You
- **In your chats too**: The fox now stays on the composer after you enter a chat, and steps aside when Plume needs your approval.
- **Rests when out of sight**: The fox stops moving while a full-screen panel covers it, which saves power.
- **Smoother replay of the first-launch animation**: On a Mac, replaying it from Settings now closes the Settings window first.

### Partners and Festival Become Plugins
- **Install only what you need**: Partners and Festival are no longer built in. Get Partners from the plugin market; Festival will follow later.
- **Easier to create a partner**: Pick an avatar, give it a name, and say what you want help with. In a group, click an avatar to ask that partner.
- **Your content is kept**: The partners you created and their chats stay on your computer. Install the Partners plugin to pick up where you left off.

### Plugins Can Do More
- **More native controls**: Plugin pages can use Plume's own model picker, session approval cards, and side panels.`,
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
}

const defaultEmbeddedVersion = "0.3.25"

var (
	langCommentRe = regexp.MustCompile(`(?i)^\s*<!--\s*(?:lang\s*:\s*)?(zh(?:-hans|-cn|-sg)?|en(?:-[a-z]+)?)\s*-->\s*$`)
	langHeadingRe = regexp.MustCompile(`(?i)^\s*#{1,3}\s*(中文|简体中文|中文更新|更新内容|更新日志|更新说明|zh-hans|zh-cn|zh|english|changelog|what's changed(?:\s*\(en\))?|release notes(?:\s*\(en\))?|en-us|en)\s*$`)
)

// NormalizeReleaseLocale 将任意界面 locale 字符串归一化为 zh-Hans 或 en。
func NormalizeReleaseLocale(locale string) string {
	low := strings.ToLower(strings.TrimSpace(locale))
	if low == "" || strings.HasPrefix(low, "zh") {
		return LocaleZhHans
	}
	return LocaleEn
}

// CurrentVersionReleaseNotes 读取当前运行版本对应界面语言（zh-Hans / en）的单一权威内置更新说明。
func CurrentVersionReleaseNotes(version, locale string) string {
	cleanVer := strings.TrimPrefix(strings.TrimSpace(version), "v")
	raw := embeddedReleaseNotes[cleanVer]
	if raw == "" {
		raw = embeddedReleaseNotesHistory[cleanVer]
	}
	if raw == "" {
		raw = embeddedReleaseNotes[defaultEmbeddedVersion]
	}
	return SelectLocalizedNotes(raw, locale)
}

// SelectLocalizedNotes 按当前界面语言（zh-Hans / en）从双语更新日志中截选对应段落，
// 严格跳过围栏代码块内部的注释与分隔线；若输入为单语或无有效多语分段，原样返回修剪后的文本。
func SelectLocalizedNotes(raw, locale string) string {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if text == "" {
		return ""
	}
	want := NormalizeReleaseLocale(locale)

	if sec, ok := splitByLangMarkers(text, langCommentRe, want, 1); ok {
		return sec
	}
	if sec, ok := splitByLangMarkers(text, langHeadingRe, want, 2); ok {
		return sec
	}
	if sec, ok := splitByHorizontalRule(text, want); ok {
		return sec
	}
	return stripLangComments(text)
}

func toggleMarkdownFence(line string, inFence bool, fenceChar byte) (bool, byte) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "```") && !strings.HasPrefix(trimmed, "~~~") {
		return inFence, fenceChar
	}
	ch := trimmed[0]
	if !inFence {
		return true, ch
	}
	if ch == fenceChar {
		return false, 0
	}
	return inFence, fenceChar
}

func splitByLangMarkers(text string, re *regexp.Regexp, want string, minMarkers int) (string, bool) {
	lines := strings.Split(text, "\n")
	sections := map[string][]string{}
	curLang := ""
	found := 0
	inFence := false
	var fenceChar byte

	for _, line := range lines {
		nextFence, nextChar := toggleMarkdownFence(line, inFence, fenceChar)
		if nextFence != inFence {
			inFence, fenceChar = nextFence, nextChar
			if curLang != "" {
				sections[curLang] = append(sections[curLang], line)
			}
			continue
		}
		if !inFence {
			if m := re.FindStringSubmatch(line); len(m) >= 2 {
				curLang = classifyLangTag(m[1])
				found++
				continue
			}
		}
		if curLang != "" {
			sections[curLang] = append(sections[curLang], line)
		}
	}
	if found < minMarkers {
		return "", false
	}
	if picked := strings.TrimSpace(strings.Join(sections[want], "\n")); picked != "" {
		return picked, true
	}
	other := LocaleEn
	if want == LocaleEn {
		other = LocaleZhHans
	}
	if fallback := strings.TrimSpace(strings.Join(sections[other], "\n")); fallback != "" {
		return fallback, true
	}
	return "", false
}

func stripLangComments(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	var fenceChar byte
	for _, line := range lines {
		nextFence, nextChar := toggleMarkdownFence(line, inFence, fenceChar)
		if nextFence != inFence {
			inFence, fenceChar = nextFence, nextChar
			out = append(out, line)
			continue
		}
		if !inFence && langCommentRe.MatchString(line) {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func splitByHorizontalRule(text, want string) (string, bool) {
	lines := strings.Split(text, "\n")
	sepIdx := -1
	inFence := false
	var fenceChar byte
	for i, line := range lines {
		nextFence, nextChar := toggleMarkdownFence(line, inFence, fenceChar)
		if nextFence != inFence {
			inFence, fenceChar = nextFence, nextChar
			continue
		}
		if inFence {
			continue
		}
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
	if left == "" || right == "" {
		return "", false
	}
	leftCJK := containsCJK(left)
	rightCJK := containsCJK(right)
	if leftCJK == rightCJK {
		return "", false
	}
	if want == LocaleZhHans {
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

func classifyLangTag(tag string) string {
	low := strings.ToLower(strings.TrimSpace(tag))
	switch {
	case strings.HasPrefix(low, "zh"), low == "中文", low == "简体中文", low == "中文更新", low == "更新内容", low == "更新日志", low == "更新说明":
		return LocaleZhHans
	default:
		return LocaleEn
	}
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
