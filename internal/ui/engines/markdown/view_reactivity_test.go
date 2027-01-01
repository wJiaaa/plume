package markdown

import (
	"context"
	"image"
	"image/color"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestProseDoesNotBlockOuterPointerMoveAndAllowRemoteImagesReactive(t *testing.T) {
	outerMoves := 0
	src := ui.NewSignal("See [Go](https://go.dev) and more text.\n\nPlain prose line without links.")
	var loadCalled atomic.Bool
	o := &Options{
		LoadImage: func(context.Context, string) (ui.ImageSource, error) {
			loadCalled.Store(true)
			img := image.NewNRGBA(image.Rect(0, 0, 12, 12))
			for y := range 12 {
				for x := range 12 {
					img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 120, B: 220, A: 255})
				}
			}
			return ui.NewBitmap(img), nil
		},
	}

	tt := ui.NewTester(func() {
		wrap := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12))
		wrap.OnPointerMove(func(_, _ float32) { outerMoves++ })
		wrap.Children(func() {
			View(src, o)
		})
	}, 360, 240)
	defer tt.Close()

	// 在纯正文段落上移动鼠标时，不得被段落 OnPointerMove 截断，外层容器必须收到移动事件（用于 NativeScroll 右缘唤醒）。
	prose, ok := tt.Find("Plain prose line without links.")
	if !ok {
		t.Fatalf("plain prose not found in texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: prose.X + prose.W - 4, Y: prose.Y + 4})
	tt.Frame()
	if outerMoves == 0 {
		t.Fatalf("plain markdown paragraph blocked outer OnPointerMove (expected outerMoves > 0)")
	}

	// 流式追加第二个链接时，前序链接经 ui.For 复用不失活且零 OwnedWrite/StaticEffects。
	src.Set("See [Go](https://go.dev) and [Plume](https://example.com).")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleLink, "Go"); !ok {
		t.Fatalf("first link missing after streaming append")
	}
	if _, ok := tt.AccessByRole(ui.RoleLink, "Plume"); !ok {
		t.Fatalf("second link missing after streaming append")
	}

	// SetAllowRemoteImages 热切换后，已渲染的 HTTPS 远程图片降级按钮立即切换为图片视图。
	src.Set("![RemotePic](https://example.com/pic.png)")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "RemotePic"); !ok {
		t.Fatalf("expected fallback link button when remote images disabled; texts=%q", tt.Texts())
	}
	if loadCalled.Load() {
		t.Fatalf("LoadImage must not run while remote images are disabled")
	}
	o.SetAllowRemoteImages(true)
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	gotImg := false
waitImg:
	for {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleImage, "RemotePic"); ok && loadCalled.Load() {
			gotImg = true
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			break waitImg
		}
	}
	if !gotImg {
		t.Fatalf("expected SetAllowRemoteImages(true) to switch fallback button to RoleImage: loadCalled=%v texts=%q", loadCalled.Load(), tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "RemotePic"); ok {
		t.Fatalf("fallback button should unmount after remote images enabled")
	}
	assertCleanTester(t, tt)
}

func TestTableBlockHookFallbackZeroOwnedWrite(t *testing.T) {
	o := &Options{
		BlockKinds: 1 << uint(parser.Table),
		Block:      func(*parser.Document, int) bool { return false },
	}
	tt := ui.NewTester(func() {
		View("| A | B |\n|---|---|\n| 1 | 2 |\n", o)
	}, 360, 200)
	defer tt.Close()

	if !tt.HasText("A") || !tt.HasText("2") {
		t.Fatalf("expected fallback table cells rendered; texts=%q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestMarkdownOptionsThemeBoundaries(t *testing.T) {
	th1 := &Theme{FontSize: 14, Text: style.Hex("#111111"), Link: style.Hex("#0066cc")}
	th2 := &Theme{FontSize: 16, Text: style.Hex("#eeeeee"), Link: style.Hex("#66aaff")}
	thSig := ui.NewSignal(th1)

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(320), style.Gap(8)).Children(func() {
			View("动态主题正文", &Options{Theme: thSig.Get}).Key("md-theme-dyn")
			View("静态闭包正文", &Options{Theme: func() *Theme { return th1 }}).Key("md-theme-static")
			View("默认主题正文", &Options{}).Key("md-theme-nil")
		})
	}, 360, 200)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("动态主题正文") || !tt.HasText("静态闭包正文") || !tt.HasText("默认主题正文") {
		t.Fatalf("Markdown 三种 Theme 入口渲染不完整: %v", tt.Texts())
	}

	thSig.Set(th2)
	tt.Frame()
	thSig.Set(nil)
	tt.Frame()
	if !tt.HasText("动态主题正文") {
		t.Fatalf("Theme 热更新及回退 nil 后正文不应丢失: %v", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestMarkdownDefaultThemeSwitchUpdatesFontSizeAlertsAndCodeTheme(t *testing.T) {
	lightWin := *ui.LightTheme()
	lightWin.Font = "PlumeDefaultLightFont"
	lightWin.FontSize = 14

	darkWin := *ui.DarkTheme()
	darkWin.Font = "PlumeDefaultDarkFont"
	darkWin.FontSize = 14

	doc := strings.Join([]string{
		"DefaultThemeProse",
		"",
		"> [!NOTE]",
		"> DefaultAlertBody",
		"",
		"```go",
		"package main",
		"func main() {}",
		"```",
		"",
		"| ColA | ColB |",
		"| --- | --- |",
		"| v1 | v2 |",
	}, "\n")
	prep := PrepareDocument(doc, parser.Default, 1, 1, 16)

	var ctx *ui.Context
	var ve, chunkVe *ViewElement
	tt := ui.NewTester(func() {
		ctx = ui.Current()
		ctx.SetThemes(&lightWin, &darkWin)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(16)).Children(func() {
			ve = View(doc, nil)
			chunkVe = ViewChunk(prep, 0, &Options{})
		})
	}, 560, 720)
	defer tt.Close()
	tt.Frame()

	wantLightDef := DefaultTheme(&lightWin)
	wantDarkDef := DefaultTheme(&darkWin)
	wantLightCode := editor.DefaultTheme(&lightWin)
	wantDarkCode := editor.DefaultTheme(&darkWin)

	if ve.st.th.Font != lightWin.Font || ve.st.th.FontSize != lightWin.FontSize {
		t.Fatalf("默认主题初始字体/字号不符: got=(%q, %.1f) want=(%q, %.1f)",
			ve.st.th.Font, ve.st.th.FontSize, lightWin.Font, lightWin.FontSize)
	}
	if ve.st.th.Alerts != wantLightDef.Alerts {
		t.Fatalf("默认主题初始告警色不符: got=%+v want=%+v", ve.st.th.Alerts, wantLightDef.Alerts)
	}
	if ve.st.th.CodeColors == nil || *ve.st.th.CodeColors != *wantLightCode {
		t.Fatalf("默认主题初始 editor.DefaultTheme 不符")
	}

	var codeRowBefore, tableRowBefore *blockRow
	for _, k := range ve.st.root.kids.Peek() {
		switch k.key.kind {
		case parser.CodeBlock:
			codeRowBefore = k
		case parser.Table:
			tableRowBefore = k
		}
	}
	if codeRowBefore == nil || codeRowBefore.code == nil {
		t.Fatal("未找到默认主题视图中的代码块")
	}
	if tableRowBefore == nil {
		t.Fatal("未找到默认主题视图中的表格")
	}

	findKeywordColor := func(r *blockRow) style.Color {
		for _, sp := range r.code.chunks[0].spans.Peek() {
			if strings.TrimSpace(sp.Text) == "package" || strings.TrimSpace(sp.Text) == "func" {
				return style.Resolve(sp.Style).TextColor()
			}
		}
		return style.Color{}
	}
	lightKwCol := findKeywordColor(codeRowBefore)
	if lightKwCol != wantLightCode.Tokens[editor.TokenKeyword].Color {
		t.Fatalf("浅色默认主题代码块关键字色不符: got=%+v want=%+v", lightKwCol, wantLightCode.Tokens[editor.TokenKeyword].Color)
	}

	proseBefore, ok := tt.Find("DefaultThemeProse")
	if !ok {
		t.Fatalf("未找到正文段落，texts=%q", tt.Texts())
	}
	noteBefore, ok := tt.Find("Note")
	if !ok {
		t.Fatalf("未找到告警标题 Note，texts=%q", tt.Texts())
	}
	lightAlertRect := ui.Rect{X: max(0, noteBefore.X-32), Y: noteBefore.Y, W: 36, H: noteBefore.H + 16}
	lightAlertPx := refreshCountColorInRect(tt.Image(), lightAlertRect, func(c color.RGBA) bool {
		return c.R == wantLightDef.Alerts[0].R && c.G == wantLightDef.Alerts[0].G && c.B == wantLightDef.Alerts[0].B
	})
	if lightAlertPx == 0 {
		t.Fatalf("浅色默认主题告警条应渲染浅色告警色 %+v，rect=%+v", wantLightDef.Alerts[0], lightAlertRect)
	}

	// 1. 切换窗口至深色主题（同字号）：原位更新字体、告警色与 editor.DefaultTheme，且不重建代码块 blockRow。
	tt.SetDark(true)
	tt.Frame()

	for name, cur := range map[string]*ViewElement{"View": ve, "ViewChunk": chunkVe} {
		if cur.st.themeRev() != 1 {
			t.Fatalf("%s 切肤后单一 themeTick 应递增至 1，got=%d", name, cur.st.themeRev())
		}
		if cur.st.th.Font != darkWin.Font {
			t.Fatalf("%s 切肤后字体未同步更新: got=%q want=%q", name, cur.st.th.Font, darkWin.Font)
		}
		if cur.st.th.Alerts != wantDarkDef.Alerts {
			t.Fatalf("%s 切肤后告警色未同步更新: got=%+v want=%+v", name, cur.st.th.Alerts, wantDarkDef.Alerts)
		}
		if cur.st.th.CodeColors == nil || *cur.st.th.CodeColors != *wantDarkCode {
			t.Fatalf("%s 切肤后 editor.DefaultTheme 未同步更新", name)
		}
	}

	var codeRowAfter *blockRow
	for _, k := range ve.st.root.kids.Peek() {
		if k.key.kind == parser.CodeBlock {
			codeRowAfter = k
			break
		}
	}
	if codeRowAfter != codeRowBefore {
		t.Fatalf("同字号默认主题切肤应原地更新代码块，不得重建 blockRow: before=%p after=%p", codeRowBefore, codeRowAfter)
	}
	darkKwCol := findKeywordColor(codeRowAfter)
	if darkKwCol != wantDarkCode.Tokens[editor.TokenKeyword].Color || darkKwCol == lightKwCol {
		t.Fatalf("深色默认主题代码块关键字色未随 editor.DefaultTheme 更新: light=%+v dark=%+v want=%+v",
			lightKwCol, darkKwCol, wantDarkCode.Tokens[editor.TokenKeyword].Color)
	}

	// 验证表格单元格均以最新 themeRev 完成同步。
	for _, row := range tableRowBefore.kids.Peek() {
		for _, cell := range row.kids.Peek() {
			if cell.themeRev != ve.st.themeRev() {
				t.Fatalf("表格单元格 themeRev=%d 未同步至最新 %d", cell.themeRev, ve.st.themeRev())
			}
		}
	}

	noteAfter, ok := tt.Find("Note")
	if !ok {
		t.Fatalf("切肤后未找到告警标题 Note，texts=%q", tt.Texts())
	}
	darkAlertRect := ui.Rect{X: max(0, noteAfter.X-36), Y: noteAfter.Y, W: 40, H: noteAfter.H + 20}
	darkAlertPx := refreshCountColorInRect(tt.Image(), darkAlertRect, func(c color.RGBA) bool {
		return c.R == wantDarkDef.Alerts[0].R && c.G == wantDarkDef.Alerts[0].G && c.B == wantDarkDef.Alerts[0].B
	})
	if darkAlertPx == 0 {
		t.Fatalf("深色默认主题告警条应切换为深色告警色 %+v，rect=%+v", wantDarkDef.Alerts[0], darkAlertRect)
	}

	// 2. 更新窗口默认字号与字体：正文字号与排版高度同步响应。
	darkLarge := darkWin
	darkLarge.Font = "PlumeDefaultLargeFont"
	darkLarge.FontSize = 20
	ctx.SetThemes(&lightWin, &darkLarge)
	tt.Frame()

	for name, cur := range map[string]*ViewElement{"View": ve, "ViewChunk": chunkVe} {
		if cur.st.themeRev() != 2 {
			t.Fatalf("%s 更新字号后 themeTick 应递增至 2，got=%d", name, cur.st.themeRev())
		}
		if cur.st.th.Font != darkLarge.Font || cur.st.th.FontSize != darkLarge.FontSize {
			t.Fatalf("%s 字号/字体未同步更新: got=(%q, %.1f) want=(%q, %.1f)",
				name, cur.st.th.Font, cur.st.th.FontSize, darkLarge.Font, darkLarge.FontSize)
		}
	}
	proseAfter, ok := tt.Find("DefaultThemeProse")
	if !ok {
		t.Fatalf("字号变更后未找到正文段落，texts=%q", tt.Texts())
	}
	if proseAfter.H <= proseBefore.H {
		t.Fatalf("默认主题字号从 %.0f 切至 %.0f 后正文高度应增大: before=%.2f after=%.2f",
			lightWin.FontSize, darkLarge.FontSize, proseBefore.H, proseAfter.H)
	}

	// 3. 再次注入等值主题拷贝不应触发无效 themeTick 递增。
	lightCopy, darkCopy := lightWin, darkLarge
	ctx.SetThemes(&lightCopy, &darkCopy)
	tt.Frame()
	if ve.st.themeRev() != 2 || chunkVe.st.themeRev() != 2 {
		t.Fatalf("等值主题重复下发不应递增 themeTick: view=%d chunk=%d", ve.st.themeRev(), chunkVe.st.themeRev())
	}
	assertCleanTester(t, tt)
}

func TestWrappedLinkParagraphRelayoutNeverBlocksOuterPointerMove(t *testing.T) {
	outerMoves := 0
	widthSig := ui.NewSignal[float32](220)
	src := "Prefix text before [very-long-wrapped-guide-link-name](https://go.dev/doc) and trailing words."

	tt := ui.NewTester(func() {
		wrap := ui.Column().Style(
			style.Dynamic(func() style.Attr { return style.Width(widthSig.Get()) }),
			style.Height(style.Fill),
			style.Padding(12),
		)
		wrap.OnPointerMove(func(_, _ float32) { outerMoves++ })
		wrap.Children(func() {
			View(src, nil)
		})
	}, 620, 240)
	defer tt.Close()
	tt.Frame()

	sweepParagraph := func(stage string, expectWrapped bool) {
		t.Helper()
		link, ok := tt.AccessByRole(ui.RoleLink, "very-long-wrapped-guide-link-name")
		if !ok {
			t.Fatalf("%s: link not found; texts=%q", stage, tt.Texts())
		}
		if expectWrapped && link.Bounds.H < 30 {
			t.Fatalf("%s: expected wrapped link height >= 30, got bounds=%+v", stage, link.Bounds)
		}
		if !expectWrapped && link.Bounds.H >= 30 {
			t.Fatalf("%s: expected single-line link height < 30, got bounds=%+v", stage, link.Bounds)
		}
		outerMoves = 0
		for i := range 3 {
			x := link.Bounds.X + 8 + float32(i)*12
			y := link.Bounds.Y + min(link.Bounds.H-4, float32(6))
			tt.MoveTo(ui.Point{X: x, Y: y})
			tt.Frame()
		}
		if outerMoves == 0 {
			t.Fatalf("%s: wrapped/relayed link paragraph blocked outer OnPointerMove (outerMoves=0, bounds=%+v)", stage, link.Bounds)
		}
	}

	// 1. 窄宽下链接折行，外层 OnPointerMove 仍须持续收到移动事件。
	sweepParagraph("narrow-initial", true)

	// 2. 拉宽恢复单行，旧的移动监听不得阻断外层容器。
	widthSig.Set(580)
	tt.Frame()
	sweepParagraph("widened-single-line", false)

	// 3. 多次缩窄与拉宽切换，外层 OnPointerMove 始终畅通且零异常。
	for round := range 2 {
		widthSig.Set(220)
		tt.Frame()
		sweepParagraph("re-narrow-"+strings.Repeat("x", round+1), true)

		widthSig.Set(580)
		tt.Frame()
		sweepParagraph("re-widen-"+strings.Repeat("x", round+1), false)
	}
	assertCleanTester(t, tt)
}
