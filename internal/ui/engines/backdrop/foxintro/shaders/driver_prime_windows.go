// driver_prime_windows.go 在后台把每个着色器各画一次，让显卡驱动提前编译并留下缓存，核心入口为 PrimeDriver。
package shaders

import (
	"context"
	"errors"
	"image"
	"runtime"
	"sync"
	"syscall"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PrimesDriver 表示字节码编好之后，显卡驱动第一次用到每个着色器时还要自己再编译一遍。
// 老核显上全部加起来要一分多钟，而且会卡住正在画画的线程，所以必须先在后台画过才能开演；
// 驱动会把结果存盘，同一台机器以后启动只要零点几秒。
const PrimesDriver = true

var (
	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	procCurrentThread     = kernel32.NewProc("GetCurrentThread")
	procSetThreadPriority = kernel32.NewProc("SetThreadPriority")
)

// PrimeDriver 用几条低优先级线程各画一次 draws，每项应只用一个着色器；每条线程各有自己的显卡设备，不碰主窗口用的那一份。
// 老核显（i5 四核 + UHD）上实测：四条线程约 87 秒，一条约 138 秒，两种做法主窗口都不掉帧，所以并行。
func PrimeDriver(ctx context.Context, draws []func(*ui.Painter)) error {
	errs := make([]error, len(draws))
	slots := make(chan struct{}, max(1, runtime.NumCPU()/2))
	var wg sync.WaitGroup
	for i, draw := range draws {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			errs[i] = drawOffscreen(ctx, draw)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// drawOffscreen 把一个着色器画到看不见的画布上。每次只画一帧：分成多帧时，离屏渲染会跳过看起来没变化的帧。
func drawOffscreen(ctx context.Context, draw func(*ui.Painter)) error {
	// 故意不解锁：协程结束时这条降过优先级的线程随之退出，不会还给别的协程用。
	runtime.LockOSThread()
	const belowNormal = ^uintptr(0) // THREAD_PRIORITY_BELOW_NORMAL，即 -1
	thread, _, _ := procCurrentThread.Call()
	// 降不了优先级只是会和界面抢一点处理器，不影响结果，忽略返回值。
	_, _, _ = procSetThreadPriority.Call(thread, belowNormal)

	comp := render.Composition{
		Width: 4, Height: 4, Frames: 1, Transparent: true,
		View: func(render.Frame) {
			ui.Box().Style(style.Width(4), style.Height(4)).Draw(func(p *ui.Painter, _ ui.Rect) {
				ui.NewCanvas(4, 4).Draw(p, draw)
			})
		},
	}
	return render.Frames(ctx, comp, render.Options{Renderer: render.GPU, Workers: 1}, func(int, *image.RGBA) error { return nil })
}
