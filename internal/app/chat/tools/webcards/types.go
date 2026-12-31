// types.go 定义对话中网页内容的输入 CardSpec、挂载信息与窄 Host 契约。
package webcards

import (
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/webpage"
)

// Snapshot 与 CardDetails 复用网页内容的公共定义。
type (
	Snapshot    = webpage.Snapshot
	CardDetails = webpage.CardDetails
)

// CardSpec 是一张网页卡的渲染输入，可按需注入响应式宽度与显隐读口。
type CardSpec struct {
	stateplugins.ToolCardReq
	WidthReader ui.Reader[float32]
	Shown       ui.Reader[bool]
}

// MountInfo 描述卡片挂在哪个窗口里。
type MountInfo struct {
	SurfaceKey string
	WindowID   string
	Popout     bool
}

// PageAction 是一个要等网页截图或加载的动作：宿主在后台执行，结果确定后回到界面线程调用一次 done。
// 截图要等界面线程出画面，在界面线程里直接等会卡住整个窗口。
type PageAction func(sessionID, snapshotID string, done func(error))

// Host 是卡片向宿主申请的最小能力（主线程调用）。
type Host struct {
	GetSnapshot      func(sessionID, snapshotID string) (Snapshot, bool)
	WatchLocal       func(c *ui.Context, fn func()) func()
	WatchTheme       func() // 让已打开的网页跟随主题，须在构建期调用
	BuildViewport    func(snapshotID string)
	WebViewAvailable func() bool
	IsLive           func(snapshotID string) bool // 网页当前是否真的开着
	IsHovered        func(snapshotID string) bool // 指针是否在网页上，由网页自己上报
	Poster           func(snapshotID string) *ui.Bitmap
	MarkGesture      func(snapshotID string)
	SyncMount        func(info MountInfo)
	SetFitHeight     func(snapshotID string, height int) // 告诉网页对话一屏能放多高，由它把图收进来；0 表示不限制，网页还没生成时 snapshotID 为空

	Activate     PageAction
	MoveToPanel  PageAction
	ReturnToChat PageAction
	Reload       PageAction
	CopyPicture  PageAction
}
