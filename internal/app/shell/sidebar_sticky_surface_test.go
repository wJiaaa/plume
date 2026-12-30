// sidebar_sticky_surface_test.go 回归验证侧栏「层分离透明吸顶 + GPU Element.Mask 真 Alpha 虚化」：
// 覆盖明暗 × 毛玻璃开关零色差（无白纸片）、吸顶区背后会话文字与选中胶囊零透出压字、
// 项目头与聊天头吸顶及结构重建保活、上下边缘柔和 Alpha 渐隐（无腰斩硬切）。
package shell

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

func rgbaNear(a, b color.RGBA, tol uint8) bool {
	diff := func(x, y uint8) uint8 {
		if x > y {
			return x - y
		}
		return y - x
	}
	return diff(a.R, b.R) <= tol && diff(a.G, b.G) <= tol && diff(a.B, b.B) <= tol && diff(a.A, b.A) <= tol
}

func maxLumaDiffFrom(img *image.RGBA, x0, y0, x1, y1 int, base color.RGBA) int {
	b := img.Bounds()
	x0, y0 = max(x0, b.Min.X), max(y0, b.Min.Y)
	x1, y1 = min(x1, b.Max.X), min(y1, b.Max.Y)
	absDiff := func(u, v uint8) int {
		if u > v {
			return int(u - v)
		}
		return int(v - u)
	}
	best := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			d := max(absDiff(c.R, base.R), max(absDiff(c.G, base.G), max(absDiff(c.B, base.B), absDiff(c.A, base.A))))
			if d > best {
				best = d
			}
		}
	}
	return best
}

func TestSidebarStickyHeadersMatchOuterSurfaceWithoutColorDiff(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "侧栏吸顶头底色零色差像素断言")
	for _, tc := range []struct {
		name     string
		dark     bool
		vibrancy bool
	}{
		{name: "light-vibrancy", dark: false, vibrancy: true},
		{name: "light-opaque", dark: false, vibrancy: false},
		{name: "dark-vibrancy", dark: true, vibrancy: true},
		{name: "dark-opaque", dark: true, vibrancy: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			ctx := context.Background()
			proj := sidebarproj.CreateProject(&h.app.App, &h.app.sidebar.projects, "AlphaProj", []string{t.TempDir()})
			if proj == nil {
				t.Fatal("创建测试项目失败")
			}
			loose, err := h.store.Create(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := h.store.Append(ctx, loose.ID, llm.Message{
				Role:    llm.RoleUser,
				Content: []llm.Content{{Type: "text", Text: "今天的天气怎么样？"}},
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.store.Rename(ctx, loose.ID, "今天的天气怎么样？"); err != nil {
				t.Fatal(err)
			}
			list, err := h.store.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			h.app.ReplaceSessionList(list)
			h.notifyAll()
			h.tester.SetDark(tc.dark)
			h.tester.SetVibrancy(tc.vibrancy)
			h.settle()

			img := h.tester.Image()
			outerPx := img.RGBAAt(40, 560)

			// 1. 「聊天」分组头在未滚动静止态下与侧栏外圈零色差。
			chatHdr, ok := h.tester.Find("聊天")
			if !ok {
				t.Fatalf("找不到侧栏「聊天」分组标题，画面上是 %q", h.tester.Texts())
			}
			chatHdrPx := img.RGBAAt(int(chatHdr.X+chatHdr.W-20), int(chatHdr.Y+chatHdr.H/2))
			if !rgbaNear(chatHdrPx, outerPx, 2) {
				t.Fatalf("「聊天」分组标题行背景存在色差：header=%v outer=%v (rect=%+v)", chatHdrPx, outerPx, chatHdr)
			}

			// 2. 项目分组头在未滚动静止态下与侧栏外圈零色差。
			projHdr, ok := h.tester.Find("项目 AlphaProj")
			if !ok {
				t.Fatalf("找不到项目分组标题，画面上是 %q", h.tester.Texts())
			}
			projHdrPx := img.RGBAAt(int(projHdr.X+projHdr.W-20), int(projHdr.Y+projHdr.H/2))
			if !rgbaNear(projHdrPx, outerPx, 2) {
				t.Fatalf("项目分组标题行背景存在色差：projHeader=%v outer=%v (rect=%+v)", projHdrPx, outerPx, projHdr)
			}

			// 3. 点击折叠「聊天」分组后同样零色差。
			if err := h.tester.Click("聊天"); err != nil {
				t.Fatalf("点击折叠「聊天」分组失败：%v", err)
			}
			h.settle()
			imgCollapsed := h.tester.Image()
			outerCollapsedPx := imgCollapsed.RGBAAt(40, 560)
			collapsedHdr, ok := h.tester.Find("聊天")
			if !ok {
				t.Fatal("折叠后找不到「聊天」分组标题")
			}
			collapsedHdrPx := imgCollapsed.RGBAAt(int(collapsedHdr.X+collapsedHdr.W/2), int(collapsedHdr.Y+collapsedHdr.H/2))
			if !rgbaNear(collapsedHdrPx, outerCollapsedPx, 2) {
				t.Fatalf("折叠态「聊天」分组标题行背景存在色差：header=%v outer=%v", collapsedHdrPx, outerCollapsedPx)
			}

			// 4. 右侧悬浮对话卡片保持完全不透明。
			chatCardPx := img.RGBAAt(int(kit.SidebarDefaultWidth)+60, 300)
			if chatCardPx.A != 255 {
				t.Fatalf("右侧对话卡片应保持完全不透明：got=%v", chatCardPx)
			}
		})
	}
}

func TestSidebarVibrancyLayerSeparatedStickyAndAlphaFadeMask(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "侧栏毛玻璃吸顶与边缘渐隐遮罩像素断言")
	for _, tc := range []struct {
		name     string
		dark     bool
		vibrancy bool
	}{
		{name: "light-vibrancy", dark: false, vibrancy: true},
		{name: "dark-vibrancy", dark: true, vibrancy: true},
		{name: "light-opaque", dark: false, vibrancy: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			ctx := context.Background()

			// 1. 创建含长会话列表的项目 + 26 条超长自由聊天会话，全面测试项目头吸顶、聊天头吸顶与边缘虚化。
			proj := sidebarproj.CreateProject(&h.app.App, &h.app.sidebar.projects, "AlphaProj", []string{t.TempDir()})
			if proj == nil {
				t.Fatal("创建测试项目失败")
			}
			for i := 1; i <= 3; i++ {
				s, err := h.store.Create(ctx)
				if err != nil {
					t.Fatal(err)
				}
				title := fmt.Sprintf("项目内超长测试会话标题验证防压字 %02d", i)
				if err := h.store.Append(ctx, s.ID, llm.Message{
					Role:    llm.RoleUser,
					Content: []llm.Content{{Type: "text", Text: title}},
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := h.store.Rename(ctx, s.ID, title); err != nil {
					t.Fatal(err)
				}
				if _, err := h.store.MoveToProject(ctx, s.ID, proj.ID, proj.Path); err != nil {
					t.Fatal(err)
				}
			}
			var selectedLooseID string
			for i := 1; i <= 26; i++ {
				s, err := h.store.Create(ctx)
				if err != nil {
					t.Fatal(err)
				}
				title := fmt.Sprintf("自由会话超长标题防叠字与防白块测试 %02d", i)
				if err := h.store.Append(ctx, s.ID, llm.Message{
					Role:    llm.RoleUser,
					Content: []llm.Content{{Type: "text", Text: title}},
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := h.store.Rename(ctx, s.ID, title); err != nil {
					t.Fatal(err)
				}
				if i == 22 {
					selectedLooseID = s.ID
				}
			}
			list, err := h.store.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			h.app.ReplaceSessionList(list)
			h.app.CommitActiveSession(selectedLooseID)
			h.app.SyncStageNav()
			h.notifyAll()
			h.tester.SetDark(tc.dark)
			h.tester.SetVibrancy(tc.vibrancy)
			h.settle()

			imgTop := h.tester.Image()
			outerTop := imgTop.RGBAAt(40, 20)

			// 2. 向下滚动使「项目 AlphaProj」吸顶：验证透明悬浮无白纸片、文字清晰且右侧无下方会话穿帮压字。
			h.tester.Scroll(ui.Point{X: 120, Y: 300}, 0, 90)
			h.settle()
			projSticky, ok := h.tester.Find("项目 AlphaProj")
			if !ok {
				t.Fatalf("项目吸顶后找不到「项目 AlphaProj」")
			}
			imgProj := h.tester.Image()
			// 右侧无字区（离项目名右侧之后，且下方正有超长标题会话滚过）必须与外圈零色差、零透字。
			if leak := maxLumaDiffFrom(imgProj, int(projSticky.X+130), int(projSticky.Y), int(projSticky.X+projSticky.W-4), int(projSticky.Y+projSticky.H), outerTop); leak > 2 {
				t.Fatalf("项目吸顶行存在白块色差或下方会话透字（maxDiff=%d, rect=%+v, outer=%v）", leak, projSticky, outerTop)
			}
			if ink := maxLumaDiffFrom(imgProj, int(projSticky.X+4), int(projSticky.Y), int(projSticky.X+100), int(projSticky.Y+projSticky.H), outerTop); ink < 30 {
				t.Fatalf("项目吸顶行标题文字应清晰绘制在 Mask 之外：inkDiff=%d", ink)
			}

			// 2b. 继续滚到「项目 AlphaProj」最后一条会话开始向上推挤项目头的交接中段（pushY ∈ (-28, -3)）：
			// 项目头可视区背后正紧贴该项目最后一条超长标题会话，仍必须 100% 挖空零叠字！
			foundPushFrame := false
			for step := 0; step < 30; step++ {
				h.tester.Scroll(ui.Point{X: 120, Y: 300}, 0, 12)
				h.settle()
				pr, ok := h.tester.Find("项目 AlphaProj")
				if !ok {
					break
				}
				if pr.Y < projSticky.Y-2.5 && pr.Y > projSticky.Y-24 {
					foundPushFrame = true
					imgPush := h.tester.Image()
					visTop := int(projSticky.Y)
					visBot := int(pr.Y + pr.H)
					if visBot > visTop+4 {
						if leak := maxLumaDiffFrom(imgPush, int(pr.X+130), visTop, int(pr.X+pr.W-4), visBot, outerTop); leak > 2 {
							t.Fatalf("项目吸顶头向上推挤退出中段（pushY=%.1f）出现下方末条会话透字叠印（maxDiff=%d, rect=%+v）",
								pr.Y-projSticky.Y, leak, pr)
						}
					}
					break
				}
			}
			if !foundPushFrame {
				t.Fatal("未采样到项目吸顶头向上推挤退出的交接中段帧")
			}

			// 3. 继续向下滚动使「聊天」吸顶，并停在选中态浅灰胶囊恰好滚过「聊天」背后的深度。
			h.tester.Scroll(ui.Point{X: 120, Y: 300}, 0, 420)
			h.settle()
			if h.app.sidebar.rail.ScrollState().Main().Y() <= 200 {
				t.Fatalf("侧栏应已深滚至聊天吸顶区，实际 Scroll.Y=%.1f", h.app.sidebar.rail.ScrollState().Main().Y())
			}
			chatPinned, ok := h.tester.Find("聊天")
			if !ok {
				t.Fatal("滚动吸顶后找不到「聊天」分组标题")
			}
			imgChat := h.tester.Image()
			// 整块「聊天」右侧空白区（宽 160px+）必须与外圈毛玻璃完全一致：既无白纸片又无任何下方文字/灰胶囊穿透。
			if leak := maxLumaDiffFrom(imgChat, int(chatPinned.X+60), int(chatPinned.Y), int(chatPinned.X+chatPinned.W-4), int(chatPinned.Y+chatPinned.H), outerTop); leak > 2 {
				t.Fatalf("聊天吸顶行存在白块色差或下方会话/选中胶囊透字（maxDiff=%d, rect=%+v, outer=%v）", leak, chatPinned, outerTop)
			}
			if ink := maxLumaDiffFrom(imgChat, int(chatPinned.X+4), int(chatPinned.Y), int(chatPinned.X+55), int(chatPinned.Y+chatPinned.H), outerTop); ink < 30 {
				t.Fatalf("聊天吸顶行标题文字应清晰绘制在 Mask 之外：inkDiff=%d", ink)
			}

			// 4. 在「聊天」吸顶状态下触发侧栏结构重建（新增会话），确认吸顶槽与挖空遮罩完好保活、不退化压字。
			extra, err := h.store.Create(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.store.Rename(ctx, extra.ID, "新增触发侧栏结构重建的超长会话标题"); err != nil {
				t.Fatal(err)
			}
			listAfter, err := h.store.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			h.app.ReplaceSessionList(listAfter)
			h.app.SidebarSignals().BumpSessions()
			h.settle()
			chatRebuilt, ok := h.tester.Find("聊天")
			if !ok {
				t.Fatal("结构重建后找不到吸顶的「聊天」分组标题")
			}
			imgRebuilt := h.tester.Image()
			if leak := maxLumaDiffFrom(imgRebuilt, int(chatRebuilt.X+60), int(chatRebuilt.Y), int(chatRebuilt.X+chatRebuilt.W-4), int(chatRebuilt.Y+chatRebuilt.H), outerTop); leak > 2 {
				t.Fatalf("吸顶态结构重建后「聊天」行退化透字或出现色差（maxDiff=%d, rect=%+v）", leak, chatRebuilt)
			}

			// 5. 底缘真 Alpha 虚化校验：还有下方内容未滚完时，滚动区最底 3px 像素必须被柔化渐隐，不得出现全饱和度硬腰斩黑字。
			settingsRect, ok := h.tester.Find("设置")
			if !ok {
				t.Fatal("找不到侧栏底部「设置」按钮")
			}
			scrollBottomY := int(settingsRect.Y) - 6
			midInk := maxLumaDiffFrom(imgRebuilt, 24, int(chatRebuilt.Y+60), 210, int(chatRebuilt.Y+160), outerTop)
			edgeInk := maxLumaDiffFrom(imgRebuilt, 24, scrollBottomY-3, 210, scrollBottomY, outerTop)
			if midInk < 60 {
				t.Fatalf("前置条件异常：列表中部文字对比度过低 midInk=%d", midInk)
			}
			if edgeInk >= midInk/2 {
				t.Fatalf("侧栏底部未生效 Alpha 渐隐虚化（存在硬切腰斩）：edgeInk=%d midInk=%d (scrollBottomY=%d)", edgeInk, midInk, scrollBottomY)
			}

			// 6. 滚回顶部后，恢复未吸顶自然文档流状态，与外圈零色差。
			h.tester.Scroll(ui.Point{X: 120, Y: 300}, 0, -1200)
			h.settle()
			if h.app.sidebar.rail.ScrollState().Main().Y() > 1 {
				t.Fatalf("滚回顶部后 Scroll.Y 应归零，实际 %.1f", h.app.sidebar.rail.ScrollState().Main().Y())
			}
			if _, ok := h.tester.Find("项目 AlphaProj"); !ok {
				t.Fatal("滚回顶部后找不到「项目 AlphaProj」")
			}
		})
	}
}
