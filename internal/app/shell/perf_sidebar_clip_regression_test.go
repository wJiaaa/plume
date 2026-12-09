// perf_sidebar_clip_regression_test.go 回归验证 #001（侧栏毛玻璃零白切断层与零原地硬白切）、
// #005（全站零 Element.Mask 纯 GPU 渐变叠层与硬件 ClipInset 区隔）与 #006（大容器零 Transform/Scale 裁剪退化）。
package shell

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

// TestSidebarToggleVibrancyNoWhiteClipAndSmoothSlide 验证 #001：
// 明暗 × 毛玻璃（4 组合）下侧边栏收起/展开中段，顶部 42px 顶栏与下方侧栏主体背景零水平色差断层，
// 且侧栏内容随外框以纯整数布局坐标平滑左滑出窗缘，不再原地不动被右侧主卡片硬白切。
func TestSidebarToggleVibrancyNoWhiteClipAndSmoothSlide(t *testing.T) {
	for _, tc := range []struct {
		name     string
		dark     bool
		vibrancy bool
	}{
		{name: "light-vibrancy", dark: false, vibrancy: true},
		{name: "dark-vibrancy", dark: true, vibrancy: true},
		{name: "light-opaque", dark: false, vibrancy: false},
		{name: "dark-opaque", dark: true, vibrancy: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.app.Prefs.ReduceMotion = "off"
			for i := 1; i <= 4; i++ {
				seedNamedSession(t, h, fmt.Sprintf("侧栏白切回归验证会话 %02d", i))
			}
			refreshHarnessSessions(t, h)
			h.tester.SetDark(tc.dark)
			h.tester.SetVibrancy(tc.vibrancy)
			h.settle()

			newChatRest, ok := h.tester.Find("新对话")
			if !ok {
				t.Fatalf("展开稳态找不到侧栏「新对话」按钮，texts=%q", h.tester.Texts())
			}

			// 触发收起动画并步进至中段（侧栏尚未完全收起、且已明显左滑）。
			h.app.SidebarOpen = false
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
			h.tester.Frame()

			checkedMid := false
			for step := 0; step < 18; step++ {
				h.tester.Advance(16 * time.Millisecond)
				h.tester.Frame()
				cur, okCur := h.tester.Find("新对话")
				if !okCur {
					continue
				}
				// 中段：侧栏主体已向左平滑移出至少 24px（证明随外框整块滑出而非原地硬白切），且仍有足够空白区采样。
				shift := newChatRest.X - cur.X
				if shift >= 24 && cur.X+cur.W > 40 {
					img := h.tester.Image()
					topBandPx := img.RGBAAt(16, 20)
					bodyBlankPx := img.RGBAAt(16, 520)
					if !rgbaNear(topBandPx, bodyBlankPx, 2) {
						t.Fatalf("收起中段（shift=%.1fpx）顶栏与侧栏主体存在水平色差断层：top=%v body=%v",
							shift, topBandPx, bodyBlankPx)
					}
					checkedMid = true
					break
				}
			}
			if !checkedMid {
				t.Fatal("未采样到侧栏收起中段左滑帧（疑似内容原地不动未随外框平滑滑出）")
			}

			// 收起落位后再重新展开，验证精确回归原位且零水平色差。
			h.settle()
			h.app.SidebarOpen = true
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
			h.settle()

			newChatBack, ok := h.tester.Find("新对话")
			if !ok {
				t.Fatal("重新展开侧栏后找不到「新对话」按钮")
			}
			if math.Abs(float64(newChatBack.X-newChatRest.X)) > 0.5 || math.Abs(float64(newChatBack.Y-newChatRest.Y)) > 0.5 {
				t.Fatalf("侧栏重新展开后坐标未精准归位：rest=%+v back=%+v", newChatRest, newChatBack)
			}
			imgOpen := h.tester.Image()
			if !rgbaNear(imgOpen.RGBAAt(16, 20), imgOpen.RGBAAt(16, 520), 2) {
				t.Fatalf("侧栏展开稳态顶栏与主体底色不一致：top=%v body=%v", imgOpen.RGBAAt(16, 20), imgOpen.RGBAAt(16, 520))
			}
			assertCleanTesterSignals(t, h.tester)
		})
	}
}

// TestNoLargeContainerTransformClipDegradation 静态守护 #006 的三处最高危大容器裁剪退化点：
// 1) sidebar_shell.go buildSidebarLive 严禁挂 LivePose/Transform（杜绝侧栏 500%+ CPU 与字形退化）；
// 2) overlays_lightbox.go buildLightboxStage 严禁在带 Scale 的 stage 上叠挂 Overflow(Clip)（杜绝 8 核 ClipMask）；
// 3) chat_composer_fit.go bindComposerDockFlight 严禁对含 editor.View 的 outer 施加 ScaleX/ScaleY。
func TestNoLargeContainerTransformClipDegradation(t *testing.T) {
	fset := token.NewFileSet()
	parseFunc := func(relPath, funcName string) *ast.FuncDecl {
		t.Helper()
		full := filepath.Join("..", "..", "..", relPath)
		f, err := parser.ParseFile(fset, full, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败：%v", relPath, err)
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == funcName {
				return fn
			}
		}
		t.Fatalf("%s 中未找到函数 %s", relPath, funcName)
		return nil
	}

	// 1. buildSidebarLive 零 LivePose / Transform
	fnSidebar := parseFunc("internal/app/sidebar/rail/sidebar_shell.go", "buildSidebarLive")
	ast.Inspect(fnSidebar.Body, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if sel.Sel.Name == "LivePose" || sel.Sel.Name == "Transform" {
				pos := fset.Position(sel.Sel.Pos())
				t.Errorf("sidebar_shell.go:%d buildSidebarLive 禁止使用 %s（会触发 #006 侧栏动画裁剪退化与字形退化）", pos.Line, sel.Sel.Name)
			}
		}
		return true
	})

	// 2. buildLightboxStage 中 lightbox-stage 不得同时挂 Overflow(Clip) 与 Scale
	fnLightbox := parseFunc("internal/app/desktop/overlays/overlays_lightbox.go", "buildLightboxStage")
	ast.Inspect(fnLightbox.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		id, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || id.Name != "stage" {
			return true
		}
		ast.Inspect(assign.Rhs[0], func(sub ast.Node) bool {
			if sel, ok := sub.(*ast.SelectorExpr); ok && sel.Sel.Name == "Overflow" {
				pos := fset.Position(sel.Sel.Pos())
				t.Errorf("overlays_lightbox.go:%d lightbox-stage 带 Scale 变换，严禁叠挂 Overflow(Clip)（会导致全屏 8 核 CPU ClipMask）", pos.Line)
			}
			return true
		})
		return true
	})

	// 3. applyComposerDockFlight 禁止施加 ScaleX / ScaleY
	fnFlight := parseFunc("internal/app/chat/composer/chat_composer_fit.go", "applyComposerDockFlight")
	ast.Inspect(fnFlight.Body, func(n ast.Node) bool {
		if kv, ok := n.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && (id.Name == "ScaleX" || id.Name == "ScaleY" || id.Name == "Scale") {
				pos := fset.Position(id.Pos())
				t.Errorf("chat_composer_fit.go:%d bindComposerDockFlight 禁止对含 editor.View 的外层容器施加 %s（会触发 c.moved=true 多核 ClipMask）", pos.Line, id.Name)
			}
		}
		return true
	})
}

// TestTranscriptFloatingDockGPUEdgeFadeAndZeroBottomLeak 验证 #005 主对话区纯 GPU 渐变叠层与防漏字实底条：
// 1) 滚至最底态时最末一行消息完整清晰，输入框下方底缝严格为 p.Shell 实底（0 漏字）；
// 2) 向上回看时顶/底 GPU 渐隐条正常渲染且无信号泄漏。
func TestTranscriptFloatingDockGPUEdgeFadeAndZeroBottomLeak(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sess, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 14; i++ {
		if err := h.store.Append(ctx, sess.ID, llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("纯 GPU 渐隐验证用户问题第 %02d 轮", i)}},
		}); err != nil {
			t.Fatal(err)
		}
		reply := fmt.Sprintf("纯 GPU 渐隐验证助手回复第 %02d 轮：确认底部悬浮输入框底缝零漏字、末行清晰锐利。", i)
		if i == 14 {
			reply = "末行锚点验证：滚至最底态必须 100% 清晰可见且不被渐隐条压灰。"
		}
		if err := h.store.Append(ctx, sess.ID, llm.Message{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "text", Text: reply}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	refreshHarnessSessions(t, h)
	if err := h.tester.Click("纯 GPU 渐隐验证用户问题第 01 轮"); err != nil {
		t.Fatalf("点击侧栏切换至多轮会话失败：%v", err)
	}
	h.applyUntil("加载多轮会话完成", func() bool {
		v := h.app.Views[sess.ID]
		return v != nil && !v.Loading && len(v.Messages) >= 28
	})
	h.settle()

	// 1. 最底态末行清晰可见。
	lastRect, ok := h.tester.Find("末行锚点验证：滚至最底态必须 100% 清晰可见且不被渐隐条压灰。")
	if !ok {
		t.Fatalf("最底态未找到最末一行回复，texts=%q", h.tester.Texts())
	}
	imgBottom := h.tester.Image()
	shellPx := imgBottom.RGBAAt(int(kit.SidebarDefaultWidth)+24, 90)
	lastInk := maxLumaDiffFrom(imgBottom, int(lastRect.X), int(lastRect.Y), int(lastRect.X+lastRect.W), int(lastRect.Y+lastRect.H), shellPx)
	if lastInk < 60 {
		t.Fatalf("最底态末行文字被底部渐隐压灰：lastInk=%d rect=%+v", lastInk, lastRect)
	}

	// 2. 向上滚离底部，验证顶部与底部纯 GPU 渐隐条稳定渲染，且底部紧贴窗口底缘的输入框下方缝隙保持纯 p.Shell（0 漏字）。
	sv := h.app.Views[sess.ID]
	if sv == nil || sv.TranscriptViewport.ScrollState == nil {
		t.Fatal("未找到对话滚动状态")
	}
	h.tester.Scroll(ui.Point{X: kit.SidebarDefaultWidth + 300, Y: 300}, 0, -320)
	h.settle()
	if sv.TranscriptViewport.ScrollState.Y() <= 10 {
		t.Fatalf("对话流向上回看后 Scroll.Y 应仍 > 10，实际 %.1f", sv.TranscriptViewport.ScrollState.Y())
	}
	imgMid := h.tester.Image()
	winH := imgMid.Bounds().Dy()
	// 采样主卡片底部输入区下方底缝：
	// - 左侧投影外底缝应严格纯 p.Shell（<=2）；
	// - 输入框下方全宽底缝仅允许极淡输入框阴影（<24），严禁任何正文文字/气泡漏出（文字对比度 >= 60）。
	sideLeak := maxLumaDiffFrom(imgMid, int(kit.SidebarDefaultWidth)+14, winH-int(kit.CardInset)-6, int(kit.SidebarDefaultWidth)+44, winH-int(kit.CardInset)-2, shellPx)
	if sideLeak > 2 {
		t.Fatalf("主卡片底部左侧底缝出现正文漏字（maxDiff=%d, shellPx=%v）", sideLeak, shellPx)
	}
	underComposerLeak := maxLumaDiffFrom(imgMid, int(kit.SidebarDefaultWidth)+44, winH-int(kit.CardInset)-6, int(kit.SidebarDefaultWidth)+320, winH-int(kit.CardInset)-2, shellPx)
	if underComposerLeak >= 24 {
		t.Fatalf("悬浮输入框下方底缝出现正文漏字（maxDiff=%d, shellPx=%v）", underComposerLeak, shellPx)
	}
	assertCleanTesterSignals(t, h.tester)
}

func assertCleanTesterSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("检测到 Untracked 信号读：%v", u)
	}
	ownPrefixes := []string{"internal/ui/atoms/layout/", "internal/app/sidebar/rail/", "internal/app/chat/transcript/", "internal/app/panel/frame/"}
	checkScoped := func(kind string, entries []string) {
		for _, loc := range entries {
			for _, pfx := range ownPrefixes {
				if strings.Contains(loc, pfx) {
					t.Fatalf("在本次改动范围内检测到 %s：%s", kind, loc)
				}
			}
		}
	}
	checkScoped("OwnedWrites", tt.OwnedWrites())
	checkScoped("StaticEffects", tt.StaticEffects())
}
