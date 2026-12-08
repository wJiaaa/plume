// sidebar_sticky_surface_test.go 回归验证侧栏「聊天」与项目分组吸顶标题在开/关毛玻璃与明暗模式下与侧栏外圈像素零色差。
package shell

import (
	"context"
	"fmt"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

func TestSidebarStickyHeadersMatchOuterSurfaceWithoutColorDiff(t *testing.T) {
	near := func(a, b color.RGBA) bool {
		diff := func(x, y uint8) uint8 {
			if x > y {
				return x - y
			}
			return y - x
		}
		return diff(a.R, b.R) <= 2 && diff(a.G, b.G) <= 2 && diff(a.B, b.B) <= 2 && diff(a.A, b.A) <= 2
	}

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
			h.app.Sessions = list
			h.app.Signals.Notify()
			h.tester.SetDark(tc.dark)
			h.tester.SetVibrancy(tc.vibrancy)
			h.settle()

			img := h.tester.Image()
			// 取侧栏下方空白区域作为基准外圈像素。
			outerPx := img.RGBAAt(40, 560)

			// 1. 「聊天」分组吸顶标题行在未滚动静止态下必须与侧栏外圈完全零色差。
			chatHdr, ok := h.tester.Find("聊天")
			if !ok {
				t.Fatalf("找不到侧栏「聊天」分组标题，画面上是 %q", h.tester.Texts())
			}
			chatHdrPx := img.RGBAAt(int(chatHdr.X+chatHdr.W-20), int(chatHdr.Y+chatHdr.H/2))
			if !near(chatHdrPx, outerPx) {
				t.Fatalf("「聊天」分组标题行背景存在色差：header=%v outer=%v (rect=%+v)", chatHdrPx, outerPx, chatHdr)
			}

			// 2. 项目分组头在未滚动静止态下同样必须与侧栏外圈完全零色差。
			projHdr, ok := h.tester.Find("项目 AlphaProj")
			if !ok {
				t.Fatalf("找不到项目分组标题，画面上是 %q", h.tester.Texts())
			}
			projHdrPx := img.RGBAAt(int(projHdr.X+projHdr.W-20), int(projHdr.Y+projHdr.H/2))
			if !near(projHdrPx, outerPx) {
				t.Fatalf("项目分组标题行背景存在色差：projHeader=%v outer=%v (rect=%+v)", projHdrPx, outerPx, projHdr)
			}

			// 3. 点击折叠「聊天」分组（对应收起为「聊天 1」场景），折叠态标题行同样必须与侧栏外圈零色差。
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
			if !near(collapsedHdrPx, outerCollapsedPx) {
				t.Fatalf("折叠态「聊天」分组标题行背景存在色差：header=%v outer=%v", collapsedHdrPx, outerCollapsedPx)
			}

			// 4. 确认右侧悬浮对话卡片仍为不透明，不受外圈毛玻璃透光影响。
			chatCardPx := img.RGBAAt(int(kit.SidebarDefaultWidth)+60, 300)
			if chatCardPx.A != 255 {
				t.Fatalf("右侧对话卡片应保持完全不透明：got=%v", chatCardPx)
			}
		})
	}
}

func TestSidebarVibrancyStickyBackdropOnlyWhenPinned(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	for i := 1; i <= 26; i++ {
		s, err := h.store.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		title := fmt.Sprintf("长列表测试会话 %02d", i)
		if err := h.store.Append(ctx, s.ID, llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "text", Text: title}},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.store.Rename(ctx, s.ID, title); err != nil {
			t.Fatal(err)
		}
	}
	list, err := h.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = list
	h.app.Signals.Notify()
	h.tester.SetDark(false)
	h.tester.SetVibrancy(true)
	h.settle()

	// 未滚动时「聊天」分组头完全透明，像素不透明度应与侧栏毛玻璃外圈一致（无实底色差）。
	hdrTop, ok := h.tester.Find("聊天")
	if !ok {
		t.Fatal("找不到「聊天」分组标题")
	}
	imgTop := h.tester.Image()
	pxTop := imgTop.RGBAAt(int(hdrTop.X+hdrTop.W-20), int(hdrTop.Y+hdrTop.H/2))
	outerTop := imgTop.RGBAAt(40, 20)
	if pxTop.A > outerTop.A+2 {
		t.Fatalf("未滚动时毛玻璃下「聊天」标题不应叠加遮挡底色：header=%v outer=%v", pxTop, outerTop)
	}

	// 向下滚动让「聊天」分组头真正吸顶：此时应柔和浮出半透明磨砂遮挡底防止下方会话文字穿帮。
	h.tester.Scroll(ui.Point{X: 120, Y: 300}, 0, 320)
	h.settle()
	if h.app.SidebarScroll.Y() <= 10 {
		t.Fatalf("侧栏长列表应已向下滚动，实际 Scroll.Y=%.1f", h.app.SidebarScroll.Y())
	}
	hdrPinned, ok := h.tester.Find("聊天")
	if !ok {
		t.Fatal("滚动吸顶后找不到「聊天」分组标题")
	}
	pxPinned := h.tester.Image().RGBAAt(int(hdrPinned.X+hdrPinned.W-20), int(hdrPinned.Y+hdrPinned.H/2))
	if pxPinned.A <= outerTop.A+40 {
		t.Fatalf("滚动吸顶压字时「聊天」标题应淡入遮挡底色防止文字重影：pinned=%v outer=%v", pxPinned, outerTop)
	}

	// 在吸顶状态下触发侧栏结构重建（例如会话列表更新或切换会话），重建后的「聊天」吸顶头仍须保持遮挡底色，不得退化为透明压字。
	extra, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Rename(ctx, extra.ID, "新增触发结构重建会话"); err != nil {
		t.Fatal(err)
	}
	listAfter, err := h.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = listAfter
	h.app.Signals.Notify(kit.DomainSidebar)
	h.settle()
	hdrRebuilt, ok := h.tester.Find("聊天")
	if !ok {
		t.Fatal("结构重建后找不到吸顶的「聊天」分组标题")
	}
	pxRebuilt := h.tester.Image().RGBAAt(int(hdrRebuilt.X+hdrRebuilt.W-20), int(hdrRebuilt.Y+hdrRebuilt.H/2))
	if pxRebuilt.A <= outerTop.A+40 {
		t.Fatalf("吸顶态结构重建后「聊天」标题不得退化为透明压字：rebuilt=%v outer=%v", pxRebuilt, outerTop)
	}

	// 滚回顶部后，自动恢复 100% 透明与外圈零色差。
	h.tester.Scroll(ui.Point{X: 120, Y: 300}, 0, -600)
	h.settle()
	hdrReset, ok := h.tester.Find("聊天")
	if !ok {
		t.Fatal("滚回顶部后找不到「聊天」分组标题")
	}
	pxReset := h.tester.Image().RGBAAt(int(hdrReset.X+hdrReset.W-20), int(hdrReset.Y+hdrReset.H/2))
	if pxReset.A > outerTop.A+2 {
		t.Fatalf("滚回顶部后「聊天」标题应恢复完全透明：reset=%v outer=%v", pxReset, outerTop)
	}
}
