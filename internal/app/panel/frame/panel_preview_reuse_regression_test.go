// panel_preview_reuse_regression_test.go 验证重复点击已打开文件预览、磁盘改动后复用与手动刷新不闪烁「正在读取文件...」且保留视口状态。
package frame_test

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	panelpreview "plume/internal/app/panel/preview"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

func waitUntilWithoutLoadingFlash(t *testing.T, h *panelHarness, st *state.PreviewPanelState, loadingText, what string, done func() bool) {
	t.Helper()
	h.applyUntil(what, func() bool {
		h.tester.Frame()
		if st.Mode == state.PreviewLoading || h.tester.HasText(loadingText) {
			t.Fatalf("%s 期间不应闪烁进入 PreviewLoading：mode=%v", what, st.Mode)
		}
		return done()
	})
}

func TestPreviewReuseSameFileDoesNotFlickerOrResetState(t *testing.T) {
	h := newPanelHarness(t)
	h.app.setGateway(testGateway)
	h.app.SidebarOpen = false
	h.app.Prefs.PanelWidth = 560
	h.tester.SetSize(1200, 760)

	root := t.TempDir()
	codePath := filepath.Join(root, "sidebar_shell.go")
	var src strings.Builder
	src.WriteString("package rail\n\n")
	for i := 3; i <= 120; i++ {
		src.WriteString("func buildRow() { _ = 1 }\n")
	}
	if err := os.WriteFile(codePath, []byte(src.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(root, "sample.png")
	writeCenterBoxTransparentPNG(t, imgPath, 400, 300)
	missingPath := filepath.Join(root, "pending.go")

	h.app.Projects = []project.Project{{ID: "p-reuse", Name: "demo", Path: root}}
	h.app.Sessions = []session.Summary{{ID: "s-reuse", ProjectID: "p-reuse", CWD: root, Title: "reuse-test"}}
	h.app.CurrentID = "s-reuse"

	m := locales.In("zh-Hans")
	loadingText := m.PreviewLoading()

	// 配对正向检查：首次冷打开尚未加载的文件时，异步完成前确应处于 PreviewLoading 并渲染「正在读取文件...」，证明下方负向断言有效。
	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, codePath)
	codeTab := h.app.ActivePanelTab()
	if codeTab == nil || codeTab.Preview == nil {
		t.Fatal("冷打开代码文件后应创建预览标签")
	}
	codeSt := codeTab.Preview
	if codeSt.Mode != state.PreviewLoading {
		t.Fatalf("冷打开未缓存文件首帧应处于 PreviewLoading，got=%v", codeSt.Mode)
	}
	h.tester.Frame()
	if !h.tester.HasText(loadingText) {
		t.Fatalf("冷加载期间界面应出现 %q，当前文本=%q", loadingText, h.tester.Texts())
	}
	h.applyUntil("代码文件首次加载完成", func() bool {
		return codeSt.Mode == state.PreviewCode && codeSt.Ed != nil
	})
	h.settle()
	codeSt.Ed.SetScrollY(180)
	h.tester.Frame()

	// 1. 连续点击同一代码文件（无行号）：每帧不得切回 PreviewLoading、不得出现加载文案、LoadGen 不涨且滚动位不丢失。
	codeGenBefore := codeSt.LoadGen
	codeEdBefore := codeSt.Ed
	for click := 1; click <= 3; click++ {
		panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, codePath)
		h.tester.Frame()
		if codeSt.Mode != state.PreviewCode {
			t.Fatalf("第 %d 次重复点击同一代码文件后 Mode 异常切为 %v（期望保持 PreviewCode）", click, codeSt.Mode)
		}
		if h.tester.HasText(loadingText) {
			t.Fatalf("第 %d 次重复点击同一代码文件时闪烁出现 %q", click, loadingText)
		}
		if codeSt.Ed != codeEdBefore {
			t.Fatalf("第 %d 次重复点击同一未改动文件不应重建编辑器实例", click)
		}
		if codeSt.Ed.ScrollY() < 100 {
			t.Fatalf("第 %d 次重复点击后滚动位被重置：scrollY=%v", click, codeSt.Ed.ScrollY())
		}
		if codeSt.LoadGen != codeGenBefore {
			t.Fatalf("第 %d 次重复点击未改动文件不应递增 LoadGen：before=%d after=%d", click, codeGenBefore, codeSt.LoadGen)
		}
	}
	h.settle()
	if codeSt.LoadGen != codeGenBefore {
		t.Fatalf("磁盘未改动时复用标签不应触发异步重载：before=%d after=%d", codeGenBefore, codeSt.LoadGen)
	}

	// 2. 重复点击同一图片文件：不得闪烁加载态，且保留用户缩放与平移偏移。
	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, imgPath)
	h.applyUntil("图片预览首次加载完成", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Preview != nil && tab.Preview.Mode == state.PreviewImage && tab.Preview.Bitmap != nil
	})
	h.settle()
	imgSt := h.app.ActivePanelTab().Preview
	imgSt.ImgView.HasCustomScale = true
	imgSt.ImgView.Scale = 2.0
	imgSt.ImgView.OffsetX = 40
	imgSt.ImgView.OffsetY = -20
	imgSt.ImgView.Gliding = false
	h.tester.Frame()
	imgGenBefore := imgSt.LoadGen

	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, imgPath)
	h.tester.Frame()
	if imgSt.Mode != state.PreviewImage || h.tester.HasText(loadingText) {
		t.Fatalf("重复点击同一图片不应闪烁加载态：mode=%v texts=%q", imgSt.Mode, h.tester.Texts())
	}
	if !imgSt.ImgView.HasCustomScale || math.Abs(float64(imgSt.ImgView.Scale-2.0)) > 1e-3 || imgSt.ImgView.OffsetX != 40 || imgSt.ImgView.OffsetY != -20 {
		t.Fatalf("重复点击同一图片不应重置缩放平移：%+v", imgSt.ImgView)
	}
	if imgSt.LoadGen != imgGenBefore {
		t.Fatalf("未改动图片复用不应递增 LoadGen：before=%d after=%d", imgGenBefore, imgSt.LoadGen)
	}

	// 3. 切回代码标签并在磁盘改动后再次点击同一文件：应无缝热刷新（全程不落回 PreviewLoading），并保留滚动位。
	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, codePath)
	h.tester.Frame()
	if h.app.ActivePanelTab() != codeTab || codeSt.Mode != state.PreviewCode {
		t.Fatalf("切回已有代码标签应直接激活且不重置：active=%v mode=%v", h.app.ActivePanelTab(), codeSt.Mode)
	}
	updated := src.String() + "// UPDATED_ON_RECLICK\n"
	if err := os.WriteFile(codePath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(4 * time.Second)
	if err := os.Chtimes(codePath, future, future); err != nil {
		t.Fatal(err)
	}

	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, codePath)
	waitUntilWithoutLoadingFlash(t, h, codeSt, loadingText, "磁盘改动后复点热刷新", func() bool {
		return strings.Contains(codeSt.Text, "UPDATED_ON_RECLICK")
	})
	if codeSt.Ed == nil || codeSt.Ed.ScrollY() < 100 {
		t.Fatalf("无闪热刷新后应尽量保留原滚动位：scrollY=%v", codeSt.Ed.ScrollY())
	}

	// 4. 磁盘改动后带行号复点同一文件：同样不闪烁加载态，并在刷新完成后定位高亮目标行。
	lines := strings.Split(updated, "\n")
	lines[11] = "func targetLine12Updated() { _ = 12 }"
	updated2 := strings.Join(lines, "\n")
	if err := os.WriteFile(codePath, []byte(updated2), 0o644); err != nil {
		t.Fatal(err)
	}
	future2 := time.Now().Add(8 * time.Second)
	if err := os.Chtimes(codePath, future2, future2); err != nil {
		t.Fatal(err)
	}
	panelpreview.OpenFilePreviewAtLine(&h.app.App, &h.app.previewHost, nil, codePath, 12)
	waitUntilWithoutLoadingFlash(t, h, codeSt, loadingText, "磁盘改动后带行号复点热刷新", func() bool {
		return strings.Contains(codeSt.Text, "targetLine12Updated")
	})
	if codeSt.RevealLine != 12 {
		t.Fatalf("带行号热刷新后应保留第 12 行高亮目标，got=%d", codeSt.RevealLine)
	}

	// 5. 处于 PreviewError 的标签在文件恢复后再次点击，仍可正常重试加载成功。
	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, missingPath)
	h.applyUntil("缺失文件进入 PreviewError", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Preview != nil && tab.Preview.Mode == state.PreviewError
	})
	errSt := h.app.ActivePanelTab().Preview
	if err := os.WriteFile(missingPath, []byte("package pending\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, missingPath)
	h.applyUntil("PreviewError 标签复点后应重试恢复为代码预览", func() bool {
		return errSt.Mode == state.PreviewCode && strings.Contains(errSt.Text, "package pending")
	})
}

func TestPreviewSeamlessManualReloadDoesNotFlashLoading(t *testing.T) {
	h := newPanelHarness(t)
	h.app.setGateway(testGateway)
	h.app.SidebarOpen = false
	h.app.Prefs.PanelWidth = 560
	h.tester.SetSize(1200, 760)

	root := t.TempDir()
	codePath := filepath.Join(root, "manual_reload.go")
	var src strings.Builder
	src.WriteString("package reload\n\n")
	for range 100 {
		src.WriteString("const stableLine = 1\n")
	}
	if err := os.WriteFile(codePath, []byte(src.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	h.app.Projects = []project.Project{{ID: "p-man", Name: "demo", Path: root}}
	h.app.Sessions = []session.Summary{{ID: "s-man", ProjectID: "p-man", CWD: root, Title: "man-test"}}
	h.app.CurrentID = "s-man"

	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, nil, codePath)
	h.applyUntil("初始代码加载完成", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Preview != nil && tab.Preview.Mode == state.PreviewCode && tab.Preview.Ed != nil
	})
	h.settle()
	st := h.app.ActivePanelTab().Preview
	st.Ed.SetScrollY(160)
	h.tester.Frame()
	oldEd := st.Ed

	if err := os.WriteFile(codePath, []byte(src.String()+"// MANUAL_RELOADED\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := locales.In("zh-Hans")
	loadingText := m.PreviewLoading()
	if err := h.tester.Click(m.PreviewReloadLabel()); err != nil {
		t.Fatalf("点击刷新按钮失败：%v", err)
	}
	waitUntilWithoutLoadingFlash(t, h, st, loadingText, "手动刷新按钮无缝重载", func() bool {
		return st.Ed != oldEd && strings.Contains(st.Text, "MANUAL_RELOADED")
	})
	if st.Ed == nil || st.Ed.ScrollY() < 100 {
		t.Fatalf("手动无闪刷新后应保留原滚动位：scrollY=%v", st.Ed.ScrollY())
	}
}
