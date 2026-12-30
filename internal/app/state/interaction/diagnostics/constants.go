// constants.go 定义后台任务面板的布局尺寸与高亮时长常量。
package diagnostics

import "time"

// 后台任务面板的规范尺寸与高亮时长常量。
const (
	// JobOutputBoxHeight 是后台任务卡片内输出日志区的最大高度（px）。
	JobOutputBoxHeight float32 = 240
	// HighlightDuration 是外部定位某条后台任务后的视觉高亮持续时间。
	HighlightDuration = 2 * time.Second
)
