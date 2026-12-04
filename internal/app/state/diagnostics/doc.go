// doc.go 定义 Phase 5 运行诊断（后台任务/调用轨迹）、项目脚本设置与工作树初始化等待条的共享状态与布局常量。
// 本包隶属 internal/app/state 共享状态内核，零反向依赖 panel/settings/desktop/sidebar/chat。
package diagnostics

import "time"

// 面板与抽屉的规范尺寸常量（对齐 Electron diagnostics/scripts 规范）。
const (
	// DetailMinWidth 是调用轨迹详情抽屉允许的最小宽度（px）。
	DetailMinWidth float32 = 360
	// DetailMaxWidth 是调用轨迹详情抽屉允许的最大宽度（px）。
	DetailMaxWidth float32 = 720
	// DetailDefaultWidth 是调用轨迹详情抽屉默认打开宽度（px）。
	DetailDefaultWidth float32 = 380
	// DetailStepWidth 是键盘左右方向键微调详情抽屉宽度的单步步进（px）。
	DetailStepWidth float32 = 20
	// TraceSplitThreshold 是调用轨迹面板宽/窄自适应切换阈值（px）。
	TraceSplitThreshold float32 = 700
	// TimelineHeight 是调用轨迹 40px 两行时间线容器高度（px）。
	TimelineHeight float32 = 40
	// JobOutputBoxHeight 是后台任务卡片内输出日志区的最大高度（px）。
	JobOutputBoxHeight float32 = 240
	// ScriptEditorWidth 是新建/编辑项目脚本模态弹窗宽度（px）。
	ScriptEditorWidth float32 = 480
	// HighlightDuration 是外部定位某条后台任务后的视觉高亮持续时间。
	HighlightDuration = 2 * time.Second
)

// ClampDetailWidth 将调用轨迹详情抽屉宽度钳位到 [DetailMinWidth, DetailMaxWidth] 区间。
func ClampDetailWidth(width float32) float32 {
	if width <= 0 {
		return DetailDefaultWidth
	}
	if width < DetailMinWidth {
		return DetailMinWidth
	}
	if width > DetailMaxWidth {
		return DetailMaxWidth
	}
	return width
}
