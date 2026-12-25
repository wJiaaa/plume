// deps.go 定义宿主注入「拍档」视图的依赖、插件记录的传输结构与 RPC 调用辅助。
package bots

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

const (
	rpcList      = "bots.list"
	rpcGet       = "bots.get"
	rpcCreate    = "bots.create"
	rpcUpdate    = "bots.update"
	rpcReorder   = "bots.reorder"
	rpcDelete    = "bots.delete"
	topicChanged = "bots.changed"

	permFollow = ""
	permAuto   = "auto"
	permAsk    = "ask"
	permBypass = "bypass" // 只出现在全局档位里，拍档自己不能选（界面沿用「完全访问」）

	rpcGroupList     = "bots.groups.list"
	rpcGroupCreate   = "bots.groups.create"
	rpcGroupUpdate   = "bots.groups.update"
	rpcGroupDelete   = "bots.groups.delete"
	rpcGroupMessages = "bots.group.messages"
	rpcGroupSend     = "bots.group.send"
	// rpcGroupProjectConfirm 回答插件「要把这个项目加进工作项目吗」的询问。
	rpcGroupProjectConfirm = "bots.group.project.confirm"
	rpcGroupStop           = "bots.group.stop"
	rpcGroupRetry          = "bots.group.retry"
	rpcGroupState          = "bots.group.state"
	rpcGroupRoute          = "bots.group.route"
	topicGroupActivity     = "bots.group.activity"

	rpcSkills      = "bots.skills.list"
	rpcSkillSet    = "bots.skills.set"
	rpcSkillDraft  = "bots.skills.draft"
	rpcSkillSave   = "bots.skills.save"
	rpcSkillDelete = "bots.skills.delete"

	rpcMemory    = "bots.memory.get"
	rpcMemorySet = "bots.memory.set"

	authorUser = "user"
	// authorSystem 是插件发的系统提示，按 notice 渲染成一行说明，不当成拍档的回复。
	authorSystem = "system"
	// noticeProjectAdded 与 noticeProjectSuggest 是系统提示的种类：项目已自动加入；用户提到的项目不在列表里，问要不要加。
	noticeProjectAdded   = "project_added"
	noticeProjectSuggest = "project_suggest"
	jobQueued            = "queued"
	jobRunning           = "running"
	jobDone              = "done"
	jobStopped           = "stopped"
	jobFailed            = "failed"
	minMembers           = 2
)

// AvatarHost 封装「拍档」视图专属的内置动物头像资源与本地化名称查询（由壳层单独注入，不进入通用 pluginsurface.NativeHost）。
type AvatarHost struct {
	Keys   []string
	Bitmap func(key string) *ui.Bitmap
	Name   func(key string) string
}

// Deps 封装「拍档」原生视图所需的通用宿主能力与拍档专属动物头像依赖。
type Deps struct {
	pluginsurface.NativeHost
	Avatar AvatarHost
	// HostedHeader 为真表示页头已由主窗口顶行统一托管，页面本体不再绘制页头行。
	HostedHeader bool
}

// hostKit 包一层宿主给「拍档」原生视图的通用能力与专属头像能力，补上判空与默认值。
// 视图包不直接接触会话存储、文件系统或资源包。
type hostKit struct{ Deps }

func (k hostKit) fontSize() float32 {
	if k.FontSize != nil {
		if sz := k.FontSize(); sz > 0 {
			return sz
		}
	}
	return theme.FontBody
}

type (
	sessionMeta   = pluginsurface.SessionInfo
	memberLive    = pluginsurface.SessionLive
	chatSpec      = pluginsurface.ChatSpec
	modelMenuSpec = pluginsurface.ModelMenuSpec
)

// botRecord 对应插件 bots.* RPC 返回的单条拍档记录；列表接口不带指令全文。
type botRecord struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Avatar           string `json:"avatar"`
	Description      string `json:"description,omitempty"`
	Instructions     string `json:"instructions,omitempty"`
	Permission       string `json:"permission,omitempty"`
	AllowPeerContact bool   `json:"allowPeerContact,omitempty"`
	MemoryOff        bool   `json:"memoryOff,omitempty"`
	// Model 是它用的文本模型，私聊和群聊都用它。
	Model string `json:"model,omitempty"`
	// Pinned 在左栏置顶；Muted 有新回复也不加粗。
	Pinned    bool   `json:"pinned,omitempty"`
	Muted     bool   `json:"muted,omitempty"`
	SessionID string `json:"sessionId"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
	// PendingSkills 是等你确认的技能草稿数，只有列表接口带。
	PendingSkills int `json:"pendingSkills,omitempty"`
	// Order 是用户在左栏拖出来的位置，从 1 起；0 表示没拖过。
	Order int `json:"order,omitempty"`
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
	ID               string  `json:"id,omitempty"`
	Name             *string `json:"name,omitempty"`
	Avatar           *string `json:"avatar,omitempty"`
	Description      *string `json:"description,omitempty"`
	Instructions     *string `json:"instructions,omitempty"`
	Permission       *string `json:"permission,omitempty"`
	AllowPeerContact *bool   `json:"allowPeerContact,omitempty"`
	MemoryOff        *bool   `json:"memoryOff,omitempty"`
	Model            *string `json:"model,omitempty"`
	Pinned           *bool   `json:"pinned,omitempty"`
	Muted            *bool   `json:"muted,omitempty"`
}

// groupRecord 对应插件 bots.groups.* 返回的群组记录。
type groupRecord struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Members []groupMember `json:"members"`
	// Order 同拍档；Archived 表示收进左栏的「已归档」里，用户在群里发消息时插件会自动取消。
	Order    int  `json:"order,omitempty"`
	Archived bool `json:"archived,omitempty"`
	// Owner 是群主：没人被 @ 时由它判断该谁回复。插件读写时都会把它校正成群里的成员。
	Owner       string `json:"owner,omitempty"`
	Pinned      bool   `json:"pinned,omitempty"`
	Muted       bool   `json:"muted,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
	LastSeq     int64  `json:"lastSeq,omitempty"`
	LastAt      int64  `json:"lastAt,omitempty"`
	LastAuthor  string `json:"lastAuthor,omitempty"`
	LastPreview string `json:"lastPreview,omitempty"`
	// Projects 是群的工作项目，按加入顺序；拍档接到哪个项目的活就在那个项目里干。为空表示还没有项目。
	Projects []groupProject `json:"projects,omitempty"`
	// ActiveProject 是群里最近有拍档开工的项目目录，右侧面板默认选它。
	ActiveProject string `json:"activeProject,omitempty"`
}

// groupProject 是群里的一个工作项目：Dir 是绝对路径；ID 是对应的 Plume 项目，Name 是加入时的项目名，两者都可为空。
type groupProject struct {
	Dir  string `json:"dir"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type groupMember struct {
	BotID string `json:"botId"`
	// SessionID 是成员在拍档自己目录里的会话。
	SessionID string `json:"sessionId"`
	// Sessions 是成员在各工作项目里的会话，第一次在某个项目里干活时才开。
	Sessions []memberSession `json:"sessions,omitempty"`
}

// memberSession 是成员在一个工作项目里的会话，Dir 是项目目录。
type memberSession struct {
	Dir       string `json:"dir"`
	SessionID string `json:"sessionId"`
}

// groupMessage 对应一条群消息。
type groupMessage struct {
	Seq    int64  `json:"seq"`
	Author string `json:"author"`
	Text   string `json:"text"`
	// Attachments 是用户随消息附上的本机文件路径。
	Attachments []string `json:"attachments,omitempty"`
	At          int64    `json:"at"`
	Round       int64    `json:"round,omitempty"`
	ReplyTo     int64    `json:"replyTo,omitempty"`
	By          string   `json:"by,omitempty"`
	StartedAt   int64    `json:"startedAt,omitempty"`
	Status      string   `json:"status,omitempty"`
	// Reason 是没回复成功的原因，Error 是出错原文。
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
	// Notice 是系统提示的种类（只在 Author 为 system 时有值）；Project 是提示或回复涉及的项目目录，拍档回复里表示它在哪个项目干的活。
	Notice  string `json:"notice,omitempty"`
	Project string `json:"project,omitempty"`
}

// 没回复成功的原因，与插件写进群消息的一致。
const (
	failError       = "error"
	failMaxTurns    = "max_turns"
	failStalled     = "stalled"
	failInterrupted = "interrupted"
	failNoReply     = "no_reply"
	failNotStarted  = "not_started"
	failUnavailable = "unavailable"
)

// replyJob 对应一次成员回复的调度记录。
type replyJob struct {
	ID        int64  `json:"id"`
	Round     int64  `json:"round"`
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId"`
	// Project 是这次在哪个工作项目里干活（目录），空表示拍档自己的目录。
	Project   string `json:"project,omitempty"`
	Trigger   int64  `json:"trigger"`
	By        string `json:"by"`
	State     string `json:"state"`
	QueuedAt  int64  `json:"queuedAt"`
	StartedAt int64  `json:"startedAt,omitempty"`
	EndedAt   int64  `json:"endedAt,omitempty"`
	ReplySeq  int64  `json:"replySeq,omitempty"`
	// Merge 表示这是群主的合回任务，等项目目录空出来时保留「排队中」而非「等着接话」。
	Merge bool `json:"merge,omitempty"`
}

// replyRound 对应一条用户消息引出的全部回复。
type replyRound struct {
	Seq  int64      `json:"seq"`
	Goal string     `json:"goal"`
	At   int64      `json:"at"`
	Jobs []replyJob `json:"jobs"`
	// Route 是没人被 @ 时群主的判断；重启后由插件从安排日志还原。
	Route *routeInfo `json:"route,omitempty"`
}

// 群主判断的进度，与插件 Route* 常量一致。
const (
	routeJudging = "judging"
	routeDone    = "done"
	routeFailed  = "failed"
	routeStopped = "stopped"
	// routeTimedOut 与 routeInterrupted 出现在 routeInfo.Error 里，分别表示判断超时、判断到一半 Plume 退出了；
	// 其他错误是原文。
	routeTimedOut    = "timeout"
	routeInterrupted = "interrupted"
)

// routeInfo 对应一轮里群主的判断：谁来判断、进行到哪、交给了谁、理由，以及出错原因。
type routeInfo struct {
	Owner  string   `json:"owner"`
	State  string   `json:"state"`
	Picked []string `json:"picked,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Error  string   `json:"error,omitempty"`
}

type groupListResult struct {
	Groups []groupRecord `json:"groups"`
}

type groupResult struct {
	Group groupRecord `json:"group"`
}

type sendResult struct {
	Message    groupMessage `json:"message"`
	Recipients []string     `json:"recipients"`
	Epoch      int64        `json:"epoch,omitempty"`
}

type messagesResult struct {
	Messages []groupMessage `json:"messages"`
	Replace  bool           `json:"replace,omitempty"`
	Epoch    int64          `json:"epoch,omitempty"`
}

type stateResult struct {
	Rounds []replyRound `json:"rounds"`
	Active bool         `json:"active"`
	// PendingProject 是还在等用户回答的「要把 X 加进工作项目吗」；没有时为空。
	PendingProject *pendingProject `json:"pendingProject,omitempty"`
	Epoch          int64           `json:"epoch,omitempty"`
}

// pendingProject 指向等用户回答的那条 project_suggest 提示：Seq 是提示的序号，Dir 是问的项目目录。
type pendingProject struct {
	Seq int64  `json:"seq"`
	Dir string `json:"dir"`
}

type routeResult struct {
	Recipients []string `json:"recipients"`
}

// groupPatch 是 bots.groups.update 的请求体；指针字段为 nil 表示不改。
type groupPatch struct {
	ID      string    `json:"id"`
	Name    *string   `json:"name,omitempty"`
	Members *[]string `json:"members,omitempty"`
	Owner   *string   `json:"owner,omitempty"`
	Pinned  *bool     `json:"pinned,omitempty"`
	Muted   *bool     `json:"muted,omitempty"`
	// Projects 是整份工作项目列表；传空列表表示清空。
	Projects *[]groupProject `json:"projects,omitempty"`
	// Archived 收进或拿出左栏的「已归档」。
	Archived *bool `json:"archived,omitempty"`
}

// skillItem 对应拍档目录里的一个技能。
type skillItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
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
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Enabled     bool   `json:"enabled,omitempty"`
	Accept      bool   `json:"accept,omitempty"`
	Description string `json:"description,omitempty"`
	Content     string `json:"content,omitempty"`
	// Original 是修改技能时原来的名字，空表示新增。
	Original string `json:"original,omitempty"`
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

func (d hostKit) meta(sessionID string) sessionMeta {
	if d.Session == nil || sessionID == "" {
		return sessionMeta{}
	}
	return d.Session(sessionID)
}

func (d hostKit) avatar(key string) ui.ImageSource {
	if d.Avatar.Bitmap == nil {
		return nil
	}
	if bmp := d.Avatar.Bitmap(key); bmp != nil {
		return bmp
	}
	return nil
}

func (d hostKit) globalPermission() string {
	if d.Permission == nil {
		return ""
	}
	return d.Permission()
}

func (d hostKit) live(sessionID string) memberLive {
	if d.Live == nil || sessionID == "" {
		return memberLive{}
	}
	l := d.Live(sessionID)
	l.Text = stripHandoff(l.Text)
	return l
}

// handoffTag 是拍档回复结尾交接记录的开头。插件在回复落库时把它收走；流式显示时视图也从这里截掉。
const handoffTag = "<handoff>"

// stripHandoff 去掉回复里从 <handoff> 起的交接记录；流式中途只露出半个标签时，也先把这半截藏起来。
func stripHandoff(text string) string {
	if i := strings.Index(text, handoffTag); i >= 0 {
		return strings.TrimRight(text[:i], " \t\r\n")
	}
	for n := min(len(handoffTag)-1, len(text)); n > 0; n-- {
		if strings.HasSuffix(text, handoffTag[:n]) {
			return text[:len(text)-n]
		}
	}
	return text
}

// projects 列出 Plume 里的项目；宿主不提供时为空。
func (d hostKit) projects() []pluginsurface.ProjectInfo {
	if d.Projects == nil {
		return nil
	}
	return d.Projects()
}

// models 列出拍档能用的文本模型：不含外部拍档引擎，它们不读拍档的指令与工具。
func (d hostKit) models() []pluginsurface.ModelInfo {
	if d.Models == nil {
		return nil
	}
	all := d.Models()
	out := make([]pluginsurface.ModelInfo, 0, len(all))
	for _, m := range all {
		if !m.Engine {
			out = append(out, m)
		}
	}
	return out
}

// defaultModel 返回新建拍档时预选的模型：默认模型能用就用它，否则用第一个文本模型。
func (d hostKit) defaultModel() string {
	models := d.models()
	if d.DefaultModel != nil {
		if id := d.DefaultModel(); id != "" && slices.ContainsFunc(models, func(m pluginsurface.ModelInfo) bool { return m.ID == id }) {
			return id
		}
	}
	if len(models) > 0 {
		return models[0].ID
	}
	return ""
}

// textModel 在 modelID 是一个能用的文本模型时返回它在宿主里的 ID，否则返回空串。
func (d hostKit) textModel(modelID string) string {
	id := strings.TrimSpace(modelID)
	if id == "" {
		return ""
	}
	for _, m := range d.models() {
		if m.ID == id || m.ModelID == id {
			return m.ID
		}
	}
	return ""
}

// modelLabel 返回模型的显示名；找不到时原样返回 ID。
func (d hostKit) modelLabel(modelID string) string {
	id := strings.TrimSpace(modelID)
	if d.Models == nil || id == "" {
		return id
	}
	for _, m := range d.Models() {
		if m.ID == id || m.ModelID == id {
			return cmp.Or(m.Name, m.ModelID, m.ID)
		}
	}
	return id
}

// avatarName 返回头像动物的名字，宿主没提供时为空串。
func (d hostKit) avatarName(key string) string {
	if d.Avatar.Name == nil {
		return ""
	}
	return d.Avatar.Name(key)
}

// formValues 是配置页里自动保存写回插件的字段。
type formValues struct {
	Name             string
	Avatar           string
	Description      string
	Instructions     string
	Permission       string
	AllowPeerContact bool
}

func valuesOf(b botRecord) formValues {
	return formValues{
		Name:             b.Name,
		Avatar:           b.Avatar,
		Description:      b.Description,
		Instructions:     b.Instructions,
		Permission:       b.Permission,
		AllowPeerContact: b.AllowPeerContact,
	}
}
