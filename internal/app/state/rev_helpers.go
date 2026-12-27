// rev_helpers.go 统一收口 state 包内主线程单调修订号信号与惰性值信号的读写原语，消除多文件重复辅助函数。
package state

import "github.com/egoist/mygo/ui"

func ensureRevSignal(slot **ui.Signal[uint64]) *ui.Signal[uint64] {
	if *slot == nil {
		*slot = ui.NewSignal(uint64(0))
	}
	return *slot
}

func bumpRevSignal(slot **ui.Signal[uint64]) {
	sig := ensureRevSignal(slot)
	sig.Set(sig.Peek() + 1)
}

func bumpExistingRev(sig *ui.Signal[uint64]) {
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

func watchExistingRev(sig *ui.Signal[uint64]) uint64 {
	if sig == nil {
		return 0
	}
	return sig.Get()
}

func watchLazySignal[T comparable](sig **ui.Signal[T], cur T) T {
	if *sig == nil {
		*sig = ui.NewSignal(cur)
	}
	return (*sig).Get()
}

func setLazySignal[T comparable](dst *T, sig **ui.Signal[T], next T) bool {
	changed := *dst != next
	*dst = next
	if *sig != nil && (*sig).Peek() != next {
		(*sig).Set(next)
	}
	return changed
}
