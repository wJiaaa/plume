// view.go 定义内置原生插件视图的 L2 统一视图输入契约 View 与侧栏列表行纯 UI 值类型（零 pluginapi 依赖）。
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
