// wire_test.go 验证 newApp 装配的控制器、全部垂直业务域 Host、OverlayBuilders、turnhost.Host 与 builtin.Host 零空函数槽。
package shell

import (
	"reflect"
	"testing"

	"plume/internal/app/state"
)

func assertAllHostFieldsWired(t *testing.T, label string, v reflect.Value, seen map[uintptr]bool) {
	t.Helper()
	typ := v.Type()
	checked := 0
	for i := 0; i < v.NumField(); i++ {
		sf := typ.Field(i)
		if !sf.IsExported() {
			continue
		}
		f := v.Field(i)
		fieldName := sf.Name
		switch f.Kind() {
		case reflect.Func:
			checked++
			if f.IsNil() {
				t.Errorf("%s.%s 未在 wireHosts() 中绑定", label, fieldName)
			}
		case reflect.Ptr:
			if f.Type().Elem().Kind() != reflect.Struct {
				continue
			}
			checked++
			if f.IsNil() {
				t.Errorf("%s.%s 嵌套 Host 指针为 nil（未在 wireHosts() 中装配）", label, fieldName)
				continue
			}
			ptr := f.Pointer()
			if !seen[ptr] {
				seen[ptr] = true
				assertAllHostFieldsWired(t, label+"."+fieldName, f.Elem(), seen)
			}
		}
	}
	if checked == 0 {
		t.Fatalf("未检测到任何 %s 函数或嵌套 Host 字段", label)
	}
}

func assertAllFuncFieldsWired(t *testing.T, label string, v reflect.Value) {
	t.Helper()
	assertAllHostFieldsWired(t, label, v, map[uintptr]bool{})
}

// TestWiringCompleteOnNewApp 断言 newApp 返回后控制器、全部 27 个域 Host 与 OverlayBuilders 全部函数槽均非 nil。
func TestWiringCompleteOnNewApp(t *testing.T) {
	a := newApp(t.TempDir(), nil, state.DefaultPreferences(), nil)
	t.Cleanup(a.close)

	if a.sessions == nil || a.turns == nil {
		t.Fatalf("期望 newApp 初始化 sessions/turns 控制器：sessions=%v turns=%v", a.sessions != nil, a.turns != nil)
	}
	assertAllFuncFieldsWired(t, "overlays.OverlayBuilders", reflect.ValueOf(a.overlayBuilders))
	assertAllFuncFieldsWired(t, "settings.providers.Host", reflect.ValueOf(a.settings.providers))
	assertAllFuncFieldsWired(t, "settings.models.Host", reflect.ValueOf(a.settings.models))
	assertAllFuncFieldsWired(t, "settings.appearance.Host", reflect.ValueOf(a.settings.appearance))
	assertAllFuncFieldsWired(t, "settings.storage.Host", reflect.ValueOf(a.settings.storage))
	assertAllFuncFieldsWired(t, "settings.dialog.Host", reflect.ValueOf(a.settings.dialog))
	assertAllFuncFieldsWired(t, "panel.files.Host", reflect.ValueOf(a.panels.files))
	assertAllFuncFieldsWired(t, "panel.preview.Host", reflect.ValueOf(a.panels.preview))
	assertAllFuncFieldsWired(t, "panel.git.Host", reflect.ValueOf(a.panels.git))
	assertAllFuncFieldsWired(t, "panel.plan.Host", reflect.ValueOf(a.panels.plan))
	assertAllFuncFieldsWired(t, "panel.terminal.Host", reflect.ValueOf(a.panels.terminal))
	assertAllFuncFieldsWired(t, "panel.skinstudio.Host", reflect.ValueOf(a.panels.skinstudio))
	assertAllFuncFieldsWired(t, "panel.frame.Host", reflect.ValueOf(a.panels.frame))
	assertAllFuncFieldsWired(t, "sidebar.sessions.Host", reflect.ValueOf(a.sidebar.sessions))
	assertAllFuncFieldsWired(t, "sidebar.projects.Host", reflect.ValueOf(a.sidebar.projects))
	assertAllFuncFieldsWired(t, "sidebar.rail.Host", reflect.ValueOf(a.sidebar.rail))
	assertAllFuncFieldsWired(t, "desktop.annotate.Host", reflect.ValueOf(a.desktop.annotate))
	assertAllFuncFieldsWired(t, "desktop.updater.Host", reflect.ValueOf(a.desktop.updater))
	assertAllFuncFieldsWired(t, "desktop.bridge.Host", reflect.ValueOf(a.desktop.bridge))
	assertAllFuncFieldsWired(t, "desktop.overlays.Host", reflect.ValueOf(a.desktop.overlays))
	assertAllFuncFieldsWired(t, "desktop.windows.Host", reflect.ValueOf(a.desktop.windows))
	assertAllFuncFieldsWired(t, "chat.filelink.Host", reflect.ValueOf(a.chat.filelink))
	assertAllFuncFieldsWired(t, "chat.modelmenu.Host", reflect.ValueOf(a.chat.modelmenu))
	assertAllFuncFieldsWired(t, "chat.markdown.Host", reflect.ValueOf(a.chat.markdown))
	assertAllFuncFieldsWired(t, "chat.cards.Host", reflect.ValueOf(a.chat.cards))
	assertAllFuncFieldsWired(t, "chat.tools.Host", reflect.ValueOf(a.chat.tools))
	assertAllFuncFieldsWired(t, "chat.running.Host", reflect.ValueOf(a.chat.running))
	assertAllFuncFieldsWired(t, "chat.composer.Host", reflect.ValueOf(a.chat.composer))
	assertAllFuncFieldsWired(t, "chat.transcript.Host", reflect.ValueOf(a.chat.transcript))
	assertAllFuncFieldsWired(t, "turnhost.Host", reflect.ValueOf(a.turnHost))
	assertAllFuncFieldsWired(t, "builtin.Host", reflect.ValueOf(a.builtinHost))
}
