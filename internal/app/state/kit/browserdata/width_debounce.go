// width_debounce.go 提供网页内嵌卡片与侧栏预览共用的 140ms 拖宽防抖状态机，拖宽时先停在旧宽度、停手后再重排网页。
package browserdata

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

const resizeDebounce = 140 * time.Millisecond

// WidthRenderState 记录网页容器当前生效的渲染宽度与是否处于拖宽防抖期。
type WidthRenderState struct {
	EffectiveW float32
	Debouncing bool
}

// WidthDebouncer 维护单个网页视图的宽度提交、140ms 拖宽防抖定时器与响应式 WidthRenderState 信号（主线程独占）。
type WidthDebouncer struct {
	ctx         *ui.Context
	committedW  float32
	pendingW    float32
	timerCancel func()
	disposed    bool
	sig         *ui.Signal[WidthRenderState]
}

// NewWidthDebouncer 以初始宽度创建拖宽防抖控制器并初始化响应式宽度信号。
func NewWidthDebouncer(ctx *ui.Context, initW float32) *WidthDebouncer {
	return &WidthDebouncer{
		ctx:        ctx,
		committedW: initW,
		pendingW:   initW,
		sig:        ui.NewSignal(WidthRenderState{EffectiveW: initW}),
	}
}

// State 返回响应式宽度渲染状态快照，供视图订阅读取。
func (d *WidthDebouncer) State() WidthRenderState {
	if d == nil || d.sig == nil {
		return WidthRenderState{}
	}
	return d.sig.Get()
}

// Cancel 取消在途防抖定时器，防止视图销毁或直接提交宽度后迟到回调覆盖。
func (d *WidthDebouncer) Cancel() {
	if d == nil || d.timerCancel == nil {
		return
	}
	d.timerCancel()
	d.timerCancel = nil
}

// Dispose 标记宿主已销毁并取消在途防抖定时器，阻断后续延迟提交。
func (d *WidthDebouncer) Dispose() {
	if d == nil {
		return
	}
	d.disposed = true
	d.Cancel()
}

// Commit 立即提交生效宽度并退出防抖态。
func (d *WidthDebouncer) Commit(w float32) {
	if d == nil {
		return
	}
	d.Cancel()
	if w > 0 {
		d.committedW, d.pendingW = w, w
	}
	if d.sig != nil {
		d.sig.Set(WidthRenderState{EffectiveW: d.committedW})
	}
}

// Update 处理容器宽度变化：debounce 为 false、未初始化或变化不足 1px 时立即贴合，否则延迟 140ms 提交。
func (d *WidthDebouncer) Update(nextW float32, debounce bool) {
	if d == nil || d.disposed || nextW <= 0 {
		return
	}
	if !debounce || d.committedW <= 0 || math.Abs(float64(nextW-d.committedW)) < 1 {
		d.Commit(nextW)
		return
	}
	d.pendingW = nextW
	if d.sig != nil {
		d.sig.Set(WidthRenderState{EffectiveW: d.committedW, Debouncing: true})
	}
	d.Cancel()
	if d.ctx == nil {
		d.Commit(nextW)
		return
	}
	d.timerCancel = d.ctx.After(resizeDebounce, func() {
		if !d.disposed {
			d.Commit(d.pendingW)
		}
	})
}
