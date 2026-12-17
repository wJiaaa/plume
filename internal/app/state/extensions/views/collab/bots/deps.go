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
