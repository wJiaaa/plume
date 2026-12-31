// local_upload_test.go 验证本地插件目录选择器的多语言标题与缺失对话框报错文案。
package marketops

import (
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/infra/locales"
)

func TestPickLocalPluginDirAsyncLocalizedMessages(t *testing.T) {
	tt := ui.NewTester(func() {}, 10, 10)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("en")
	hub := &stateext.HubState{}
	PickLocalPluginDirAsync(&state.App{}, hub, func(string) {}, nil)
	if want := locales.In("en").ExtLocalUploadDirPickerUnsupported(); hub.ActionError != want {
		t.Fatalf("英文态缺目录选择器错误未本地化：got=%q want=%q", hub.ActionError, want)
	}

	gotTitle := make(chan string, 1)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	defer rt.Close(time.Second, nil, nil)
	app := &state.App{RT: rt}
	app.Host.OpenDirDialog = func(opts mygo.OpenDialogOptions) ([]string, error) {
		gotTitle <- opts.Title
		return nil, nil
	}
	PickLocalPluginDirAsync(app, hub, func(string) {}, nil)
	select {
	case title := <-gotTitle:
		if want := locales.In("en").ExtLocalUploadSelectDirTitle(); title != want {
			t.Fatalf("英文态本地插件目录选择标题未本地化：got=%q want=%q", title, want)
		}
		for _, r := range title {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("英文态本地插件目录选择标题残留中文：%q", title)
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待 OpenDirDialog 调用超时")
	}
}
