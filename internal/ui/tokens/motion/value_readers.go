// value_readers.go 提供静态值、回调函数与 MyGo 响应式信号/Memo 的统一泛型读取器适配原语，
// 核心入口为 BoolValueReader、Float32ValueReader 与 IntValueReader。
package motion

import "github.com/egoist/mygo/ui"

// Float32Value 约束静态 float32、函数、信号或 Memo，用于布局与动效组件的响应式数值入参。
type Float32Value interface {
	float32 | func() float32 | *ui.Signal[float32] | *ui.Memo[float32]
}

// IntValue 约束静态 int、函数、信号或 Memo，用于行数与计数类响应式入参。
type IntValue interface {
	int | func() int | *ui.Signal[int] | *ui.Memo[int]
}

// BoolValueReader 将静态 bool、函数、Signal、Memo 或 Async 统一解包为读取函数与静态判定；
// 传入 nil 函数或空指针时安全退化为静态 false（isStatic=true），避免运行期解引用 panic。
func BoolValueReader[V ui.BoolValue](v V) (read func() bool, staticVal bool, isStatic bool) {
	switch x := any(v).(type) {
	case bool:
		return func() bool { return x }, x, true
	case func() bool:
		if x == nil {
			return func() bool { return false }, false, true
		}
		return x, false, false
	case *ui.Signal[bool]:
		if x == nil {
			return func() bool { return false }, false, true
		}
		return x.Get, false, false
	case *ui.Memo[bool]:
		if x == nil {
			return func() bool { return false }, false, true
		}
		return x.Get, false, false
	case *ui.Async[bool]:
		if x == nil {
			return func() bool { return false }, false, true
		}
		return x.Get, false, false
	default:
		return func() bool { return false }, false, true
	}
}

// Float32ValueReader 将静态 float32、函数、Signal 或 Memo 统一解包为读取函数与静态判定；
// 传入 nil 函数或空指针时安全退化为静态 0（isStatic=true）。
func Float32ValueReader[V Float32Value](v V) (read func() float32, staticVal float32, isStatic bool) {
	switch x := any(v).(type) {
	case float32:
		return func() float32 { return x }, x, true
	case func() float32:
		if x == nil {
			return func() float32 { return 0 }, 0, true
		}
		return x, 0, false
	case *ui.Signal[float32]:
		if x == nil {
			return func() float32 { return 0 }, 0, true
		}
		return x.Get, 0, false
	case *ui.Memo[float32]:
		if x == nil {
			return func() float32 { return 0 }, 0, true
		}
		return x.Get, 0, false
	default:
		return func() float32 { return 0 }, 0, true
	}
}

// IntValueReader 将静态 int、函数、Signal 或 Memo 统一解包为读取函数与静态判定；
// 传入 nil 函数或空指针时安全退化为静态 0（isStatic=true）。
func IntValueReader[N IntValue](v N) (read func() int, staticVal int, isStatic bool) {
	switch x := any(v).(type) {
	case int:
		return func() int { return x }, x, true
	case func() int:
		if x == nil {
			return func() int { return 0 }, 0, true
		}
		return x, 0, false
	case *ui.Signal[int]:
		if x == nil {
			return func() int { return 0 }, 0, true
		}
		return x.Get, 0, false
	case *ui.Memo[int]:
		if x == nil {
			return func() int { return 0 }, 0, true
		}
		return x.Get, 0, false
	default:
		return func() int { return 0 }, 0, true
	}
}
