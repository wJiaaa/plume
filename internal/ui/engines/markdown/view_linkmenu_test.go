package markdown

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestViewLinkMenu checks that Options.LinkMenu gives each link with a
// destination a context menu of its own, told which link it is, in View
// and in Stream, while the text around it, links to #a-heading, footnote
// references and a link still being written keep the menu of the
// Selectable container around the view.
func TestViewLinkMenu(t *testing.T) {
	const src = "# Top\n\nIntro text.\n\nSee [plan.md](file:///proj/plan.md), [notes](notes.md) and [up](#top).[^1]\n\n[^1]: A note.\n\nNow [half](file:///pr"
	linkMenu := []string{"Copy Path", "Reveal in Finder", "-", "Copy", "-", "Select All"}
	outer := []string{"Quote", "-", "Copy", "-", "Select All"}
	for _, stream := range []bool{false, true} {
		var asked, copied []string
		o := &Options{
			ShareSelection: true,
			Reveal:         &Reveal{Unit: AtOnce},
			LinkMenu: func(m *ui.Menu, url string) {
				asked = append(asked, url)
				m.Item("Copy Path").OnClick(func() { copied = append(copied, url) })
				m.Item("Reveal in Finder")
				m.Separator()
				m.EditItems()
			},
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(10)).Selectable().ContextMenu(func(m *ui.Menu) {
				m.Item("Quote")
				m.Separator()
				m.EditItems()
			}).Children(func() {
				if stream {
					Stream(src, false, o)
				} else {
					View(src, o)
				}
			})
		}, 600, 400)
		for _, s := range []string{"plan.md", "notes"} {
			rightClickLink(t, tt, s)
			if !slices.Equal(tt.Menu(), linkMenu) {
				t.Errorf("stream %v: menu of %q %q, want %q", stream, s, tt.Menu(), linkMenu)
			}
			if err := tt.ChooseMenuItem("Copy Path"); err != nil {
				t.Fatal(err)
			}
		}
		if want := []string{"file:///proj/plan.md", "notes.md"}; !slices.Equal(copied, want) {
			t.Errorf("stream %v: Copy Path got %q, want %q", stream, copied, want)
		}
		// 静态段落与锚点/脚注/未闭合链接均保留外层容器的右键菜单。
		if err := tt.RightClick("Intro text."); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(tt.Menu(), outer) {
			t.Errorf("stream %v: menu of Intro text. %q, want %q", stream, tt.Menu(), outer)
		}
		tt.CloseMenu()
		for _, s := range []string{"up", "[1]"} {
			rightClickLink(t, tt, s)
			if !slices.Equal(tt.Menu(), outer) {
				t.Errorf("stream %v: menu of %q %q, want %q", stream, s, tt.Menu(), outer)
			}
			tt.CloseMenu()
		}
		if stream {
			rightClickText(t, tt, "Now half", "half")
			if !slices.Equal(tt.Menu(), outer) {
				t.Errorf("stream %v: menu of half %q, want %q", stream, tt.Menu(), outer)
			}
			tt.CloseMenu()
		}
		for _, url := range asked {
			if url != "file:///proj/plan.md" && url != "notes.md" {
				t.Errorf("stream %v: LinkMenu asked for %q", stream, url)
			}
		}
		assertCleanTester(t, tt)
	}
}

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
