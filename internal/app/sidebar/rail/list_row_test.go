package rail

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

// 插件侧栏行与会话行同款：画名称与相对时间，左键走 OnClick，右键走 OnMenu。
func TestListRowDrawsSessionStyleRowAndRoutesClicks(t *testing.T) {
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	a := &state.App{}
	clicks, menus := 0, 0
	at := time.Now().Add(-5 * time.Minute).UnixMilli()
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ListRow(a)(pluginsurface.ListRowSpec{
			Key:       "row-x",
			Title:     func() string { return "小狐" },
			Status:    func() pluginsurface.RowStatus { return pluginsurface.RowUnread },
			UpdatedAt: func() int64 { return at },
			OnClick:   func() { clicks++ },
			OnMenu:    func(ui.Point) { menus++ },
		})
	}, 300, 80)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	m := locales.In("zh-Hans")
	age := kit.SessionAgeFor(m, time.UnixMilli(at), time.Now())
	if !tester.HasText("小狐") || !tester.HasText(age) {
		t.Fatalf("应画出名称与相对时间 %q，texts=%q", age, tester.Texts())
	}
	if err := tester.Click("小狐"); err != nil || clicks != 1 {
		t.Fatalf("左键应走 OnClick：err=%v clicks=%d", err, clicks)
	}
	if err := tester.RightClick("小狐"); err != nil || menus != 1 {
		t.Fatalf("右键应走 OnMenu：err=%v menus=%d", err, menus)
	}
}
