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
	"0.3.28": `<!-- lang:zh-Hans -->
### 外置语音朗读与单词卡发音
- **回复朗读跟读高亮与拖拽跳转**：安装外置语音插件后，在任意 AI 回复底栏点击朗读按钮即可边听边看；正文自动以双层羽化高亮跟随当前朗读语句与词组，并支持按住高亮拖拽跳转到任意句子或代码/表格概括处续播。
- **单词卡支持点播发音**：开启语音插件后，智能界面里的单词卡在正面音标旁与背面词头、例句右侧自动浮现克制的播放按钮；点击仅朗读或停止当前条目，不误翻卡，切卡自动停止；未启用语音插件时单词卡保持完全纯净。
- **输入框实时流式语音输入**：输入框右侧新增外置语音控件与快捷键入口，录音期间以实时声波圆钮反馈电平，支持在光标处以浅灰色流式呈现识别草稿并无缝定稿。

### 通用插件音频与交互扩展底座
- **新增 audio.io 原生音频能力**：为外部纯契约插件开放经能力网关鉴权的跨平台 PCM 播放、暂停/续播与 16kHz 麦克风采集通道，主应用保持零内置语音引擎。
- **扩展轻槽位与流式草稿契约**：回复底栏槽位支持按单条消息切换激活态、跟读高亮与短文本点播；输入框槽位支持右侧停靠、动态声波圆钮、收尾加载环与应用内快捷键；新增流式草稿预览宿主动作供外部输入类插件复用。

<!-- lang:en -->
### External Voice Read-Aloud & Flashcard Pronunciation
- **Synced read-aloud highlighting & scrub-to-seek**: With an external voice plugin enabled, click the speaker button under any AI reply to listen while reading. Plume follows the spoken sentence and phrase with soft dual-layer highlighting, and lets you drag the highlight to jump directly to another sentence or summary block.
- **On-demand flashcard pronunciation**: When a voice plugin is active, word cards show discreet speaker buttons beside the front phonetic transcription and beside the back word and example sentence. Clicking plays or stops without flipping the card, switching cards stops cleanly, and disabling the plugin keeps cards completely untouched.
- **Live streaming voice input in the composer**: A trailing voice control and shortcut let you dictate directly into the message box with a live audio-level meter circle, streaming light-gray draft preview at the cursor, and seamless final commit.

### General Plugin Audio & Slot Platform
- **New audio.io native audio capability**: Exposes capability-gated cross-platform PCM playback (with pause/resume) and 16kHz microphone capture for external plugins while keeping zero built-in TTS/STT logic in the core app.
- **Richer lightweight slots & streaming draft actions**: Reply action slots now support per-target active states, synced reading highlights, and short-text playback; composer slots add trailing placement, live meter circles, finalizing spinners, and in-app shortcuts; a new streaming draft preview host action serves external input plugins.`,
	"0.3.27": `<!-- lang:zh-Hans -->
### 画面画错了会自己重画
- **画不出来时自动更正**：模型写的图形有错时，Plume 会让它在同一次回答里改好再显示，不用你再说一遍；实在画不出来，只留一行提示和「重新画」。
- **对话里的网页一屏看得全**：图和按钮放在同一屏里，不用来回滚；页面颜色跟随深色和浅色主题。
- **动画没人看就停下**：天气和循环动画约 20 秒没人动会慢慢停住，鼠标移上去接着动，不再一直占着显卡。
- **小狐狸不挡事了**：它不再压住对话里的按钮；第一次开场时也不会盖住侧栏。

### 流程图和甘特图画得更准
- **甘特图按真实日期画**：任务的起止、先后依赖和时长都照你写的来，上面带时间轴。
- **常见写法都认得**：多种箭头、并列节点和嵌套分组都读得懂；认不出的写法直接显示源码，不再画一张错图。

### 批准少打扰，也更放心
- **可以记住「以后不再问」**：命令要离开保护范围时会先问你，批准卡用大白话写明记住的是哪条命令。
- **碰到密钥会先问**：命令要用你电脑上的密钥时先经你同意，比如走 SSH 的 git push，可以选「以后不再问」。定时任务里没这样记住过的会被拦下。
- **Windows 自动模式下，运行项目里的脚本前先问一次**，同样可以记住。
- **网页里点「允许一次」就能接着走**：同意后，刚才被拦的那一步重试就会放行，不用反复点。
- **Linux 上的命令也有保护了**：需要系统装有 bubblewrap，没装时会提示，并改为逐条询问。
- **单独设过权限的对话一直算数**：重启、分叉之后不会变宽松。
- **后台读网页不带你的登录状态**：模型自己去查资料时，不会用到你在内置浏览器里登录的账号。

### 多个任务一起跑更顺
- **子智能体的结果合在一起交回**：几个同时跑完时只接着回答一次；主对话正忙，也能在同一次回答里用上。
- **问你要不要另开会话时不再卡住**：输入框照常能用，重启后卡片还在，点了就自动接着做。

### 文档预览和模型读到的一致
- **Word**：多级编号、中文数字、公式和文本框后面的正文都能正确显示；模型也读得到章节编号，可以直接说「看第 3.2 节」。
- **表格**：日期、合并单元格和公式显示正确，订单号这类长数字不再变成科学计数法。
- **幻灯片**：图表的负数、旋转的组合图形和自定义形状按原样画。
- **PDF**：更多 PDF 能读出文字，不再缺字、逐字换行；读不了时会说明是要密码、不许复制还是文件损坏。

### 粘贴、搜索和右侧面板
- **粘贴很长的文字会收成一个小标签**：点开能预览和修改，也能展开成普通文字。
- **标题自动更新可以撤销**：对话聊到别处时标题会悄悄更新，不合适点「撤销」。
- **搜索先给最近的结果**：聊天很多时也很快；还没搜完会告诉你，不再误报没有。
- **Git 面板能只处理一小段改动**：可以单独暂存、撤回或丢弃其中一段；文件面板可以按文件名或内容搜索。
- **内置终端多了几项设置**：默认 Shell、光标样式、选中即复制等，在「设置 → 常规」里。
- **后台提示音**：窗口不在前面时，回复完成或等你批准会轻响一声；可以在设置里试听或关掉。
- **更省内存，长对话更流畅**：窗口藏起来时会释放不用的内容；回复输出和多个对话同时在后台跑时，占用更低。

### 记忆、撤回和浏览器
- **手写的记忆文件原样保留**：标题、段落和表格不会再被改写；改几个字，它还是原来那条。
- **撤回文件更稳**：内容没变的文件都能撤回；没有 Git 的文件夹会说明哪些改动退不回去。
- **网页操作更可靠**：能操作更多现代网页和富文本编辑框；中文、日文、韩文的老网站不再读出乱码。
- **Chrome 登录同步更稳**：偶尔失败会自己重试，不会让内置浏览器掉登录。

### 插件
- **安装更稳妥**：新版本先下载、校验好再替换旧版；确认框写明插件实际要用的权限。
- **密钥默认不给第三方插件**：插件和它启动的程序要用环境变量里的密钥时，会在安装时写明。
- **一个功能超时不再拖垮整个插件**。

### 更新
- **装不进去会先说**：没有权限写入安装位置时，下载前就会提示，并给出「去下载页」按钮。
- **Linux 关窗前会提醒**：还有任务在运行时，会先问你要不要退出。
- **Linux 更新不再误删文件**：只清理 Plume 自己留下的旧版备份。

<!-- lang:en -->
### Broken Visuals Redraw Themselves
- **Automatic correction**: When a visual the model wrote has a mistake, Plume has it fixed within the same reply, so you do not have to ask again. If it still cannot be drawn, you see one line and a Redraw button.
- **Web pages in chat fit on one screen**: The picture and its buttons stay together without scrolling, and colors follow your dark or light theme.
- **Animations rest when nobody is watching**: Weather and looping animations slow to a stop after about 20 seconds without activity and resume when you point at them, so they no longer keep the graphics card busy.
- **The fox stays out of the way**: It no longer covers buttons in the chat, and its intro no longer spills over the sidebar.

### More Accurate Flowcharts and Gantt Charts
- **Gantt charts use real dates**: Start and end dates, dependencies, and durations are drawn as written, with a time axis.
- **Common syntax is understood**: Plume now reads many arrow styles, parallel nodes, and nested groups. Anything it cannot read shows its source instead of a wrong picture.

### Fewer Interruptions, Safer Approvals
- **Choose "don't ask again"**: Plume asks before a command leaves the protected area, and the approval card says in plain words which command it will remember.
- **Keys are off limits until you agree**: A command that needs keys on your computer, such as git push over SSH, asks you first, and you can choose not to be asked again. Scheduled tasks are blocked from using keys unless you have done so.
- **Auto mode on Windows asks before running a project's scripts**: You can have it remember your answer.
- **Allow once now lets the step continue**: After you agree in the browser panel, the blocked step goes through on its next try, with no repeated clicks.
- **Commands on Linux are now protected too**: This needs bubblewrap on your system. Without it, Plume tells you and asks about each command.
- **Permissions set for one chat stay in place**: They no longer loosen after a restart or in a forked chat.
- **Background page reading does not use your sign-ins**: When the model looks something up by itself, it does not use accounts you signed in to in the built-in browser.

### Smoother with Several Tasks at Once
- **Subagent results arrive together**: When several finish at the same time, the main chat replies once. If it is busy, it can use the results in the same reply.
- **Offers to start a separate chat no longer hold things up**: The message box stays usable, the card survives a restart, and your choice is acted on right away.

### Document Previews Match What the Model Reads
- **Word**: Multilevel numbering, Chinese numerals, formulas, and text after text boxes now show correctly. The model sees section numbers too, so you can simply say "look at section 3.2".
- **Spreadsheets**: Dates, merged cells, and formulas show correctly, and long numbers such as order IDs no longer turn into scientific notation.
- **Slides**: Negative values in charts, rotated groups, and custom shapes are drawn as designed.
- **PDF**: Text can be read from more PDFs, without dropped characters or a line break after every letter. When a file cannot be read, Plume says whether it needs a password, does not allow copying, or is damaged.

### Pasting, Search, and Side Panels
- **Long pasted text folds into a small chip**: Open it to preview or edit, or unfold it back into plain text.
- **Undo automatic title updates**: When a chat moves on to something else its title updates quietly. Choose Undo if it does not fit.
- **Search shows recent results first**: It stays fast with many chats, and tells you when it has not finished instead of saying nothing was found.
- **Work with part of a change in the Git panel**: Stage, revert, or discard a single section. The Files panel can search by file name or by content.
- **New settings for the built-in terminal**: Default shell, cursor style, copy on select, and more, under Settings → General.
- **A soft sound in the background**: When Plume is not in front, it plays a quiet tone once a reply is done or needs your approval. Preview it or turn it off in Settings.
- **Less memory, smoother long chats**: Hiding the window frees what is not needed, and usage is lower while replies stream and while several chats run in the background.

### Memory, Undo, and Browser
- **Memory files you write by hand stay as written**: Headings, paragraphs, and tables are no longer rewritten, and small edits keep the same entry.
- **More reliable file undo**: Files whose content has not changed can always be reverted. In folders without Git, Plume explains which changes cannot be undone.
- **More reliable page control**: It works with more modern pages and rich text editors, and older Chinese, Japanese, and Korean sites no longer come out garbled.
- **Steadier Chrome sign-in sync**: Occasional failures are retried and no longer sign you out in the built-in browser.

### Plugins
- **Safer installs**: A new version is downloaded and checked before it replaces the old one, and the confirmation lists the permissions the plugin really uses.
- **Third-party plugins do not get your keys by default**: If a plugin, or a program it starts, needs a key from your environment variables, the install dialog says so.
- **One slow tool no longer takes the whole plugin down**.

### Updates
- **Know before you download**: If Plume cannot write to its install location, it tells you before downloading and offers a Download page button.
- **A reminder before closing on Linux**: If tasks are still running, Plume asks before it quits.
- **Linux updates no longer remove your files**: Only backups left by Plume itself are cleaned up.`,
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
}

const defaultEmbeddedVersion = "0.3.28"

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
