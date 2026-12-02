package markdown

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDuplicateFileChoiceMenuPersistsAndChooses(t *testing.T) {
	chosen := ""
	o := &Options{
		FileLink: func(_ *ui.Context, dest, label string) (FileLink, bool) {
			return FileLink{
				Label: label,
				Choices: []FileLinkChoice{
					{Label: "one/result.md", OnClick: func() { chosen = "one" }},
					{Label: "two/result.md", OnClick: func() { chosen = "two" }},
				},
			}, true
		},
	}
	tt := ui.NewTester(func(c *ui.Context) { View(c, "[result.md](plume-file:result.md)", o) }, 500, 240)
	link, ok := tt.AccessByRole(ui.RoleLink, "result.md")
	if !ok {
		t.Fatalf("未找到重复文件链接：%+v", tt.AccessAll())
	}
	tt.ClickAt(link.Bounds.X+link.Bounds.W/2, link.Bounds.Y+link.Bounds.H/2)
	menu := tt.Menu()
	if len(menu) != 2 || menu[0] != "one/result.md" || menu[1] != "two/result.md" {
		t.Fatalf("候选菜单未跨帧保持：%q", menu)
	}
	if err := tt.ChooseMenuItem("two/result.md"); err != nil {
		t.Fatal(err)
	}
	if chosen != "two" {
		t.Fatalf("选择候选=%q，期望 two", chosen)
	}
}
