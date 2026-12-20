package markdown

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDuplicateFileChoiceMenuPersistsAndChooses(t *testing.T) {
	chosen := ""
	o := &Options{
		FileLink: func(dest, label string) (FileLink, bool) {
			return FileLink{
				Label: label,
				Choices: []FileLinkChoice{
					{Label: "one/result.md", OnClick: func() { chosen = "one" }},
					{Label: "two/result.md", OnClick: func() { chosen = "two" }},
				},
			}, true
		},
	}
	tt := ui.NewTester(func() { View("[result.md](plume-file:result.md)", o) }, 500, 240)
	link, ok := tt.AccessByRole(ui.RoleLink, "result.md")
	if !ok {
		t.Fatalf("未找到重复文件链接：%+v", tt.AccessAll())
	}
	tt.ClickAt(link.Bounds.Center())
	tt.Frame()
	if tt.SystemMenu() != nil {
		t.Fatalf("重名文件候选菜单应走自绘 PopoverMenuButton，不应弹出系统原生菜单：%v", tt.Menu())
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "one/result.md"); !ok {
		t.Fatalf("候选菜单缺少 one/result.md，texts=%q", tt.Texts())
	}
	two, ok := tt.AccessByRole(ui.RoleMenuItem, "two/result.md")
	if !ok {
		t.Fatalf("候选菜单缺少 two/result.md，texts=%q", tt.Texts())
	}
	tt.ClickAt(two.Bounds.Center())
	tt.Frame()
	if chosen != "two" {
		t.Fatalf("选择候选=%q，期望 two", chosen)
	}
	assertCleanTester(t, tt)
}
