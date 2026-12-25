// chrome.go 计算主窗口顶行各平台的窗口按钮让位几何，屏蔽平台差异供顶行与面板布局统一读取。
package kit

import (
	"runtime"

	"github.com/egoist/mygo/ui"
)

// WindowCaptionButtonWidth 是 Windows 自绘窗口控制按钮（最小化、最大化/还原、关闭）的统一宽度。
const WindowCaptionButtonWidth float32 = 46

// WindowChrome 描述主窗口顶行在指定平台与框架 TitleBar 下的窗口按钮让位信息。
type WindowChrome struct {
	// LeftInset 是顶行左侧需要为系统窗口按钮让出的宽度。
	LeftInset float32
	// RightInset 是顶行右侧需要为系统或自绘窗口按钮让出的宽度。
	RightInset float32
	// NavStartX 是顶行左侧第一个导航按钮的起始 X 坐标。
	NavStartX float32
	// CustomButtons 报告是否由应用自绘右上角窗口控制按钮（仅 Windows 为 true）。
	CustomButtons bool
}

// ResolveWindowChrome 根据目标平台标识（为空时回退 runtime.GOOS）与框架 TitleBar 计算主窗口顶行占位。
// 规则：
//   - macOS：左让位取 bar.Left，左有按钮时从 bar.Left+10 开始；bar.Left==0（全屏）从 12 开始；右让位 0。
//   - Windows：自绘三枚 46px 按钮，右让位 138，左让位 0，左侧从 12 开始。
//   - Linux 及其他：左右让位直接取 bar.Left、bar.Right；左有按钮时从 bar.Left+10 开始，否则从 12 开始。
func ResolveWindowChrome(goos string, bar ui.TitleBar) WindowChrome {
	if goos == "" {
		goos = runtime.GOOS
	}
	switch goos {
	case "darwin":
		left := max(float32(0), bar.Left)
		navStartX := float32(12)
		if left > 0 {
			navStartX = left + 10
		}
		return WindowChrome{
			LeftInset:  left,
			RightInset: 0,
			NavStartX:  navStartX,
		}
	case "windows":
		return WindowChrome{
			LeftInset:     0,
			RightInset:    WindowCaptionButtonWidth * 3,
			NavStartX:     12,
			CustomButtons: true,
		}
	default:
		left := max(float32(0), bar.Left)
		navStartX := float32(12)
		if left > 0 {
			navStartX = left + 10
		}
		return WindowChrome{
			LeftInset:  left,
			RightInset: max(float32(0), bar.Right),
			NavStartX:  navStartX,
		}
	}
}
