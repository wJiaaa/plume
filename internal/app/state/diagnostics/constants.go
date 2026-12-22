// constants.go 定义后台任务面板与项目脚本弹窗的布局尺寸与高亮时长常量。
package diagnostics

import "time"

// 面板与脚本弹窗的规范尺寸常量。
const (
	// JobOutputBoxHeight 是后台任务卡片内输出日志区的最大高度（px）。
	JobOutputBoxHeight float32 = 240
	// ScriptEditorWidth 是新建/编辑项目脚本模态弹窗宽度（px）。
	ScriptEditorWidth float32 = 480
	// HighlightDuration 是外部定位某条后台任务后的视觉高亮持续时间。
	HighlightDuration = 2 * time.Second
)
