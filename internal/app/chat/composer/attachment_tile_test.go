// attachment_tile_test.go 验证按本机路径画的附件条（拍档群输入框复用首页附件条）：图片格点开看大图，非图片出文件卡，移除钮回调路径。
package composer

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
)

func TestPathAttachmentStripPreviewsImageAndRemoves(t *testing.T) {
	const img, doc = "/tmp/plume-test/设计稿.png", "/tmp/plume-test/需求.md"
	m := locales.In("zh-Hans")
	a := &state.App{}
	v := newView(a, nil)
	paths := ui.NewSignalFunc([]string{img, doc}, slices.Equal)
	var removed []string
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			v.buildPathAttachmentStrip("strip", paths.Get, func(p string) {
				removed = append(removed, p)
				paths.Set(slices.DeleteFunc(slices.Clone(paths.Peek()), func(x string) bool { return x == p }))
			})
		})
	}, 600, 160)
	settle := func() {
		for range 4 {
			tt.Frame()
		}
	}
	settle()
	click := func(name string) {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("找不到按钮 %q，texts=%q", name, tt.Texts())
		}
		tt.ClickAt(info.Bounds.Center())
		settle()
	}

	if !tt.HasText("需求.md") {
		t.Fatalf("非图片附件应显示成带文件名的卡片，texts=%q", tt.Texts())
	}
	click(m.ChatPreviewImageLabel("设计稿.png"))
	lb := a.MainWindow().Lightbox.PeekActive()
	if lb == nil || len(lb.Images) != 1 || lb.Images[0].Path != img || lb.Index != 0 {
		t.Fatalf("点图片格应打开大图预览且只放图片：%+v", lb)
	}

	click(m.ChatRemoveAttachmentLabel("需求.md"))
	if !slices.Equal(removed, []string{doc}) || tt.HasText("需求.md") {
		t.Fatalf("点移除钮应只移除这一个附件：removed=%v texts=%q", removed, tt.Texts())
	}
}
