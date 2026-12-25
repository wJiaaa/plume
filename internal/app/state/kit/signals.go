// signals.go 管理应用分域版本信号，统一主线程细粒度响应式订阅与通知。
package kit

import "github.com/egoist/mygo/ui"

// UIDomain 标识主窗口中可独立订阅的细粒度渲染域，状态变更仅触发对应域的保留模式子树更新。
type UIDomain uint8

const (
	DomainTheme UIDomain = iota
	DomainLayout
	DomainSidebar
	DomainChat
	DomainComposer
	DomainPanel
	DomainSettings
	DomainOverlays
	DomainPlugins
	DomainEditors
	domainCount
)

// UISignals 是主线程独占的分域版本号信号表（零锁、零值可用、按域惰性分配）。
// 各大物理区域仅订阅自身域信号，实现流式输出与局部交互时的零无关重绘。
type UISignals struct {
	sigs         [domainCount]*ui.Signal[uint64]
	batchDepth   int
	pendingMask  uint16
	pendingOrder [domainCount]UIDomain
	pendingCount int
	pendingAll   bool
}

// Signal 返回指定渲染域的单调递增版本号信号（首次读取时惰性创建）。
func (u *UISignals) Signal(d UIDomain) *ui.Signal[uint64] {
	if u == nil || d >= domainCount {
		return nil
	}
	if u.sigs[d] == nil {
		u.sigs[d] = ui.NewSignal[uint64](0)
	}
	return u.sigs[d]
}

// Watch 在当前响应式上下文中读取目标渲染域版本号以建立细粒度依赖，返回当前修订号。
func (u *UISignals) Watch(d UIDomain) uint64 {
	if sig := u.Signal(d); sig != nil {
		return sig.Get()
	}
	return 0
}

// Batch 在主线程复合状态提交期间合并所有 Notify 调用（支持嵌套），
// 因为 MyGo Signal.Set 会同步触发 ui.Watch，所以须等整个事务提交完成后再统一刷出，防止半提交态导致动画误判或界面撕裂。
func (u *UISignals) Batch(fn func()) {
	if fn == nil {
		return
	}
	if u == nil {
		fn()
		return
	}
	u.batchDepth++
	defer func() {
		u.batchDepth--
		if u.batchDepth > 0 {
			return
		}
		all := u.pendingAll
		mask := u.pendingMask
		order := u.pendingOrder
		count := u.pendingCount
		u.pendingAll = false
		u.pendingMask = 0
		u.pendingCount = 0
		for i := 0; i < count; i++ {
			sig := u.Signal(order[i])
			sig.Set(sig.Peek() + 1)
		}
		if all {
			for i := UIDomain(0); i < domainCount; i++ {
				if mask&(uint16(1)<<uint(i)) != 0 {
					continue
				}
				if sig := u.sigs[i]; sig != nil {
					sig.Set(sig.Peek() + 1)
				}
			}
		}
	}()
	fn()
}

// Notify 递增目标渲染域修订号；空参数时唤醒全部已订阅域。
func (u *UISignals) Notify(domains ...UIDomain) {
	if u == nil {
		return
	}
	if u.batchDepth > 0 {
		if len(domains) == 0 {
			u.pendingAll = true
			return
		}
		for _, d := range domains {
			if d < domainCount {
				bit := uint16(1) << uint(d)
				if u.pendingMask&bit == 0 {
					u.pendingMask |= bit
					u.pendingOrder[u.pendingCount] = d
					u.pendingCount++
				}
			}
		}
		return
	}
	if len(domains) == 0 {
		for i := UIDomain(0); i < domainCount; i++ {
			if sig := u.sigs[i]; sig != nil {
				sig.Set(sig.Peek() + 1)
			}
		}
		return
	}
	for _, d := range domains {
		if d < domainCount {
			sig := u.Signal(d)
			sig.Set(sig.Peek() + 1)
		}
	}
}
