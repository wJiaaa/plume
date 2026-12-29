// arm_clearance_test.go 提供正式开场测试共用的屏幕规格与场景构造（逐帧手臂穿模扫描已移至 //go:build visual）。
package foxintro

// armTestScreens 是四种常见 mac 屏幕的逻辑尺寸（宽、高），窗口都是 1240×760 居中。
var armTestScreens = [][2]float64{{1470, 956}, {1728, 1117}, {1920, 1080}, {2560, 1440}}

func armTestSceneConfig(screen [2]float64) SceneConfig {
	const scale, menuBar, winW, winH = 2.0, 33.0, 1240.0, 760.0
	canvasH := screen[1] - menuBar
	return SceneConfig{
		CanvasW: int(screen[0] * scale),
		CanvasH: int(canvasH * scale),
		Scale:   scale,
		TargetWindow: [4]float64{
			(screen[0] - winW) / 2 * scale, (canvasH - winH) / 2 * scale, winW * scale, winH * scale,
		},
		SeatWindow:    [2]float64{1860, 620},
		LandingCellPx: 3.0,
		Radius:        16,
		FoxScale:      1,
		BlankColor:    DefaultLightBlankColor(),
		WindowVisual:  DefaultWindowVisualConfig(true, winW, winH),
	}
}
