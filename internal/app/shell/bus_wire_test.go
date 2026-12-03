// bus_wire_test.go 验证 state.Bus 的全部跨大域函数槽均由 wireBus / ensureBus 完整绑定，杜绝新增槽位遗漏。
package shell

import (
	"reflect"
	"testing"

	"plume/internal/app/state"
)

func assertAllBusFuncsWired(t *testing.T, b state.Bus) {
	t.Helper()
	if !b.Wired {
		t.Fatal("期望 state.Bus.Wired == true")
	}
	v := reflect.ValueOf(b)
	typ := v.Type()
	funcCount := 0
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Kind() != reflect.Func {
			continue
		}
		funcCount++
		if f.IsNil() {
			t.Errorf("state.Bus.%s 未在 wireBus() 中绑定", typ.Field(i).Name)
		}
	}
	if funcCount == 0 {
		t.Fatal("未检测到任何 state.Bus 函数字段")
	}
}

// TestBusWiringCompleteOnNewApp 断言 newApp 返回后 state.Bus 全部函数槽均非 nil。
func TestBusWiringCompleteOnNewApp(t *testing.T) {
	a := newApp(t.TempDir(), nil, state.DefaultPreferences(), nil)
	t.Cleanup(a.close)
	assertAllBusFuncsWired(t, a.Bus)
}

// TestBusWiringCompleteOnEnsureBus 断言裸构 &app{} 经 ensureBus 懒装配后 state.Bus 全部函数槽均非 nil。
func TestBusWiringCompleteOnEnsureBus(t *testing.T) {
	a := &app{}
	a.ensureBus()
	assertAllBusFuncsWired(t, a.Bus)
}
