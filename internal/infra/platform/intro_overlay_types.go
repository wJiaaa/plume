// intro_overlay_types.go 定义跨平台开场浮层所需的窗口原生红绿灯几何快照。
package platform

// TrafficLightsGeometry 描述 macOS 主窗口左上角三枚系统控制圆点在窗口左上角逻辑坐标系中的中心与半径（单位：pt）。
type TrafficLightsGeometry struct {
	CenterX [3]float64
	CenterY float64
	Radius  float64
	Valid   bool
}
