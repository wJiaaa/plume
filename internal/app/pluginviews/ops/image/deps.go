// deps.go 定义 ops/image 对话流生图工具卡原生视图与宿主装配层之间的受控回调契约 Deps。
package image

import "github.com/egoist/mygo/ui"

// Deps 封装宿主在装配期向 ops/image 对话流生图工具卡（V18）注入的受控能力回调。
// 视图包通过这些窄回调复用宿主位图加载、剪贴板复制、草稿附加、另存为、文件定位、
// 标签页预览、批注编辑器与飞图观测钩子，不持有宿主状态或全局服务。
type Deps struct {
	// Bitmap 按 media:// 引用与目标最大边长同步读取已缓存位图及加载中状态（bmp==nil && !loading 表示加载失败或文件缺失）。
	Bitmap func(mediaRef string, maxSide int) (*ui.Bitmap, bool)
	// CopyMedia 将受授权 media:// 图片写入系统剪贴板。
	CopyMedia func(mediaRef string) error
	// AttachMedia 将受授权 media:// 图片附加到指定会话输入框草稿（sessionID 为空时由宿主回落至当前活跃会话）。
	AttachMedia func(sessionID, mediaRef string) error
	// SaveMedia 为指定 media:// 引用唤起宿主受控另存为（原子写盘）。
	SaveMedia func(mediaRef string) error
	// RevealMedia 在系统文件管理器中定位并显示指定 media:// 对应的媒体文件。
	RevealMedia func(mediaRef string) error
	// OpenInTab 在宿主文件预览标签页中打开指定 media:// 图片；返回 false 时视图自动回退至多图全屏灯箱。
	OpenInTab func(mediaRef string) bool
	// Annotate 为指定 media:// 引用打开宿主批注编辑器；用户保存后宿主完成资产与血缘写入并以派生 mediaRef 回调 saved。
	Annotate func(mediaRef string, saved func(derivedRef string))
	// Flight 播放卡片缩略图与灯箱之间的共享元素飞入（opening=true）或回飞（opening=false）动效（可选观测/测试钩子）。
	Flight func(key, mediaRef string, from, to ui.Rect, opening bool)
}
