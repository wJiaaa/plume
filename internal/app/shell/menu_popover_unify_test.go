// menu_popover_unify_test.go 守护全站生产代码零原生 Element.Menu(func 调用、
// 主窗/设置页下拉与右键菜单均走自研 overlay.Popover 或 MyGo PopoverMenus（零系统 NSMenu），
// 并在显式设置 PLUME_DUMP_MENU_SHOTS 时输出明暗双主题无头交互截图供视觉审计。
package shell

import (
	"fmt"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/workspace/project"
)

func dumpTheme() string {
	if os.Getenv("PLUME_DUMP_BOTS_DARK") == "1" {
		return "dark"
	}
	return "light"
}

func dumpMenuShot(t *testing.T, dir, name string, tt *ui.Tester) {
	t.Helper()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	p := filepath.Join(dir, name+".png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create %s: %v", p, err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode %s: %v", p, err)
	}
}

func TestNoNativeDropdownMenuInProductionCode(t *testing.T) {
	root := filepath.Join("..", "..")
	var hits []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, ".Menu(func") {
				hits = append(hits, fmt.Sprintf("%s:%d: %s", path, i+1, strings.TrimSpace(line)))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal failed: %v", err)
	}
	if len(hits) > 0 {
		t.Fatalf("生产代码禁止回退使用原生 Element.Menu(func（请改用 form.SelectMenu 或 overlay.Popover）：\n%s", strings.Join(hits, "\n"))
	}
}

func TestMenuUnifySettingsDropdownsAndComposerContextMenu(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_MENU_SHOTS"))
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			h := newSplitE2EHarness(t)
			h.app.Prefs.SetTheme(mode)
			if dark {
				h.tester.SetDark(true)
			}
			// 准备多项目供「已归档」项目筛选下拉验证长列表滚动。
			for i := 1; i <= 14; i++ {
				h.app.Projects = append(h.app.Projects, project.Project{
					ID:   fmt.Sprintf("proj-%02d", i),
					Name: fmt.Sprintf("Project Workspace %02d", i),
					Path: fmt.Sprintf("/virtual/project-%02d", i),
				})
			}
			sess := seedTestSession(t, h, "菜单统一核验会话", nil)
			h.app.sessions.OpenSession(sess.ID)
			h.notifyAll()
			h.settle()

			// 1. 主输入框右键菜单：必须走 PopoverMenus，绝不弹出系统原生菜单。
			if input, ok := h.tester.AccessNamed("消息"); ok {
				h.tester.RightClickAt(ui.Point{X: input.Bounds.X + 40, Y: input.Bounds.Y + 18})
				h.settle()
				if h.tester.SystemMenu() != nil {
					t.Fatalf("%s 主输入框右键不应弹出系统原生菜单：%v", mode, h.tester.Menu())
				}
				foundItem := false
				for _, acc := range h.tester.AccessAll() {
					if acc.Role == ui.RoleMenuItem {
						foundItem = true
						break
					}
				}
				if !foundItem {
					t.Fatalf("%s 主输入框右键应打开自绘 PopoverMenu 项", mode)
				}
				dumpMenuShot(t, shotDir, mode+"_01_composer_ctx", h.tester)
				h.tester.Key(0, ui.KeyEscape)
				h.settle()
			}

			// 2. 设置 › 关于：检查「更新渠道」与「更新频率」下拉框走 overlay.Popover 且零系统菜单。
			h.app.OpenSettings(statenav.SecAbout)
			h.notifyAll()
			h.settle()
			for _, acc := range h.tester.AccessAll() {
				if acc.HasPopup == ui.PopupMenu && strings.Contains(acc.Name, "更新") {
					h.tester.ClickAt(acc.Bounds.Center())
					h.settle()
					if h.tester.SystemMenu() != nil {
						t.Fatalf("%s %q 不应弹出系统原生菜单", mode, acc.Name)
					}
					dumpMenuShot(t, shotDir, mode+"_02_about_select", h.tester)
					h.tester.Key(0, ui.KeyEscape)
					h.settle()
					break
				}
			}

			// 3. 设置 › 常规：打开「默认推理强度」下拉并核验零系统菜单。
			h.app.OpenSettings(statenav.SecGeneral)
			h.notifyAll()
			h.settle()
			for _, acc := range h.tester.AccessAll() {
				if acc.HasPopup == ui.PopupMenu && strings.Contains(acc.Name, "推理") {
					h.tester.ClickAt(acc.Bounds.Center())
					h.settle()
					if h.tester.SystemMenu() != nil {
						t.Fatalf("%s 默认推理强度不应弹出系统原生菜单", mode)
					}
					dumpMenuShot(t, shotDir, mode+"_03_general_thinking_select", h.tester)
					h.tester.Key(0, ui.KeyEscape)
					h.settle()
					break
				}
			}

			// 4. 设置 › 外观：先点开强调色选色器浮层核验 260px 宽面板，再向下滚动展开首个代码主题下拉。
			h.app.OpenSettings(statenav.SecAppearance)
			h.notifyAll()
			h.settle()
			if anchor := h.app.settings.appearance.UIState().ColorPickerAnchors["set-color-accent"]; anchor != nil && anchor.Valid() {
				h.tester.ClickAt(anchor.Bounds().Center())
				h.settle()
				dumpMenuShot(t, shotDir, mode+"_05_appearance_colorpicker", h.tester)
				h.tester.Key(0, ui.KeyEscape)
				h.settle()
			}
			openedAppearanceSelect := false
			for step := 0; step < 14 && !openedAppearanceSelect; step++ {
				for _, acc := range h.tester.AccessAll() {
					if acc.HasPopup == ui.PopupMenu && acc.Bounds.W > 0 && acc.Bounds.H > 0 &&
						acc.Bounds.Y >= 160 && acc.Bounds.Y+acc.Bounds.H <= 720 &&
						(strings.Contains(acc.Name, "主题") || strings.Contains(acc.Name, "字体")) {
						h.tester.ClickAt(acc.Bounds.Center())
						h.settle()
						if h.tester.SystemMenu() != nil {
							t.Fatalf("%s %q 不应弹出系统原生菜单", mode, acc.Name)
						}
						hasItem := false
						for _, item := range h.tester.AccessAll() {
							if item.Role == ui.RoleMenuItem {
								hasItem = true
								break
							}
						}
						if !hasItem {
							t.Fatalf("%s %q 点击后未展开自绘菜单项", mode, acc.Name)
						}
						dumpMenuShot(t, shotDir, mode+"_04_appearance_select", h.tester)
						h.tester.Key(0, ui.KeyEscape)
						h.settle()
						openedAppearanceSelect = true
						break
					}
				}
				if !openedAppearanceSelect {
					h.tester.Scroll(ui.Point{X: 900, Y: 450}, 0, 220)
					h.settle()
				}
			}
			if !openedAppearanceSelect {
				t.Fatalf("%s 外观页向下滚动后未找到可展开的代码主题/字体下拉", mode)
			}
		})
	}
}
