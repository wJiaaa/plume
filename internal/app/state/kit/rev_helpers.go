// rev_helpers.go 统一收口主线程单调修订号信号与惰性值信号的读写原语，供 state 根包与 interaction/* 子包共享。
package kit

import "github.com/egoist/mygo/ui"

// EnsureRevSignal 惰性初始化并返回主线程单调修订号信号。
func EnsureRevSignal(slot **ui.Signal[uint64]) *ui.Signal[uint64] {
	if *slot == nil {
		*slot = ui.NewSignal(uint64(0))
	}
	return *slot
}

// BumpRevSignal 在主线程递增修订号信号，必要时先完成惰性初始化。
func BumpRevSignal(slot **ui.Signal[uint64]) {
	sig := EnsureRevSignal(slot)
	sig.Set(sig.Peek() + 1)
}

// BumpExistingRev 仅在修订号信号已被订阅初始化时在主线程递增其值。
func BumpExistingRev(sig *ui.Signal[uint64]) {
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

// WatchExistingRev 读取并订阅已有修订号信号；未初始化时返回 0。
func WatchExistingRev(sig *ui.Signal[uint64]) uint64 {
	if sig == nil {
		return 0
	}
	return sig.Get()
}

// WatchLazySignal 惰性初始化并与字段当前值对齐后建立响应式读取订阅。
func WatchLazySignal[T comparable](sig **ui.Signal[T], cur T) T {
	if *sig == nil {
		*sig = ui.NewSignal(cur)
	}
	return (*sig).Get()
}

// SetLazySignal 在主线程写入目标字段并在信号已存在且值变化时差量推送，返回字段值是否变化。
func SetLazySignal[T comparable](dst *T, sig **ui.Signal[T], next T) bool {
	changed := *dst != next
	*dst = next
	if *sig != nil && (*sig).Peek() != next {
		(*sig).Set(next)
	}
	return changed
}
