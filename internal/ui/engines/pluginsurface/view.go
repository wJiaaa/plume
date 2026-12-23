// view.go 定义内置原生插件视图的最终态 L2 统一视图输入契约 View（零 pluginapi 依赖）。
package pluginsurface

import (
	"encoding/json"
	"time"

	"github.com/egoist/mygo/ui"
)

// ViewCache 为同一插件实例跨切页卸载与重挂保留轻量只读 UI 快照，
// 生命周期归属宿主插件管理器，在插件停用、实例重启或宿主关闭时自动清空。
type ViewCache struct {
	Load func(key string) (any, bool)
	Save func(key string, value any)
}

// NewMemoryViewCache 构造主线程无锁内存快照缓存，供单测验证跨卸载重挂的切页复用行为。
func NewMemoryViewCache() *ViewCache {
	entries := map[string]any{}
	return &ViewCache{
		Load: func(key string) (any, bool) {
			v, ok := entries[key]
			return v, ok
		},
		Save: func(key string, value any) {
			if value == nil {
				delete(entries, key)
				return
			}
			entries[key] = value
		},
	}
}

// View 是宿主向内置原生插件视图传入的唯一只读展示与受控交互契约。
// 身份字段由宿主按已提交挂载填入，展示输入通过响应式 Reader 驱动且不触发重挂，
// 交互回调绑定当前挂载生命周期并在对应 UI 线程执行。
type View struct {
	// 身份
	PluginID           string
	SlotID             string
	SurfaceID          string
	InstanceGeneration string
	SessionID          string
	OwnerSessionID     string
	PaneID             string
	WindowID           string
	MountSeq           uint64
	TabID              int

	// 展示
	Width          ui.Reader[float32]
	Height         ui.Reader[float32]
	Shown          ui.Reader[bool]
	Popout         bool
	InitialContext json.RawMessage

	// 仅请求卡使用（非空时消费，严禁序列化跨进程）
	ExtraCount        func() int
	ExpiresAt         time.Time
	HostManagedMotion bool

	// 交互与跨切页只读缓存
	Call      func(method string, args json.RawMessage, done func(json.RawMessage, error))
	Subscribe func(receive func(topic string, payload json.RawMessage)) func()
	Gesture   func(actionID, targetID string) (string, error)
	Cache     *ViewCache
}

// NativeHost 是宿主给内置原生视图的通用能力：会话状态、嵌入会话的原生对话窗格、文本模型与模型菜单、
// 全局权限与工作区通用能力。准入边界：仅具备跨插件复用价值（≥ 2 插件）的通用能力进入此结构，
// 单插件专属资产与控件（如拍档动物头像）须留在各自视图包的 Deps 中由壳层单独注入。
// 会话相关的能力只认渲染该视图的插件自己拥有的独立会话（归属这个插件、没有父会话、未归档）。
// 全部在 UI 主线程调用；注明「响应式」的在响应式上下文里调用会随状态变化重算。字段为 nil 表示宿主不提供。
type NativeHost struct {
	// ── 会话状态与实时轨迹 ────────────────────────────────────────────────
	// Session 读会话的状态快照；响应式。会话不归本插件所有或不在内存里时返回零值。
	Session func(sessionID string) SessionInfo
	// Live 读会话这一轮的实时回复；响应式，流式输出时随之重算。
	Live func(sessionID string) SessionLive
	// Trace 读会话这一轮的执行轨迹：自己的待办、进行中的那一步、正在调用的工具与上下文压缩；响应式，随执行推进重算。
	Trace func(sessionID string) SessionTrace

	// ── 原生渲染原语与对话窗格控件 ────────────────────────────────────────
	// Chat 在当前容器内渲染会话的原生对话窗格，随所在节点卸载回收。
	Chat func(spec ChatSpec)
	// Models 列出可选的文本模型（不含生图模型），顺序与输入框的模型菜单一致；响应式。
	Models func() []ModelInfo
	// DefaultModel 返回默认文本模型的 ID，没有可用模型时为空串；响应式。
	DefaultModel func() string
	// ModelMenu 渲染原生模型菜单：一个触发按钮加弹出的模型列表。
	ModelMenu func(spec ModelMenuSpec)
	// AttachmentStrip 按主对话输入框附件条的样子画一排待发送的本机文件：图片出缩略图、点开看大图，其他文件点开照主对话打开，悬停露出单独的移除钮。
	AttachmentStrip func(spec AttachmentStripSpec)
	// ListRow 画一行与主对话会话列表同款的侧栏行（底色、状态点、标题、时间、悬停「更多」与右键菜单）；数据与菜单由插件给。
	ListRow func(spec ListRowSpec)
	// Markdown 用主对话正文的同一套 Markdown 渲染一段正文：代码块、文件链接、表格与图片都和主对话一致。
	Markdown func(spec MarkdownSpec)
	// BackToBottom 在消息流容器底部渲染与主对话同款的「回到底部」浮钮：离底够远才出现，点按后同样滑回底部。
	// 须放在包着滚动容器、可作为绝对定位参照的父节点里。
	BackToBottom func(spec BackToBottomSpec)
	// TurnTools 用主对话的工具卡片渲染会话里一轮的工具调用，随回复推进实时更新；会话不归本插件所有时不渲染。
	// from、to 是这一轮的起止时间（Unix 毫秒）：取开始时间落在窗内的那一轮，from 为 0 时取最后一轮，to 为 0 时不设上限。
	TurnTools func(key, sessionID string, from, to int64)
	// Attachments 按主对话用户气泡的附件样式渲染一组本机文件（绝对路径）：图片点开看大图，其它文件点开预览。
	Attachments func(key string, paths []string)
	// Requests 在当前容器里用主对话输入框上方的同一张卡，就地处理本插件会话里等用户的审批、提问与计划确认：
	// 一次一条并标出还剩几条。挂载期间这些请求不再在主对话或页面底部重复出现，随所在节点卸载恢复。
	Requests func(spec RequestsSpec)

	// ── 工作区、项目与系统文件对话框 ──────────────────────────────────────
	// Projects 列出 Plume 里的项目（名称与主目录），顺序与会话列表一致；响应式。
	Projects func() []ProjectInfo
	// PickFiles 打开系统的选择文件对话框（可多选），选好后在 UI 主线程回调绝对路径；取消时不回调。
	PickFiles func(done func(paths []string))
	// PickFolder 打开系统的选择文件夹对话框，选好后在 UI 主线程回调绝对路径；取消时不回调。
	PickFolder func(done func(path string))

	// ── 界面上下文与面板协同 ──────────────────────────────────────────────
	// Permission 返回全局权限档位（ask / auto / full）；响应式。
	Permission func() string
	// FontSize 返回界面正文字号（px）；响应式，为空时按默认 14px。
	FontSize func() float32
	// PanelScope 声明本插件独立页显示时主对话右侧面板的作用域：文件、git 与预览以选中项目的目录为根，终端汇总列出的会话。
	// 传零值表示不再借用面板。只对独立页生效；没声明的独立页不显示右侧面板。内容变了就再声明一次，宿主按 Key 认同一个作用域。
	PanelScope func(scope PanelScope)
	// OpenPanelTab 在右侧面板打开（或聚焦）本插件某个 panel 槽位的标签页，并展开面板。
	OpenPanelTab func(spec PanelTabSpec)
}

// RequestsSpec 描述一组会话的待处理请求卡。
type RequestsSpec struct {
	// Key 区分同一视图里的多组请求卡。
	Key string
	// SessionIDs 列出要承接的会话；响应式。不归本插件所有的会话会被略过。
	SessionIDs func() []string
	// Source 返回卡片上「来自 X」里的 X（例如「拍档 · 项目」），返回空串时不标来源。
	Source func(sessionID string) string
	// Prefer 返回优先显示的会话；响应式，空串时按请求到达的先后。
	Prefer func() string
	// Focus 每变一次就把键盘焦点移到卡片上，例如用户点了消息上的「等你确认」；响应式，可为 nil。
	Focus func() int
	// Others 为真时，这组会话没有请求的时候在同一位置接着显示别处没人处理的请求，
	// 免得 Plume 在页面底部另浮一条压住插件自己的输入框。
	Others bool
}

// ProjectInfo 是 Plume 里一个项目的标识、名称与主目录。
type ProjectInfo struct {
	ID   string
	Name string
	Path string
}

// PanelScope 是插件独立页借用右侧面板时的作用域。
type PanelScope struct {
	// Key 区分页面里各自借用面板的对象（例如群 ID），面板按它分开记住标签布局；为空表示不借用面板。
	Key string
	// Projects 是面板顶部能切换的项目，按显示顺序；为空时文件与 git 显示没有项目的空状态。Path 须是绝对路径。
	Projects []ProjectInfo
	// Project 是默认选中的项目目录。用户没在面板里手动切换过时，面板跟着它走；为空或不在 Projects 里时选第一个。
	Project string
	// Sessions 是作用域里本插件的会话，面板的「后台任务」汇总它们的任务；别的插件的会话不算。
	Sessions []PanelScopeSession
	// AddProject 非 nil 时，面板顶部的项目菜单末尾给一项「添加工作项目」，点了调它，由插件自己选目录、加进 Projects。
	AddProject func()
}

// PanelScopeSession 是面板作用域里的一个会话。
type PanelScopeSession struct {
	ID string
	// Label 是给用户看的名字，例如「拍档 · 项目」，标在这个会话的后台任务上。
	Label string
	// Member 是会话所属的成员（例如拍档名），按成员筛选时用；为空表示不归哪个成员。
	Member string
	// Dir 是会话所在项目的目录，按项目筛选时用；为空表示不属于任何项目。
	Dir string
}

// PanelTabSpec 描述右侧面板里本插件 panel 槽位的一个标签页。
type PanelTabSpec struct {
	// Slot 是本插件清单里 panel 槽位的 ID。
	Slot string
	// Key 区分同一槽位的多个标签（例如按会话 ID）；同 Key 的标签只开一个，再次打开即聚焦。
	// 标签视图从 View.InitialContext 的 tabKey 读到「ext:<插件 ID>:<槽位 ID>:<Key>」。
	Key string
	// Title 是标签标题。
	Title string
}

// AttachmentStripSpec 是一排待发送附件的数据与移除回调，附件用本机绝对路径表示。
type AttachmentStripSpec struct {
	// Key 是这一排的节点键前缀，同一视图内唯一。
	Key string
	// Paths 返回待发送附件的绝对路径；响应式。
	Paths func() []string
	// OnRemove 在用户移除某个附件时回调它的路径。
	OnRemove func(path string)
}

// SessionInfo 是会话的状态快照。
type SessionInfo struct {
	// Exists 为 false 表示会话不在内存里、已归档或不归本插件所有。
	Exists bool
	// UpdatedAt 是会话最近更新时间，Unix 毫秒。
	UpdatedAt int64
	// Preview 是最近一句话的单行摘要，会话未载入时为空。
	Preview string
	// Running 表示正在回复。
	Running bool
	// AwaitingApproval 表示有等用户确认的审批。
	AwaitingApproval bool
	// Failed 表示最近一轮出错。
	Failed bool
	// ModelID 是会话绑定的模型，空串表示跟随默认模型。
	ModelID string
}

// SessionLive 是会话这一轮的实时回复。
type SessionLive struct {
	Running          bool
	AwaitingApproval bool
	// Activity 是正在做的事，例如正在调用的工具。
	Activity string
	// Text 是这一轮最新一段回复正文，流式更新。
	Text string
	// Failure 是这一轮出错时的原因，没出错时为空。
	Failure string
}

// ListRowSpec 描述一行侧栏列表项：插件只给数据与回调，外观与交互由宿主按会话行统一绘制。
type ListRowSpec struct {
	Key       string
	Title     func() string
	Tooltip   func() string // 悬停提示，可空；给了 Card 时不用
	Leading   func()        // 标题前的头像或图标，可空
	Status    func() RowStatus
	UpdatedAt func() int64      // 右侧相对时间的基准，Unix 毫秒；0 不显示
	Selected  func() bool       // 可空
	OnClick   func()            // 可空
	OnMenu    func(at ui.Point) // 右键、菜单键与悬停「更多」按钮都走这里，可空
	// Card 返回悬停卡片的内容，卡片的样子与弹出时机和会话行一致；可空，为空时不弹卡片。
	Card func() ListRowCard
	// Pinned 与 OnPin 都给出时，悬停浮出置顶按钮，点按时以相反的值调用 OnPin。
	Pinned func() bool
	OnPin  func(pinned bool)
	// Archived 与 OnArchive 都给出时，悬停浮出归档按钮（已归档时是取消归档），点按时以相反的值调用 OnArchive。
	Archived  func() bool
	OnArchive func(archived bool)
	// Drag 非 nil 时这一行可以在同组里拖拽排序，手感与会话行在项目里拖拽一致。
	Drag *ListRowDrag
}

// ListRowCard 是侧栏行悬停卡片的内容，排版与会话行的悬停卡片一致。
type ListRowCard struct {
	Title string
	// UpdatedAt 是标题右侧相对时间的基准，Unix 毫秒；0 不显示。
	UpdatedAt int64
	// Folder 是带文件夹图标的一行（例如所在项目），可空。
	Folder string
	// Summary 是最后一行浅色摘要，可空。
	Summary string
}

// ListRowDrag 让侧栏行在同组里拖拽排序。
type ListRowDrag struct {
	// Group 是分组键，只在同组的行之间排序；同一插件的不同分段用不同的键。
	Group string
	// ID 是这一行在组里的 ID，IDs 返回同组按当前显示顺序排好的全部 ID。
	ID  string
	IDs func() []string
	// OnReorder 在松手且位置变了时以新的顺序调用。
	OnReorder func(ids []string)
}

// RowStatus 是侧栏行状态点的含义，颜色与会话行一致。
type RowStatus uint8

const (
	RowIdle RowStatus = iota
	RowUnread
	RowRunning
	RowWaiting
	RowFailed
)

// SessionTrace 是会话这一轮的执行轨迹，供视图展示它此刻在做什么；会话不归本插件所有或不在内存里时为零值。
type SessionTrace struct {
	// Todos 是会话自己的待办清单，按清单顺序；没有待办时为空。
	Todos []TraceTodo
	// Step 是进行中的那一步待办（有进行时说法时用它），没有时为空。
	Step string
	// Tool 是正在调用的工具名，没在调用工具时为空。
	Tool string
	// Compacting 表示正在压缩上下文。
	Compacting bool
	// CompactedAt 是最近一次压缩完成的时间，Unix 毫秒；没压缩过为 0。
	CompactedAt int64
}

// TodosDone 返回待办里已完成（含跳过）的项数。
func (t SessionTrace) TodosDone() int {
	n := 0
	for _, td := range t.Todos {
		if td.State == "completed" || td.State == "skipped" {
			n++
		}
	}
	return n
}

// TraceTodo 是待办清单里的一项。
type TraceTodo struct {
	Title string
	// State 是 pending、in_progress、completed、failed 或 skipped。
	State string
}

// ChatSpec 描述一次对话窗格挂载。
type ChatSpec struct {
	SessionID   string
	Placeholder string
	// EmptySlot 在会话还没有消息时代替对话流显示。
	EmptySlot func()
	// Unavailable 在会话不存在、已归档或不归本插件所有时代替整个窗格显示。
	Unavailable func()
	// AboveComposer 渲染在输入框上方，例如需要用户处理的提示卡片。
	AboveComposer func()
	// ReadOnly 为真时只看不写：没有输入框，模型显示为只读徽标。
	ReadOnly bool
	// Model 非 nil 且返回非空时把会话固定在这个模型上：挂载时和它变化时写回会话，
	// 输入框里的模型只读显示，悬停提示 ModelTip。插件自己管理会话模型时使用。
	Model    func() string
	ModelTip string
	// HidePermission 为真时输入框不显示权限切换，供插件自己管理会话权限时使用。
	HidePermission bool
	// NoRequests 为真时窗格不显示、也不认领会话里等用户处理的请求，由插件在别处用 Requests 承接。
	NoRequests bool
	// WaitingText 非 nil 时，等用户回应期间运行行显示它给的话（配合 NoRequests 说清请求在哪里处理）。
	WaitingText func() string
	// UserText 非 nil 时改写用户消息显示的正文，气泡、复制与问题导航都用改写后的；返回空串时照原文。
	// 插件代用户把话转给会话时用它只显示用户原话，不露插件拼进去的上下文。
	UserText func(text string) string
	// ReplyText 非 nil 时改写回复写完后显示的正文，例如去掉只给插件看的附注；返回空串时照原文。
	ReplyText func(text string) string
}

// ModelInfo 是一个可选的文本模型。
type ModelInfo struct {
	// ID 是「服务商/模型」形式的唯一标识，会话与菜单都用它。
	ID string
	// ModelID 是服务商那边的模型名。
	ModelID  string
	Name     string
	Provider string
	// Engine 为真表示它是外部智能体引擎（例如命令行编程助手）：整轮交给外部进程，不读本应用的指令与插件工具。
	Engine bool
}

// ModelMenuSpec 描述一个原生模型菜单。
type ModelMenuSpec struct {
	Key      string
	Selected string
	Width    float32
	// FollowDefault 非 nil 时菜单第一项是「跟随默认模型」，返回它的文案；为 nil 时没有这一项，必须选一个具体模型。
	FollowDefault func() string
	// NoEngines 为真时不列外部智能体引擎。
	NoEngines bool
	// Placeholder 在还没选模型时显示在触发按钮上。
	Placeholder func() string
	Disabled    func() bool
	OnSelect    func(modelID string)
}

// MarkdownSpec 描述一段按主对话样式渲染的 Markdown 正文。
type MarkdownSpec struct {
	Key string
	// SessionID 是正文所属的会话，用来按它的工作区解析文件链接与图片；不归本插件所有时按没有工作区处理。
	SessionID string
	// Text 是静态正文；Stream 非 nil 时忽略。
	Text string
	// Stream 返回流式正文的最新全文，Done 返回真表示这段已经写完。
	Stream func() string
	Done   func() bool
	// Settled 可选：由宿主写入这段正文是否已全部放完（静态正文、空文、减少动效、流式结束且节拍器追完时为 true）。
	Settled *ui.Signal[bool]
	// Bubble 为真时按主对话用户气泡里的正文样式渲染，否则按回复正文。
	Bubble bool
}

// BackToBottomSpec 描述一个「回到底部」浮钮。
type BackToBottomSpec struct {
	Key string
	// Scroll 是消息流的滚动状态。
	Scroll *ui.ScrollState
	// Unread 返回离开底部后是否来了新内容，为真时浮钮带提示点；可为 nil。
	Unread func() bool
	// OnReturn 在点按浮钮、开始滑回底部时调用，插件借此恢复跟随新内容。
	OnReturn func()
}
