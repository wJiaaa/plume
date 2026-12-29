// view.go 定义侧栏列表行的 L2 纯 UI 值类型（零 pluginapi 依赖，供 <PlumeListRow> 等跨插件组件复用）。
package pluginsurface

import "github.com/egoist/mygo/ui"

// ListRowSpec 描述一行侧栏列表项：调用方提供数据与回调，外观与交互由宿主按会话行统一绘制。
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
