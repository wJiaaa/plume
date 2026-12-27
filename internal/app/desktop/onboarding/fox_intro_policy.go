// fox_intro_policy.go 实现 3D 像素狐狸开场动画的启动判定策略、深链识别以及多显示器/极端窗口几何布局计算。
package onboarding

import (
	"image"
	"math"
	"os"
	"strings"
)

const (
	// DefaultMainWindowWidth / DefaultMainWindowHeight 定义主窗口默认逻辑宽高（pt）。
	DefaultMainWindowWidth  = 1240
	DefaultMainWindowHeight = 760
	// MinFoxIntroOverlayWidth / MinFoxIntroOverlayHeight 定义开场透明层可正常播放的最小逻辑尺寸（pt）；
	// 低于此尺寸时动画无法容纳狐狸与玻璃窗，必须放弃开场直接显示主窗口。
	MinFoxIntroOverlayWidth  = 640
	MinFoxIntroOverlayHeight = 420
)

// FoxIntroLaunchInput 汇总决定本次启动是否播放 3D 开场动画的全部环境与偏好输入。
type FoxIntroLaunchInput struct {
	FoxIntroCompleted   bool
	OnboardingCompleted bool
	ForceShowEnv        bool
	SkipEnv             bool
	E2EHiddenEnv        bool
	HasDeepLink         bool
	IsOTARelaunch       bool
	OpenedAtLogin       bool
	ReduceMotion        bool
	GPUAccelerated      bool
}

// FoxIntroLaunchDecision 描述开场启动判定结果及是否需要持久化完成标记。
type FoxIntroLaunchDecision struct {
	ShouldPlay          bool
	ShouldMarkCompleted bool
	Reason              string
}

// FoxIntroEnvFlags 从当前进程环境变量解析开场相关的调试与测试开关。
func FoxIntroEnvFlags() (forceShow, skip, e2eHidden bool) {
	return envTruthy(os.Getenv("PLUME_SHOW_ONBOARDING")),
		envTruthy(os.Getenv("PLUME_SKIP_ONBOARDING")),
		envTruthy(os.Getenv("PLUME_E2E_HIDDEN"))
}

// HasDeepLinkArg 检查命令行参数中是否包含 plume:// 协议深链。
func HasDeepLinkArg(args []string) bool {
	for _, arg := range args {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(arg)), "plume://") {
			return true
		}
	}
	return false
}

// DecideFoxIntroLaunch 以纯函数判定本次启动是否播放 3D 开场动画以及是否应立即落盘完成标记。
// 规则：
//   - 深链、OTA 重启、登录自启动不播且保持未播标记，留待下次用户主动打开；
//   - PLUME_SKIP_ONBOARDING / 默认 PLUME_E2E_HIDDEN 不播且不改写偏好，避免阻断自动化测试；
//   - 无显卡加速或减弱动态效果不播，但将完成标记记为已完成，不再反复尝试或弹旧开始页；
//   - 首次或老用户升级首播时返回 ShouldMarkCompleted=true，便于在开播前先落盘，即使中途强退也不再重播。
func DecideFoxIntroLaunch(in FoxIntroLaunchInput) FoxIntroLaunchDecision {
	// 硬件/无障碍红线优先于一切展示请求，确保无法渲染或偏好减弱动效时绝不强播。
	if !in.GPUAccelerated {
		return FoxIntroLaunchDecision{
			ShouldPlay:          false,
			ShouldMarkCompleted: !in.FoxIntroCompleted,
			Reason:              "no_gpu_acceleration",
		}
	}
	if in.ReduceMotion {
		return FoxIntroLaunchDecision{
			ShouldPlay:          false,
			ShouldMarkCompleted: !in.FoxIntroCompleted,
			Reason:              "reduce_motion",
		}
	}
	// 显式要求预览时最高优先级触发（支持 E2E 隐藏主窗下实测开场）。
	if in.ForceShowEnv {
		return FoxIntroLaunchDecision{
			ShouldPlay:          true,
			ShouldMarkCompleted: !in.FoxIntroCompleted,
			Reason:              "force_show_env",
		}
	}
	if in.SkipEnv {
		return FoxIntroLaunchDecision{
			ShouldPlay:          false,
			ShouldMarkCompleted: false,
			Reason:              "skip_env",
		}
	}
	if in.E2EHiddenEnv {
		return FoxIntroLaunchDecision{
			ShouldPlay:          false,
			ShouldMarkCompleted: false,
			Reason:              "e2e_hidden",
		}
	}
	if in.HasDeepLink {
		return FoxIntroLaunchDecision{
			ShouldPlay:          false,
			ShouldMarkCompleted: false,
			Reason:              "deep_link",
		}
	}
	if in.IsOTARelaunch {
		return FoxIntroLaunchDecision{
			ShouldPlay:          false,
			ShouldMarkCompleted: false,
			Reason:              "ota_relaunch",
		}
	}
	if in.OpenedAtLogin {
		return FoxIntroLaunchDecision{
			ShouldPlay:          false,
			ShouldMarkCompleted: false,
			Reason:              "opened_at_login",
		}
	}
	if in.FoxIntroCompleted {
		return FoxIntroLaunchDecision{
			ShouldPlay:          false,
			ShouldMarkCompleted: false,
			Reason:              "already_completed",
		}
	}
	reason := "first_launch"
	if in.OnboardingCompleted {
		reason = "upgrade_first_launch"
	}
	return FoxIntroLaunchDecision{
		ShouldPlay:          true,
		ShouldMarkCompleted: true,
		Reason:              reason,
	}
}

// DisplaySpec 描述一块物理显示器的全局逻辑坐标范围、工作区范围（已扣除菜单栏与 Dock）与缩放比。
type DisplaySpec struct {
	Bounds    image.Rectangle
	WorkArea  image.Rectangle
	Scale     float64
	IsPrimary bool
}

// FoxIntroLayout 描述开场透明层与主窗口在同一显示器坐标系下的几何映射关系。
type FoxIntroLayout struct {
	Display           DisplaySpec
	LayerRect         image.Rectangle
	TargetWindowLocal image.Rectangle
	GroundPt          float64
	Playable          bool
	Reason            string
}

// ComputeDefaultMainWindowBounds 计算主窗口在无历史位置记录时的初始逻辑矩形（全局左上角坐标系，单位 pt）。
// 规则：
//   - 水平方向对准主显示器整块屏幕正中，不受台前调度侧边条带影响；
//   - 竖直方向对准菜单栏以下、Dock 以上的可用区域正中；
//   - 若目标宽高大于可用区域，先按可用区域缩小后再居中；
//   - 仅当侧边常驻 Dock 会挡住居中后的窗口时，才水平向内让开 Dock。
func ComputeDefaultMainWindowBounds(preferredW, preferredH int, screens []DisplaySpec) image.Rectangle {
	var primary DisplaySpec
	found := false
	for _, s := range screens {
		if s.IsPrimary && !s.Bounds.Empty() {
			primary = s
			found = true
			break
		}
	}
	if !found {
		for _, s := range screens {
			if !s.Bounds.Empty() {
				primary = s
				found = true
				break
			}
		}
	}
	if !found {
		return image.Rectangle{}
	}
	bounds := primary.Bounds
	work := primary.WorkArea
	if work.Empty() {
		work = bounds
	} else {
		work = work.Intersect(bounds)
		if work.Empty() {
			work = bounds
		}
	}

	w, h := preferredW, preferredH
	if w <= 0 {
		w = DefaultMainWindowWidth
	}
	if h <= 0 {
		h = DefaultMainWindowHeight
	}
	if w > work.Dx() {
		w = work.Dx()
	}
	if h > work.Dy() {
		h = work.Dy()
	}

	x := bounds.Min.X + (bounds.Dx()-w)/2
	if x < work.Min.X {
		x = work.Min.X
	}
	if x+w > work.Max.X {
		x = work.Max.X - w
	}
	if x < work.Min.X {
		x = work.Min.X
	}
	y := work.Min.Y + (work.Dy()-h)/2
	return image.Rect(x, y, x+w, y+h)
}

// SelectScreenForWindow 选择与主窗口重合面积最大的显示器；无交集时按窗口中心距离最近选择，再退主屏。
func SelectScreenForWindow(winBounds image.Rectangle, screens []DisplaySpec) (DisplaySpec, bool) {
	if len(screens) == 0 {
		return DisplaySpec{}, false
	}
	bestIdx := -1
	bestArea := 0
	for i, s := range screens {
		inter := winBounds.Intersect(s.Bounds)
		area := inter.Dx() * inter.Dy()
		if area > bestArea {
			bestArea = area
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return screens[bestIdx], true
	}
	cx := float64(winBounds.Min.X+winBounds.Max.X) * 0.5
	cy := float64(winBounds.Min.Y+winBounds.Max.Y) * 0.5
	bestDist := math.MaxFloat64
	for i, s := range screens {
		if s.Bounds.Empty() {
			continue
		}
		sx := math.Max(float64(s.Bounds.Min.X), math.Min(cx, float64(s.Bounds.Max.X)))
		sy := math.Max(float64(s.Bounds.Min.Y), math.Min(cy, float64(s.Bounds.Max.Y)))
		d := math.Hypot(cx-sx, cy-sy)
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return screens[bestIdx], true
	}
	for _, s := range screens {
		if s.IsPrimary && !s.Bounds.Empty() {
			return s, true
		}
	}
	return screens[0], !screens[0].Bounds.Empty()
}

// ResolveFoxIntroLayout 根据主窗口当前真实边界与系统显示器列表，计算开场透明层范围、地面高度及主窗口局部落点。
func ResolveFoxIntroLayout(winBounds image.Rectangle, screens []DisplaySpec) FoxIntroLayout {
	disp, ok := SelectScreenForWindow(winBounds, screens)
	if !ok || disp.Bounds.Empty() {
		return FoxIntroLayout{Playable: false, Reason: "no_display"}
	}
	work := disp.WorkArea
	if work.Empty() {
		work = disp.Bounds
	}
	// 透明层顶部避开系统菜单栏（work.Min.Y），底部延伸至整块屏幕底边以覆盖 Dock 上缘，
	// 地面高度 GroundPt 由屏幕底边与工作区底边之差给出（Dock 常驻时 >0，自动隐藏时为 0）。
	layerTop := work.Min.Y
	if layerTop < disp.Bounds.Min.Y {
		layerTop = disp.Bounds.Min.Y
	}
	layerRect := image.Rect(disp.Bounds.Min.X, layerTop, disp.Bounds.Max.X, disp.Bounds.Max.Y)
	groundPt := float64(disp.Bounds.Max.Y - work.Max.Y)
	if groundPt < 0 {
		groundPt = 0
	}
	layout := FoxIntroLayout{
		Display:  disp,
		GroundPt: groundPt,
	}
	return AdaptFoxIntroLayoutToActualBounds(layout, layerRect, winBounds)
}

// AdaptFoxIntroLayoutToActualBounds 用系统实际授予透明层的 Bounds 重新换算主窗口局部坐标并做最小可播校验。
// 当实际透明层尺寸过小或无法合理容纳主窗口时返回 Playable=false，由调用方直接跳过开场显示主窗口。
func AdaptFoxIntroLayoutToActualBounds(planned FoxIntroLayout, actualLayerBounds, mainWinBounds image.Rectangle) FoxIntroLayout {
	out := planned
	out.LayerRect = actualLayerBounds
	if actualLayerBounds.Dx() < MinFoxIntroOverlayWidth || actualLayerBounds.Dy() < MinFoxIntroOverlayHeight {
		out.Playable = false
		out.Reason = "overlay_too_small"
		return out
	}
	if mainWinBounds.Empty() {
		out.Playable = false
		out.Reason = "empty_main_window"
		return out
	}
	// 若透明层底边被系统压缩高于屏幕底边，同步收缩地面偏移避免狐狸落点偏离可视区底沿。
	if !out.Display.Bounds.Empty() {
		workBottom := out.Display.WorkArea.Max.Y
		if workBottom <= 0 {
			workBottom = out.Display.Bounds.Max.Y
		}
		g := float64(actualLayerBounds.Max.Y - workBottom)
		if g < 0 {
			g = 0
		}
		out.GroundPt = g
	}
	local := image.Rect(
		mainWinBounds.Min.X-actualLayerBounds.Min.X,
		mainWinBounds.Min.Y-actualLayerBounds.Min.Y,
		mainWinBounds.Max.X-actualLayerBounds.Min.X,
		mainWinBounds.Max.Y-actualLayerBounds.Min.Y,
	)
	layerLocal := image.Rect(0, 0, actualLayerBounds.Dx(), actualLayerBounds.Dy())
	// 若主窗口与实际透明层完全不相交（例如跨屏错位或系统把浮层挤到极偏位置），直接放弃播放。
	if local.Intersect(layerLocal).Empty() {
		out.Playable = false
		out.Reason = "window_outside_overlay"
		return out
	}
	// 透明层实际矩形必须完整装下主窗口最终位置和大小（四边都在层内，贴边允许阴影出界）；
	// 装不下时玻璃窗口会被裁切或与真实主窗口错位，直接放弃开场并立即显示主窗口。
	if !local.In(layerLocal) {
		out.Playable = false
		out.Reason = "window_exceeds_overlay"
		return out
	}
	out.TargetWindowLocal = local
	out.Playable = true
	out.Reason = ""
	return out
}
