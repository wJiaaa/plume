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
	// OnOpenChange 可选：菜单展开或收起时调用。
	OnOpenChange func(open bool)
}
