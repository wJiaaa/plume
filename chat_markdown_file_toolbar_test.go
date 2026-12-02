package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"plume/internal/markdown"
	"plume/internal/ui/icons"
)

// 键盘导航无需悬停等待；窗口顶边的操作栏朝下出现，以免被裁掉。
func TestFileActionsKeyboardAtTopEdge(t *testing.T) {
	fired := 0
	o := &markdown.Options{FileActionBar: testFileActionBar, FileLink: func(c *ui.Context, dest, label string) (markdown.FileLink, bool) {
		return markdown.FileLink{Actions: []markdown.FileLinkAction{{Label: "打开方式", Icon: icons.ExternalLink, OnClick: func() { fired++ }}}}, true
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(4, 8).Children(func() { markdown.View(c, "[file.go](file.go)", o) })
	}, 240, 100)
	tt.Move(220, 90)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	btn, ok := tt.Access("打开方式")
	file, found := tt.Find("file.go")
	if !ok || !found || btn.Bounds.Y < file.Y+file.H {
		t.Fatalf("键盘到达顶边文件签后应立即在下方显示按钮：link=%v button=%+v", file, btn)
	}
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyEnter)
	if fired != 1 {
		t.Fatal("应能用 Tab 进入操作栏并用回车激活按钮")
	}
}

// 从签移过间隙悬停再点击，必须只改变当前出口的底色，不能触发下面的文件签。
func TestFileActionsPointerCrossing(t *testing.T) {
	opened, fired := 0, 0
	o := &markdown.Options{FileActionBar: testFileActionBar, FileLink: func(c *ui.Context, dest, label string) (markdown.FileLink, bool) {
		return markdown.FileLink{OnClick: func() { opened++ }, Actions: []markdown.FileLinkAction{
			{Label: "外部打开", Icon: icons.ExternalLink, OnClick: func() { fired++ }},
			{Label: "显示文件", Icon: icons.CornerUpRight, OnClick: func() { t.Error("点中了相邻按钮") }},
		}}, true
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(62, 20).Children(func() { markdown.View(c, "[example.go](example.go)", o) })
	}, 360, 180)
	r, ok := tt.Find("example.go")
	if !ok {
		t.Fatal("未找到文件签")
	}
	tt.Move(r.X+8, r.Y+r.H/2)
	tt.Advance(250 * time.Millisecond)
	b, ok := tt.Access("外部打开")
	if !ok {
		t.Fatal("悬停文件签后按钮应可见且有读屏名")
	}
	x, y := b.Bounds.X+4, b.Bounds.Y+4
	idle := tt.Image().RGBAAt(int(x), int(y))
	tt.Move(x, r.Y-2)
	tt.Frame()
	tt.Move(x, y)
	tt.Advance(240 * time.Millisecond)
	if hover := tt.Image().RGBAAt(int(x), int(y)); idle == hover {
		t.Errorf("移到按钮内背景没有变化：%v", hover)
	}
	tt.Press(x, y)
	tt.Advance(150 * time.Millisecond)
	tt.Release(x, y)
	tt.Frame()
	if fired != 1 || opened != 0 {
		t.Fatalf("预期只触发目标按钮一次，实际按钮 %d，文件签 %d", fired, opened)
	}
	tt.Move(345, 165)
	tt.Advance(240 * time.Millisecond)
	if _, ok := tt.Access("外部打开"); ok {
		t.Fatal("离开后隐藏按钮不应拦截正文或留在无障碍树里")
	}
}

func testFileActionBar(c *ui.Context, link ui.Element, actions []markdown.FileLinkAction, start int) {
	markdownFileActionBar(c, link, actions, start, plumePalette(false, ui.Hex("#339cff"), 0), false)
}
