// slash_menu_visual_test.go 端到端回归验证 `/` 斜杠命令浮层的 Satin 视觉契约、明暗渲染与窄窗布局。
package shell

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
)

func TestSlashMenuVisualLayoutHierarchyAndNarrowViewport(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

			h := newHarness(t)
			h.app.setGateway(testGateway)
			if dark {
				h.app.Prefs.Theme = string(mygo.ThemeDark)
				h.tester.SetDark(true)
			} else {
				h.app.Prefs.Theme = string(mygo.ThemeLight)
				h.tester.SetDark(false)
			}

			workDir := t.TempDir()
			sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, workDir)
			cmdDir := filepath.Join(workDir, ".plume", "commands")
			writeTestCommandFile(t, cmdDir, "audit.md", "---\ndescription: 执行全量安全审计\nargument-hint: [scope]\n---\nAudit $ARGUMENTS\n")
			writeTestCommandFile(t, cmdDir, "release.md", "---\ndescription: 发布新版本\nargument-hint: <tag>\n---\nRelease $ARGUMENTS\n")

			h.settle()
			if err := h.tester.Click("消息"); err != nil {
				t.Fatalf("聚焦输入框失败：%v", err)
			}
			h.tester.Type("/")
			h.tester.Frame()
			h.applyUntil("加载工作区命令", func() bool {
				return !h.app.Composer.Ac.ExtCacheLoading && len(h.app.Composer.Ac.Commands) == 2
			})
			h.settle()

			m := locales.In("zh")
			if !h.app.Composer.Ac.Open {
				t.Fatalf("输入 / 应弹出命令菜单")
			}

			// 1. 宽窗（1240px）下浮层宽度封顶（<= CommandMenuMaxWidth），左对齐输入框卡片而非全宽拉满。
			menu, ok := h.tester.AccessByRole(ui.RoleMenu, m.AcGroupCommands())
			if !ok {
				t.Fatalf("找不到命令菜单 RoleMenu，texts=%q", h.tester.Texts())
			}
			if menu.Bounds.W > kit.CommandMenuMaxWidth+1.5 || menu.Bounds.W < 360 {
				t.Fatalf("宽窗下命令浮层宽度应封顶在 [360, %.0f]，实际=%.1f", kit.CommandMenuMaxWidth, menu.Bounds.W)
			}
			msgRect, okMsg := h.tester.Find("消息")
			if !okMsg {
				t.Fatalf("找不到输入框「消息」")
			}
			// 浮层与输入框卡片左缘对齐（输入文本区相对卡片内缩约 12-20px）。
			if deltaX := msgRect.X - menu.Bounds.X; deltaX < -2 || deltaX > 36 {
				t.Fatalf("命令浮层应左对齐输入框卡片：menu.X=%.1f msg.X=%.1f delta=%.1f", menu.Bounds.X, msgRect.X, deltaX)
			}

			// 校验明暗两态浮层底面像素亮度符合预期。
			img := h.tester.Image()
			luma := regionMeanLuma(img, int(menu.Bounds.X)+20, int(menu.Bounds.Y)+8, int(menu.Bounds.X)+140, int(menu.Bounds.Y)+22)
			if dark && luma > 90 {
				t.Fatalf("暗黑模式下命令浮层底色应偏暗（<=90），实际=%.1f", luma)
			}
			if !dark && luma < 200 {
				t.Fatalf("浅色模式下命令浮层底色应偏亮（>=200），实际=%.1f", luma)
			}

			// 2. 顶栏与首组不重复堆叠「命令」标题（RoleText 恰好 1 个），且不再渲染重复的「内置」徽标。
			cmdTitleCount := 0
			for _, node := range h.tester.AccessAll() {
				if node.Role == ui.RoleText && node.Name == m.AcGroupCommands() {
					cmdTitleCount++
				}
			}
			if cmdTitleCount != 1 {
				t.Fatalf("「%s」文本节点应恰好渲染 1 次（无重复首组标题），实际=%d texts=%q", m.AcGroupCommands(), cmdTitleCount, h.tester.Texts())
			}
			texts := h.tester.Texts()
			for _, txt := range texts {
				if strings.Contains(txt, "[scope] · ") || strings.Contains(txt, "<tag> · ") {
					t.Fatalf("参数提示不应再以 \" · \" 拼接进说明文本，发现 %q", txt)
				}
			}
			if h.tester.HasText(m.AcBadgeBuiltin()) {
				t.Fatalf("内置命令行不应再重复显示 %q 徽标，texts=%q", m.AcBadgeBuiltin(), texts)
			}

			// 3. 参数提示内联展示在命令签名后，说明文本保持纯净。
			for _, want := range []string{
				"/compact " + m.CompactArgHint(),
				"/plan " + m.PlanArgHint(),
				"/audit [scope]",
				"执行全量安全审计",
				"/release <tag>",
				"发布新版本",
			} {
				if !h.tester.HasText(want) {
					t.Fatalf("命令菜单应展示 %q，texts=%q", want, texts)
				}
			}

			// 4. 窄窗（680×720）下不溢出窗口边界，且键盘导航保持可用。
			h.tester.SetSize(680, 720)
			h.settle()
			narrowMenu, ok := h.tester.AccessByRole(ui.RoleMenu, m.AcGroupCommands())
			if !ok {
				t.Fatalf("窄窗 680×720 下命令菜单应仍可见，texts=%q", h.tester.Texts())
			}
			if narrowMenu.Bounds.X < -0.5 || narrowMenu.Bounds.Y < -0.5 ||
				narrowMenu.Bounds.X+narrowMenu.Bounds.W > 680.5 || narrowMenu.Bounds.Y+narrowMenu.Bounds.H > 720.5 {
				t.Fatalf("窄窗 680×720 下命令菜单超出窗口边界：bounds=%+v", narrowMenu.Bounds)
			}
			h.tester.Key(0, ui.KeyDown)
			h.tester.Frame()
			if !h.app.Composer.Ac.Open || h.app.Composer.Ac.Active != 1 {
				t.Fatalf("窄窗下按 Down 应平滑切换至第 2 项：open=%v active=%d", h.app.Composer.Ac.Open, h.app.Composer.Ac.Active)
			}
		})
	}
}
