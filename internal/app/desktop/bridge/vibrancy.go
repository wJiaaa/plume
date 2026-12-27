// vibrancy.go 封装跨平台主窗口系统材质映射、Windows 11 隐藏创建防竞态编排与窗口材质能力绑定。
package bridge

import (
	"runtime"

	"github.com/egoist/mygo"

	"plume/internal/app/state"
)

// windowsSystemBackdropMinBuild 是 Windows 11 22H2 最低构建号（DWMWA_SYSTEMBACKDROP_TYPE 生效门槛）。
const windowsSystemBackdropMinBuild uint32 = 22621

// MainWindowVibrancyPlan 描述主窗口创建期及创建后的系统材质初始化与显隐编排方案（对 bridge 外保持不透明）。
type MainWindowVibrancyPlan struct {
	goos           string
	material       mygo.Vibrancy
	clearInitial   bool
	showAfterSetup bool
}

type vibrancyWindow interface {
	NativeHandle() uintptr
	SetVibrancy(mygo.Vibrancy)
	Show()
}

// windowsSupportsSystemBackdrop 依据 Windows 主版本号与构建号判断系统是否支持 22H2+ 系统材质。
func windowsSupportsSystemBackdrop(major, build uint32) bool {
	if major > 10 {
		return true
	}
	return major == 10 && build >= windowsSystemBackdropMinBuild
}

// mainWindowVibrancyMaterial 返回指定平台与 Windows 版本下主窗口应使用的系统材质。
// macOS 使用 VibrancyHUD；Windows 11 22H2+ 使用 VibrancyTabbed（Mica Alt，禁用 Acrylic）；其余平台返回 VibrancyNone。
func mainWindowVibrancyMaterial(goos string, winMajor, winBuild uint32) mygo.Vibrancy {
	switch goos {
	case "darwin":
		return mygo.VibrancyHUD
	case "windows":
		if windowsSupportsSystemBackdrop(winMajor, winBuild) {
			return mygo.VibrancyTabbed
		}
		return mygo.VibrancyNone
	default:
		return mygo.VibrancyNone
	}
}

// PrepareMainWindowVibrancy 按当前运行平台与用户偏好配置主窗口创建参数并返回创建后收尾方案。
// 在 Windows 11 22H2+ 下无论初始偏好开关，一律以隐藏窗口申请 VibrancyTabbed 使 WS_EX_NOREDIRECTIONBITMAP 生效，
// 待句柄绑定探测 DComp 实际能力并在降级或偏好关闭时调用 SetVibrancy(VibrancyNone) 后再决定是否 Show，
// 规避建窗或 SetVibrancy 内部 settleShow 抢先显窗。
func PrepareMainWindowVibrancy(options *mygo.WindowOptions, prefEnabled, e2eHidden bool) MainWindowVibrancyPlan {
	var major, build uint32
	if runtime.GOOS == "windows" {
		major, build = currentWindowsVersion()
	}
	return planMainWindowVibrancy(options, runtime.GOOS, major, build, prefEnabled, e2eHidden)
}

func planMainWindowVibrancy(
	options *mygo.WindowOptions,
	goos string,
	winMajor, winBuild uint32,
	prefEnabled, e2eHidden bool,
) MainWindowVibrancyPlan {
	if options == nil {
		return MainWindowVibrancyPlan{goos: goos}
	}
	material := mainWindowVibrancyMaterial(goos, winMajor, winBuild)
	plan := MainWindowVibrancyPlan{
		goos:     goos,
		material: material,
	}
	options.Hidden = e2eHidden
	switch goos {
	case "darwin":
		if prefEnabled {
			options.Vibrancy = material
		} else {
			options.Vibrancy = mygo.VibrancyNone
		}
	case "windows":
		if material == mygo.VibrancyNone {
			options.Vibrancy = mygo.VibrancyNone
			return plan
		}
		// 因为 Windows 仅在建窗期按 Vibrancy 非空决定 WS_EX_NOREDIRECTIONBITMAP 且该样式终身不可热改，
		// 且无论偏好开关都须在 BindMainWindowVibrancy 先经 NativeHandle 探测 DComp 能力并在降级或偏好关闭时回退 SetVibrancy(VibrancyNone)，
		// 所以 Win11 22H2+ 一律隐藏建窗后再统一 Show（保留 PLUME_E2E_HIDDEN），防止 WARP/DComp 降级时 settleShow 抢先显窗。
		options.Vibrancy = material
		options.Hidden = true
		plan.clearInitial = !prefEnabled
		plan.showAfterSetup = !e2eHidden
	default:
		options.Vibrancy = mygo.VibrancyNone
	}
	return plan
}

// BindMainWindowVibrancy 在主窗口创建并完成桥接绑定后，探测真实窗口材质能力、写入三态能力标记、
// 按需绑定 Host.SetVibrancy，并在隐藏初始化流程收尾时显式显示窗口（严守 PLUME_E2E_HIDDEN）。
func BindMainWindowVibrancy(win *mygo.Window, a *state.App, plan MainWindowVibrancyPlan) bool {
	if win == nil {
		return bindMainWindowVibrancy(nil, a, plan, hwndHasNoRedirectionBitmap)
	}
	return bindMainWindowVibrancy(win, a, plan, hwndHasNoRedirectionBitmap)
}

func bindMainWindowVibrancy(
	win vibrancyWindow,
	a *state.App,
	plan MainWindowVibrancyPlan,
	hasNoRedirect func(uintptr) bool,
) bool {
	capable := false
	switch plan.goos {
	case "darwin":
		capable = plan.material != mygo.VibrancyNone
	case "windows":
		// Windows 上仅当建窗实际挂上 WS_EX_NOREDIRECTIONBITMAP（即 build ≥ 22621 且 DirectComposition 成功）才具备材质能力。
		capable = plan.material != mygo.VibrancyNone && win != nil && hasNoRedirect != nil && hasNoRedirect(win.NativeHandle())
	}
	// Windows 11 偏好关闭或 DirectComposition 降级（无 WS_EX_NOREDIRECTIONBITMAP）时都必须调用 SetVibrancy(VibrancyNone)，
	// 因为建窗期已触发底层 SetVibrancy("tabbed")，不回退会在非合成窗口上残留 extendGlass/DWM 材质态并抑制顶部阴影。
	clearWinVibrancy := plan.clearInitial || (plan.goos == "windows" && plan.material != mygo.VibrancyNone && !capable)
	if clearWinVibrancy && win != nil {
		win.SetVibrancy(mygo.VibrancyNone)
	}
	if a != nil {
		a.SetWindowVibrancySupported(capable)
		if capable && win != nil {
			material := plan.material
			a.Host.SetVibrancy = func(on bool) {
				if on {
					win.SetVibrancy(material)
					return
				}
				win.SetVibrancy(mygo.VibrancyNone)
			}
		} else {
			a.Host.SetVibrancy = nil
		}
	}
	if plan.showAfterSetup && win != nil {
		win.Show()
	}
	return capable
}
