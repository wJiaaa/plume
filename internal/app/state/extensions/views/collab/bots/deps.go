// deps.go 定义宿主注入 Bots 视图的依赖、插件记录的传输结构与 RPC 调用辅助。
package bots

import (
	"encoding/json"
	"errors"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
)

const (
	rpcList      = "bots.list"
	rpcGet       = "bots.get"
	rpcCreate    = "bots.create"
	rpcUpdate    = "bots.update"
	rpcDelete    = "bots.delete"
	topicChanged = "bots.changed"

	permFollow = ""
	permAuto   = "auto"
	permAsk    = "ask"

	rpcGroupList       = "bots.groups.list"
	rpcGroupCreate     = "bots.groups.create"
	rpcGroupUpdate     = "bots.groups.update"
	rpcGroupDelete     = "bots.groups.delete"
	rpcGroupMessages   = "bots.group.messages"
	rpcGroupSend       = "bots.group.send"
	rpcGroupStop       = "bots.group.stop"
	rpcGroupState      = "bots.group.state"
	rpcGroupRoute      = "bots.group.route"
	topicGroupActivity = "bots.group.activity"

	rpcSkills     = "bots.skills.list"
	rpcSkillSet   = "bots.skills.set"
	rpcSkillDraft = "bots.skills.draft"

	authorUser  = "user"
	replyEvery  = "all"
	jobQueued   = "queued"
	jobRunning  = "running"
	jobDone     = "done"
	jobStopped  = "stopped"
	jobFailed   = "failed"
	minMembers  = 2
	maxParallel = 4
)

// Deps 是宿主注入 Bots 页面与左栏的受控能力。视图包不直接接触会话存储、文件系统或资源包。
type Deps struct {
	// AvatarKeys 按新建时的轮换顺序列出全部动物头像键。
	AvatarKeys []string
	// Avatar 返回头像位图，未知键返回 nil。
	Avatar func(key string) *ui.Bitmap
	// SessionMeta 读取智能体私聊会话的状态快照。它会订阅宿主信号，在响应式上下文里调用会随会话变化重算。
	SessionMeta func(sessionID string) SessionMeta
	// BuildChat 在当前容器内渲染智能体的原生私聊窗格。会话不归 Bots 所有时不渲染任何内容。
	BuildChat func(spec ChatSpec)
	// ModelPicker 渲染原生模型菜单。
	ModelPicker func(opts ModelPickerOptions)
	// SetSessionModel 把模型改到智能体会话上，和在输入框里切换走同一条路径。
	SetSessionModel func(sessionID, modelID string)
	// GlobalPermission 返回全局权限档位（ask / auto / full），在响应式上下文里调用会随设置变化重算。
	GlobalPermission func() string
	// MemberLive 读取群成员会话这一轮的实时状态；在响应式上下文里调用会随流式输出重算。
	MemberLive func(sessionID string) MemberLive
	// ModelLabel 返回模型的显示名，空串表示默认模型。
	ModelLabel func(modelID string) string
	// Memory 读写智能体的长期记忆（核心按它的目录保存的项目记忆）；done 在 UI 主线程回调，带回操作后的最新状态。
	Memory func(sessionID string, op MemoryOp, done func(MemoryState, error))
}

// MemoryOpKind 是记忆操作的种类。
type MemoryOpKind int

const (
	// MemoryLoad 只读取。
	MemoryLoad MemoryOpKind = iota
	// MemoryAdd 新增一条。
	MemoryAdd
	// MemoryEdit 修改一条。
	MemoryEdit
	// MemoryDelete 删除一条。
	MemoryDelete
)

// MemoryOp 是一次记忆读写。
type MemoryOp struct {
	Kind MemoryOpKind
	// Index 与 Old 指定要改或删的那一条；Old 用来确认序号没有因为别处的写入而错位。
	Index int
	Old   string
	// Text 是新增或修改后的内容。
	Text string
}

// MemoryState 是智能体当前的长期记忆。
type MemoryState struct {
	// Enabled 为 false 表示项目记忆已在设置里关闭：智能体不会读写，这里也只能看。
	Enabled bool
	// Entries 一行一条，按记下的先后排列。
	Entries []string
	// SharedWith 非空表示它的目录落在这个 Git 仓库里，记忆和仓库里的其他会话共用。
	SharedWith string
}

// MemberLive 是群成员会话这一轮的实时状态。
type MemberLive struct {
	Running          bool
	AwaitingApproval bool
	// Activity 是正在做的事，例如正在调用的工具。
	Activity string
	// Text 是这一轮最新一段回复正文，流式更新。
	Text string
	// Tokens 是这一轮已经输出的 token 数。
	Tokens int
	// ModelID 是成员会话绑定的模型，空串表示默认模型。
	ModelID string
}

// SessionMeta 是智能体私聊会话的状态快照。
type SessionMeta struct {
	// Exists 为 false 表示会话不在内存或已归档。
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
	// ModelID 是会话显式绑定的模型，空串表示跟随默认模型。
	ModelID string
}

// ChatSpec 描述一次私聊窗格挂载。
type ChatSpec struct {
	SessionID   string
	Placeholder string
	// EmptySlot 在会话还没有消息时代替对话流显示。
	EmptySlot func()
	// Unavailable 在会话不存在、已归档或不归 Bots 所有时代替整个窗格显示。
	Unavailable func()
	// ReadOnly 为真时只看不写：没有输入框，模型显示为只读徽标（群成员的回复详情）。
	ReadOnly bool
}

// ModelPickerOptions 描述配置页里的一个原生模型菜单。
type ModelPickerOptions struct {
	Key                string
	Selected           string
	Width              float32
	FollowDefaultLabel func() string
	Disabled           func() bool
	OnSelect           func(modelID string)
}

// botRecord 对应插件 bots.* RPC 返回的单条智能体记录；列表接口不带指令全文。
type botRecord struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Avatar       string `json:"avatar"`
	Description  string `json:"description,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	Permission   string `json:"permission,omitempty"`
	SessionID    string `json:"sessionId"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
	// PendingSkills 是等你确认的技能草稿数，只有列表接口带。
	PendingSkills int `json:"pendingSkills,omitempty"`
}

type listResult struct {
	Bots []botRecord `json:"bots"`
}

type botResult struct {
	Bot botRecord `json:"bot"`
}

type idArgs struct {
	ID string `json:"id"`
}

// botPatch 是 bots.create / bots.update 的请求体；指针字段为 nil 表示不改。
type botPatch struct {
	ID           string  `json:"id,omitempty"`
	Name         *string `json:"name,omitempty"`
	Avatar       *string `json:"avatar,omitempty"`
	Description  *string `json:"description,omitempty"`
	Instructions *string `json:"instructions,omitempty"`
	Permission   *string `json:"permission,omitempty"`
	Model        string  `json:"model,omitempty"`
}

// groupRecord 对应插件 bots.groups.* 返回的群组记录。
type groupRecord struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Members      []groupMember `json:"members"`
	DefaultReply string        `json:"defaultReply,omitempty"`
	Concurrency  int           `json:"concurrency,omitempty"`
	Pinned       bool          `json:"pinned,omitempty"`
	Muted        bool          `json:"muted,omitempty"`
	CreatedAt    int64         `json:"createdAt"`
	UpdatedAt    int64         `json:"updatedAt"`
	LastSeq      int64         `json:"lastSeq,omitempty"`
	LastAt       int64         `json:"lastAt,omitempty"`
	LastAuthor   string        `json:"lastAuthor,omitempty"`
	LastPreview  string        `json:"lastPreview,omitempty"`
}

type groupMember struct {
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId"`
}

// groupMessage 对应一条群消息。
type groupMessage struct {
	Seq       int64  `json:"seq"`
	Author    string `json:"author"`
	Text      string `json:"text"`
	At        int64  `json:"at"`
	Round     int64  `json:"round,omitempty"`
	ReplyTo   int64  `json:"replyTo,omitempty"`
	By        string `json:"by,omitempty"`
	StartedAt int64  `json:"startedAt,omitempty"`
	Status    string `json:"status,omitempty"`
}

// replyJob 对应一次成员回复的调度记录。
type replyJob struct {
	ID        int64  `json:"id"`
	Round     int64  `json:"round"`
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId"`
	Trigger   int64  `json:"trigger"`
	By        string `json:"by"`
	State     string `json:"state"`
	QueuedAt  int64  `json:"queuedAt"`
	StartedAt int64  `json:"startedAt,omitempty"`
	EndedAt   int64  `json:"endedAt,omitempty"`
	ReplySeq  int64  `json:"replySeq,omitempty"`
}

// replyRound 对应一条用户消息引出的全部回复。
type replyRound struct {
	Seq  int64      `json:"seq"`
	Goal string     `json:"goal"`
	At   int64      `json:"at"`
	Jobs []replyJob `json:"jobs"`
}

type groupListResult struct {
	Groups []groupRecord `json:"groups"`
}

type groupResult struct {
	Group groupRecord `json:"group"`
}

type messagesResult struct {
	Messages []groupMessage `json:"messages"`
}

type stateResult struct {
	Rounds []replyRound `json:"rounds"`
	Active bool         `json:"active"`
}

type routeResult struct {
	Recipients []string `json:"recipients"`
}

// groupPatch 是 bots.groups.update 的请求体；指针字段为 nil 表示不改。
type groupPatch struct {
	ID           string            `json:"id"`
	Name         *string           `json:"name,omitempty"`
	Members      *[]string         `json:"members,omitempty"`
	DefaultReply *string           `json:"defaultReply,omitempty"`
	Concurrency  *int              `json:"concurrency,omitempty"`
	Pinned       *bool             `json:"pinned,omitempty"`
	Muted        *bool             `json:"muted,omitempty"`
	Models       map[string]string `json:"models,omitempty"`
}

// skillItem 对应智能体目录里的一个技能。
type skillItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

// skillDraft 对应一份等你确认的技能草稿。
type skillDraft struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	ProposedAt  int64  `json:"proposedAt"`
	Replaces    bool   `json:"replaces,omitempty"`
}

type skillsResult struct {
	Skills []skillItem  `json:"skills"`
	Drafts []skillDraft `json:"drafts"`
}

type skillArgs struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Enabled bool   `json:"enabled,omitempty"`
	Accept  bool   `json:"accept,omitempty"`
}

var errNoBridge = errors.New("bots: plugin bridge unavailable")

// callRPC 把请求序列化后经视图桥调用插件；done 在 UI 主线程回调。
func callRPC(v pluginsurface.View, method string, args any, done func(json.RawMessage, error)) {
	if done == nil {
		done = func(json.RawMessage, error) {}
	}
	if v.Call == nil {
		done(nil, errNoBridge)
		return
	}
	raw, err := json.Marshal(args)
	if err != nil {
		done(nil, err)
		return
	}
	v.Call(method, raw, done)
}

// decodeResult 解码 RPC 结果，空载荷视为错误。
func decodeResult(raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		return errors.New("bots: empty result")
	}
	return json.Unmarshal(raw, out)
}

func (d Deps) meta(sessionID string) SessionMeta {
	if d.SessionMeta == nil || sessionID == "" {
		return SessionMeta{}
	}
	return d.SessionMeta(sessionID)
}

func (d Deps) avatar(key string) ui.ImageSource {
	if d.Avatar == nil {
		return nil
	}
	if bmp := d.Avatar(key); bmp != nil {
		return bmp
	}
	return nil
}

func (d Deps) globalPermission() string {
	if d.GlobalPermission == nil {
		return ""
	}
	return d.GlobalPermission()
}

func (d Deps) live(sessionID string) MemberLive {
	if d.MemberLive == nil || sessionID == "" {
		return MemberLive{}
	}
	return d.MemberLive(sessionID)
}

func (d Deps) memory(sessionID string, op MemoryOp, done func(MemoryState, error)) {
	if d.Memory == nil || sessionID == "" {
		done(MemoryState{}, errNoMemory)
		return
	}
	d.Memory(sessionID, op, done)
}

var errNoMemory = errors.New("bots: memory unavailable")

func (d Deps) modelLabel(modelID string) string {
	if d.ModelLabel == nil {
		return modelID
	}
	return d.ModelLabel(modelID)
}
