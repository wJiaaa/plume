package markdown

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
)

const tinySVG = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16"/></svg>`

func TestFileImagePathRejectsTraversalAndAbsolutePaths(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	insideFile := filepath.Join(base, "ok.svg")
	outsideFile := filepath.Join(outside, "secret.svg")
	if err := os.WriteFile(insideFile, []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideFile, []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outsideFile, filepath.Join(base, "escape.svg"))

	if got, err := FileImagePath(base, "ok.svg"); err != nil || got == "" {
		t.Fatalf("目录内合法 SVG 应校验通过：got=%q err=%v", got, err)
	}
	for _, bad := range []string{outsideFile, "../" + filepath.Base(outside) + "/secret.svg", "escape.svg"} {
		if _, err := FileImagePath(base, bad); !errors.Is(err, os.ErrPermission) {
			t.Errorf("FileImagePath(%q) err = %v, want os.ErrPermission", bad, err)
		}
	}
}

func TestPendingImageDoesNotTriggerLoadImage(t *testing.T) {
	var calls atomic.Int32
	called := make(chan struct{}, 4)
	opts := &Options{
		LoadImage: func(_ context.Context, _ string) (ui.ImageSource, error) {
			calls.Add(1)
			called <- struct{}{}
			return nil, os.ErrNotExist
		},
	}
	waitCall := func(want int32) {
		t.Helper()
		select {
		case <-called:
		case <-time.After(2 * time.Second):
			t.Fatalf("等待第 %d 次 LoadImage 调用超时", want)
		}
		if got := calls.Load(); got != want {
			t.Fatalf("LoadImage 调用次数 = %d, want %d", got, want)
		}
	}
	src := ui.NewSignal("![preview](pic.sv")
	tt := ui.NewTester(func() { View(src, opts) }, 400, 300)
	tt.Frame()
	if calls.Load() != 0 {
		t.Fatalf("流式未闭合图片语法不应触发 LoadImage，实际调用 %d 次", calls.Load())
	}

	src.Set("![preview](pic.svg)")
	tt.Frame()
	waitCall(1)

	opts.ClearImages()
	tt.Frame()
	waitCall(2)
	assertCleanTester(t, tt)
}

func TestLocalFileImagesDirCreatedLaterAndRevealClockRollback(t *testing.T) {
	laterDir := filepath.Join(t.TempDir(), "created-later")
	load := LocalFileImages(laterDir, nil)
	if err := os.MkdirAll(laterDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(laterDir, "ok.svg"), []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	if src, err := load(context.Background(), "ok.svg"); err != nil || src == nil {
		t.Fatalf("目录延后创建后合法相对 SVG 应加载成功：src=%v err=%v", src, err)
	}

	// 验证时钟回拨（now 早于 last）不会导致负下标 Panic。
	rs := &revealState{}
	tt := ui.NewTester(func() {
		c := ui.Current()
		rs.Last = c.Now().Add(5 * time.Second)
		shown, _ := rs.Step("hello world", true, &Reveal{Unit: ByCharacter})
		if shown < 0 || shown > 11 {
			t.Errorf("时钟回拨后 shown 越界：%d", shown)
		}
	}, 400, 300)
	tt.Frame()
}

func TestLocalFileImagesAndRemotePolicySwitch(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	extFile := filepath.Join(outside, "ext.svg")
	if err := os.WriteFile(extFile, []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	symFile := filepath.Join(base, "sym.svg")
	_ = os.Symlink(extFile, symFile)

	denyPath := filepath.Join(outside, "blocked.svg")
	_ = os.WriteFile(denyPath, []byte(tinySVG), 0o644)
	validate := func(p string) error {
		if filepath.Base(p) == "blocked.svg" {
			return os.ErrPermission
		}
		return nil
	}

	loader := LocalFileImages(base, validate)
	if src, err := loader(context.Background(), extFile); err != nil || src == nil {
		t.Fatalf("LocalFileImages 应允许通过校验的本机绝对路径：src=%v err=%v", src, err)
	}
	if src, err := loader(context.Background(), "sym.svg"); err != nil || src == nil {
		t.Fatalf("LocalFileImages 应允许通过校验的本机软链：src=%v err=%v", src, err)
	}
	if _, err := loader(context.Background(), denyPath); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("未通过 validate 的路径应返回 ErrPermission，got=%v", err)
	}

	// 验证远程图片策略：默认关闭（回复态保持链接胶囊、不触发 LoadImage），开启后 HTTPS 触发 LoadImage。
	var remoteCalls atomic.Int32
	called := make(chan struct{}, 2)
	opts := &Options{
		LoadImage: func(_ context.Context, _ string) (ui.ImageSource, error) {
			remoteCalls.Add(1)
			select {
			case called <- struct{}{}:
			default:
			}
			return ui.ParseSVG([]byte(tinySVG))
		},
	}
	ttReply := ui.NewTester(func() {
		View("![远程图](https://example.com/a.svg)", opts)
	}, 400, 200)
	ttReply.Frame()
	if remoteCalls.Load() != 0 {
		t.Fatalf("默认回复态远程图不应调用 LoadImage，actual=%d", remoteCalls.Load())
	}
	if !ttReply.HasText("远程图") {
		t.Fatalf("回复态远程图应渲染链接胶囊文本，画面=%q", ttReply.Texts())
	}
	assertCleanTester(t, ttReply)

	opts.SetAllowRemoteImages(true)
	ttDoc := ui.NewTester(func() {
		View("![文档远图](https://example.com/b.svg)", opts)
	}, 400, 200)
	ttDoc.Frame()
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatalf("开启 AllowRemoteImages 后 HTTPS 图片应触发 LoadImage")
	}
	assertCleanTester(t, ttDoc)
}

func TestMarkdownImagesLoadInlineAndBlockThenOpenLightbox(t *testing.T) {
	started := make(chan struct{})
	done := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	var opened ImageInfo
	opts := &Options{
		ImageScope: "workspace-a",
		LoadImage: func(_ context.Context, url string) (ui.ImageSource, error) {
			calls.Add(1)
			close(started)
			<-release
			close(done)
			if url != "hero.svg" {
				return nil, errors.New("unexpected image URL")
			}
			return ui.ParseSVG([]byte(tinySVG))
		},
		OpenImage: func(info ImageInfo) { opened = info },
	}
	source := "![hero](hero.svg)\n\ninline ![hero](hero.svg)"
	tt := ui.NewTester(func() { View(source, opts) }, 500, 300)
	tt.Frame()
	<-started
	if calls.Load() != 1 {
		t.Fatalf("同一工作区同一图片应只启动一次加载，实际 %d 次", calls.Load())
	}
	close(release)
	<-done
	var clickErr error
	for attempt := 0; attempt < 100 && opened.State != ImageReady; attempt++ {
		tt.Frame()
		clickErr = tt.Click("hero")
	}
	if clickErr != nil {
		t.Fatalf("加载完成后的图片应可点击打开灯箱：%v", clickErr)
	}
	if opened.URL != "hero.svg" || opened.Alt != "hero" || opened.State != ImageReady {
		t.Fatalf("图片加载完成并刷新后应打开灯箱，回调信息异常：%+v", opened)
	}
	assertCleanTester(t, tt)
}

func TestMarkdownImageFailureKeepsAccessibleFallback(t *testing.T) {
	done := make(chan struct{})
	opts := &Options{LoadImage: func(context.Context, string) (ui.ImageSource, error) {
		close(done)
		return nil, os.ErrNotExist
	}}
	tt := ui.NewTester(func() { View("![missing](missing.svg)", opts) }, 400, 160)
	tt.Frame()
	<-done
	tt.Frame()
	tt.Frame()
	if !tt.HasText("missing") {
		t.Fatalf("图片失败后应保留 alt 占位文字，画面为 %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestMarkdownImageInsideLinkKeepsLinkAction(t *testing.T) {
	done := make(chan struct{})
	var linked string
	opts := &Options{
		LoadImage: func(context.Context, string) (ui.ImageSource, error) {
			defer close(done)
			return ui.ParseSVG([]byte(tinySVG))
		},
		OnLink: func(url string) { linked = url },
	}
	tt := ui.NewTester(func() { View("[![linked](hero.svg)](https://example.com)", opts) }, 500, 160)
	tt.Frame()
	<-done
	var clickErr error
	for attempt := 0; attempt < 100 && linked == ""; attempt++ {
		tt.Frame()
		clickErr = tt.Click("linked")
	}
	if clickErr != nil {
		t.Fatalf("链接中的图片应可点击：%v", clickErr)
	}
	if linked != "https://example.com" {
		t.Fatalf("链接中的图片不应打开灯箱，应触发外层链接：%q", linked)
	}
	assertCleanTester(t, tt)
}

func TestFileImagePathDoesNotAliasSameNameAcrossWorkspaces(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, "same.svg"), []byte(tinySVG), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	firstPath, err := FileImagePath(first, "same.svg")
	if err != nil {
		t.Fatal(err)
	}
	secondPath, err := FileImagePath(second, "same.svg")
	if err != nil {
		t.Fatal(err)
	}
	if firstPath == secondPath {
		t.Fatalf("不同 workspace 的同名图片不应共享路径：%q", firstPath)
	}
}

func TestImageInfoReportsLoadingThenFailure(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	var calls int
	o := &Options{LoadImage: func(context.Context, string) (ui.ImageSource, error) {
		calls++
		close(started)
		<-release
		close(done)
		return nil, errors.New("broken image")
	}}
	var v *ViewElement
	tt := ui.NewTester(func() { v = View("text", o) }, 400, 120)
	state := v.st.imageInfo("missing.png", "备用文字", "", false).State
	<-started
	if state != ImageLoading {
		t.Fatalf("首次读取状态 = %v，期望 ImageLoading", state)
	}
	close(release)
	<-done
	tt.Frame()
	state = v.st.imageInfo("missing.png", "备用文字", "", false).State
	if state != ImageFailed {
		t.Fatalf("失败读取状态 = %v，期望 ImageFailed", state)
	}
	if calls != 1 {
		t.Fatalf("同一 URL 应只调用一次加载器，实际 %d 次", calls)
	}
	assertCleanTester(t, tt)
}

func TestOptionsValueCopyPreservesFieldsAndSharedImageCache(t *testing.T) {
	synctest.Test(t, checkSharedImageCache)
}

func checkSharedImageCache(t *testing.T) {
	sharedCache := &ImageCache{}
	var localCalls, remoteCalls atomic.Int32
	localLoaded := make(chan struct{}, 4)
	remoteLoaded := make(chan struct{}, 4)

	tokenScanner := func(text string, _ int) []InlineToken {
		if text == "@token" {
			return []InlineToken{{Start: 0, End: len(text)}}
		}
		return nil
	}
	srcOpts := &Options{
		Images:         sharedCache,
		ImageScope:     "shared-scope",
		HardBreaks:     true,
		WrapCode:       true,
		ShareSelection: true,
		InlineTokens:   tokenScanner,
		LoadImage: func(_ context.Context, rawURL string) (ui.ImageSource, error) {
			if rawURL == "shared.svg" {
				localCalls.Add(1)
				localLoaded <- struct{}{}
			} else {
				remoteCalls.Add(1)
				remoteLoaded <- struct{}{}
			}
			return ui.ParseSVG([]byte(tinySVG))
		},
	}

	// 纯值拷贝不得触发 go vet copylocks，且完整保留 InlineTokens 等配置字段与共享 *ImageCache 指针。
	copied := *srcOpts
	if copied.Images != sharedCache {
		t.Fatalf("值拷贝后 Images 指针不一致: got=%p want=%p", copied.Images, sharedCache)
	}
	if copied.ImageScope != srcOpts.ImageScope || !copied.HardBreaks || !copied.WrapCode || !copied.ShareSelection {
		t.Fatalf("值拷贝遗漏基础配置字段: %+v", copied)
	}
	if copied.InlineTokens == nil || len(copied.InlineTokens("@token", 0)) != 1 {
		t.Fatalf("值拷贝必须保留 InlineTokens 回调")
	}

	var viewA, viewB *ViewElement
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			viewA = View("inline ![local-a](shared.svg)", srcOpts)
			viewA.Key("copy-a")
			viewB = View("![local-b](shared.svg)\n\n![remote-b](https://example.com/r.svg)", &copied)
			viewB.Key("copy-b")
		})
	}, 480, 320)
	defer tt.Close()

	waitChan := func(ch <-chan struct{}, label string) {
		t.Helper()
		select {
		case <-ch:
			// 加载器先发信号再解码，须等缓存版本和视图通知都已发布。
			synctest.Wait()
		case <-time.After(2 * time.Second):
			t.Fatalf("等待 %s 超时", label)
		}
	}

	tt.Frame()
	waitChan(localLoaded, "共享本地图片首次解码")
	tt.Frame()
	if got := localCalls.Load(); got != 1 {
		t.Fatalf("共享 *ImageCache 的两个视图应去重仅解码 1 次，actual=%d", got)
	}
	if remoteCalls.Load() != 0 {
		t.Fatalf("默认关闭远程图时不应加载 HTTPS 图片，actual=%d", remoteCalls.Load())
	}
	if srcOpts.ImageRevision() != sharedCache.Revision() || copied.ImageRevision() != sharedCache.Revision() || sharedCache.Revision() == 0 {
		t.Fatalf("共享缓存版本号不一致: src=%d copied=%d cache=%d",
			srcOpts.ImageRevision(), copied.ImageRevision(), sharedCache.Revision())
	}

	// 在源 Options 上开启远程图，副本 Options 挂载的视图订阅者必须收到通知并加载远程图。
	srcOpts.SetAllowRemoteImages(true)
	if !copied.AllowsRemoteImages() || !sharedCache.AllowsRemote() {
		t.Fatalf("共享缓存开启远程图后副本与缓存读值必须同步为 true")
	}
	tt.Frame()
	waitChan(remoteLoaded, "副本视图响应远程图开关")
	tt.Frame()
	if got := remoteCalls.Load(); got != 1 {
		t.Fatalf("开启远程图后应仅加载 1 次，actual=%d", got)
	}

	// 在副本 Options 上触发 ClearImages，必须清空共享缓存并唤醒双方订阅者（行内图片视图立即重载）。
	revBeforeClear := sharedCache.Revision()
	copied.ClearImages()
	if sharedCache.Revision() <= revBeforeClear {
		t.Fatalf("ClearImages 应递增共享缓存版本号: before=%d after=%d", revBeforeClear, sharedCache.Revision())
	}
	tt.Frame()
	waitChan(localLoaded, "ClearImages 后行内图片视图重新加载共享本地图")
	waitChan(remoteLoaded, "ClearImages 后块图视图重新加载远程图")
	tt.Frame()
	if got := localCalls.Load(); got != 2 {
		t.Fatalf("ClearImages 后共享本地图应重载 1 次（总计 2 次），actual=%d", got)
	}
	wantRev := sharedCache.Revision()
	if viewA.st.imgTick.Peek() != wantRev || viewB.st.imgTick.Peek() != wantRev {
		t.Fatalf("双方视图订阅者均应同步至最新共享缓存版本号 %d: viewA=%d viewB=%d",
			wantRev, viewA.st.imgTick.Peek(), viewB.st.imgTick.Peek())
	}
	assertCleanTester(t, tt)
}

func solidTestBitmap(fill color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 36, 24))
	draw.Draw(img, img.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
	return ui.NewBitmap(img)
}

func imageCenterPixel(tt *ui.Tester, a ui.AccessInfo, width float32) color.RGBA {
	b := a.Bounds
	img := tt.Image()
	scale := float32(img.Bounds().Dx()) / width
	return img.RGBAAt(int((b.X+b.W/2)*scale), int((b.Y+b.H/2)*scale))
}

func waitImageColor(t *testing.T, tt *ui.Tester, alt string, want color.RGBA, width float32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if a, ok := tt.AccessByRole(ui.RoleImage, alt); ok && a.Bounds.W > 0 {
			if imageCenterPixel(tt, a, width) == want {
				return
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	a, ok := tt.AccessByRole(ui.RoleImage, alt)
	if !ok {
		t.Fatalf("未找到图片无障碍节点 %q", alt)
	}
	t.Fatalf("图片 %q 中心像素 = %v，期望 %v", alt, imageCenterPixel(tt, a, width), want)
}

func TestSetImageFirstFrameAndReplacesPendingLoad(t *testing.T) {
	const url = "art/diagram.png"
	const src = "![Diagram](" + url + ")"
	red := color.RGBA{R: 240, G: 15, B: 30, A: 255}
	green := color.RGBA{R: 20, G: 200, B: 40, A: 255}
	blue := color.RGBA{R: 15, G: 30, B: 240, A: 255}

	// 未配置 LoadImage 时，提前 SetImage 的图片在共享 Options 的所有视图首帧立即可见，且隔离到各自 Options。
	oPre := &Options{ImageScope: "scope-a"}
	oPre.SetImage(url, solidTestBitmap(red))
	first := ui.NewTester(func() { View(src, oPre) }, 200, 120)
	defer first.Close()
	second := ui.NewTester(func() { View(src, oPre) }, 200, 120)
	defer second.Close()
	waitImageColor(t, first, "Diagram", red, 200)
	waitImageColor(t, second, "Diagram", red, 200)
	assertCleanTester(t, first)
	assertCleanTester(t, second)

	otherScope := ui.NewTester(func() { View(src, &Options{Images: oPre.Images, ImageScope: "scope-b"}) }, 200, 120)
	defer otherScope.Close()
	otherScope.Frame()
	if a, ok := otherScope.AccessByRole(ui.RoleImage, "Diagram"); ok && imageCenterPixel(otherScope, a, 200) == red {
		t.Fatal("不同 ImageScope 不应串用 SetImage 缓存")
	}
	assertCleanTester(t, otherScope)

	// SetImage 替换运行中的 LoadImage，旧加载结束不得覆盖，后续 SetImage 原地替换，传 nil 遗忘后供新视图重载。
	started := make(chan string, 2)
	release := make(chan struct{})
	loadDone := make(chan struct{}, 2)
	loaded := solidTestBitmap(blue)
	o := &Options{
		LoadImage: func(_ context.Context, u string) (ui.ImageSource, error) {
			started <- u
			<-release
			loadDone <- struct{}{}
			return loaded, nil
		},
	}
	tt := ui.NewTester(func() { View(src, o) }, 200, 120)
	defer tt.Close()
	tt.Frame()
	select {
	case got := <-started:
		if got != url {
			t.Fatalf("LoadImage 收到 %q，期望 %q", got, url)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待 LoadImage 启动超时")
	}

	o.SetImage(url, solidTestBitmap(red))
	waitImageColor(t, tt, "Diagram", red, 200)

	close(release)
	select {
	case <-loadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("等待旧 LoadImage 返回超时")
	}
	tt.Frame()
	waitImageColor(t, tt, "Diagram", red, 200)

	o.SetImage(url, solidTestBitmap(green))
	waitImageColor(t, tt, "Diagram", green, 200)

	o.SetImage(url, nil)
	again := ui.NewTester(func() { View(src, o) }, 200, 120)
	defer again.Close()
	again.Frame()
	select {
	case got := <-started:
		if got != url {
			t.Fatalf("遗忘后重载收到 %q，期望 %q", got, url)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SetImage(url, nil) 后新建视图未重新触发 LoadImage")
	}
	waitImageColor(t, again, "Diagram", blue, 200)
	assertCleanTester(t, tt)
	assertCleanTester(t, again)
}

func TestSetImageWithoutLoadImageHotRefreshAndCleanup(t *testing.T) {
	const url = "art/diagram.png"
	const src = "![Diagram](" + url + ")"
	red := color.RGBA{R: 240, G: 15, B: 30, A: 255}
	green := color.RGBA{R: 20, G: 200, B: 40, A: 255}

	// 1. 未设置 LoadImage 时先挂载 View、Stream 与行内图片视图，再跨协程调用 SetImage 立即热刷新。
	o := &Options{}
	streamSrc := ui.NewSignal("![Diagram](art/dia")
	view := ui.NewTester(func() { View(src, o) }, 200, 120)
	defer view.Close()
	stream := ui.NewTester(func() { Stream(streamSrc, true, o) }, 200, 120)
	defer stream.Close()
	inlineView := ui.NewTester(func() { View("inline ![Diagram]("+url+")", o) }, 240, 120)
	defer inlineView.Close()

	view.Frame()
	stream.Frame()
	streamSrc.Set(src)
	stream.Frame()
	inlineView.Frame()
	if !inlineView.HasText("inline [Diagram]") {
		t.Fatalf("SetImage 前行内图片应显示 alt 占位，实际=%q", inlineView.Texts())
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		o.SetImage(url, solidTestBitmap(red))
	}()
	<-done
	waitImageColor(t, view, "Diagram", red, 200)
	waitImageColor(t, stream, "Diagram", red, 200)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		inlineView.Frame()
		if !inlineView.HasText("inline [Diagram]") {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if inlineView.HasText("inline [Diagram]") {
		t.Fatalf("SetImage 后行内图片未热刷新：%q", inlineView.Texts())
	}

	o.SetImage(url, solidTestBitmap(green))
	waitImageColor(t, view, "Diagram", green, 200)
	waitImageColor(t, stream, "Diagram", green, 200)
	assertCleanTester(t, view)
	assertCleanTester(t, stream)
	assertCleanTester(t, inlineView)

	// 2. 卸载全部等待视图后空占位条目必须从 ImageCache 彻底回收，无条目泄漏。
	oClean := &Options{}
	cacheKey := oClean.imageCacheKey(url)
	showA := ui.NewSignal(true)
	showB := ui.NewSignal(true)
	first := ui.NewTester(func() { ui.Show(showA.Get, func() { View(src, oClean) }) }, 200, 120)
	defer first.Close()
	second := ui.NewTester(func() { ui.Show(showB.Get, func() { View(src, oClean) }) }, 200, 120)
	defer second.Close()
	first.Frame()
	second.Frame()

	showA.Set(false)
	first.Frame()
	if _, ok := oClean.Images.images[cacheKey]; !ok {
		t.Fatal("仍有其他等待视图挂载时不得提前回收占位条目")
	}

	showB.Set(false)
	second.Frame()
	if _, ok := oClean.Images.images[cacheKey]; ok {
		t.Fatal("最后一个等待视图卸载后占位条目残留泄漏")
	}
	if got := len(oClean.Images.images); got != 0 {
		t.Fatalf("占位条目回收后剩余 %d 项，期望 0", got)
	}

	oClean.SetImage(url, solidTestBitmap(red))
	showA.Set(true)
	waitImageColor(t, first, "Diagram", red, 200)

	showA.Set(false)
	first.Frame()
	later := ui.NewTester(func() { View(src, oClean) }, 200, 120)
	defer later.Close()
	waitImageColor(t, later, "Diagram", red, 200)
	assertCleanTester(t, first)
	assertCleanTester(t, second)
	assertCleanTester(t, later)
}

func TestSetImageConcurrentUnmountNeverDropsImage(t *testing.T) {
	red := color.RGBA{R: 240, G: 15, B: 30, A: 255}
	bmp := solidTestBitmap(red)
	o := &Options{}
	for i := range 50 {
		url := fmt.Sprintf("art/concurrent-%d.png", i)
		src := "![Diagram](" + url + ")"
		shown := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			ui.Show(shown.Get, func() { View(src, o) })
		}, 200, 120)
		tt.Frame()

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			o.SetImage(url, bmp)
		})
		close(start)
		shown.Set(false)
		tt.Frame()
		wg.Wait()
		assertCleanTester(t, tt)
		tt.Close()

		later := ui.NewTester(func() { View(src, o) }, 200, 120)
		waitImageColor(t, later, "Diagram", red, 200)
		assertCleanTester(t, later)
		later.Close()
	}
}

func TestImageLoadAfterInvalidation(t *testing.T) {
	for _, mode := range []string{"clear", "clear and replace", "evict and replace", "forget and set", "set"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				cache := &ImageCache{}
				var calls, notifications int
				fresh := refreshSolidBitmap(8, 8, color.NRGBA{G: 255, A: 255})
				o := &Options{Images: cache, LoadImage: func(context.Context, string) (ui.ImageSource, error) {
					calls++
					if calls == 1 {
						<-release
						return ui.ParseSVG([]byte(tinySVG))
					}
					return fresh, nil
				}}
				st := &viewState{o: o}
				defer cache.subscribeImageChange(st, func() { notifications++ })()
				lookup := func() ImageInfo { return st.imageInfo("hero.svg", "hero", "", false) }
				lookup()
				synctest.Wait()
				wantCalls := 1
				switch mode {
				case "evict and replace":
					cache.mu.Lock()
					cache.evictOldestImagesLocked(1)
					cache.mu.Unlock()
					lookup()
					wantCalls++
				case "forget and set":
					o.SetImage("hero.svg", nil)
					o.SetImage("hero.svg", fresh)
				case "set":
					o.SetImage("hero.svg", fresh)
				default:
					o.ClearImages()
					if mode == "clear and replace" {
						lookup()
						wantCalls++
					}
				}
				synctest.Wait()
				rev, sent := cache.Revision(), notifications
				close(release)
				synctest.Wait()
				if cache.Revision() != rev || notifications != sent {
					t.Errorf("旧结果发布了变更，版本 %d → %d，通知 %d → %d", rev, cache.Revision(), sent, notifications)
				}
				count, size := len(cache.images), cache.imageBytes
				if mode == "clear" {
					if count != 0 || size != 0 {
						t.Fatalf("清空后仍有 %d 项、%d 字节", count, size)
					}
				} else if count != 1 || size != 8*8*4 || lookup().Source != fresh || calls != wantCalls {
					t.Fatalf("同键新图片被污染，%d 项、%d 字节、加载 %d 次", count, size, calls)
				}
			})
		})
	}
}

func TestReadyBlockImageRefreshOnClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := refreshSolidBitmap(32, 32, color.NRGBA{R: 255, A: 255})
		second := refreshSolidBitmap(32, 32, color.NRGBA{G: 255, A: 255})
		var calls int
		var opened ui.ImageSource
		o := &Options{
			LoadImage: func(_ context.Context, url string) (ui.ImageSource, error) {
				if url != "hero.svg" {
					return first, nil
				}
				calls++
				if calls == 1 {
					return first, nil
				}
				return second, nil
			},
			OpenImage: func(info ImageInfo) { opened = info.Source },
		}
		var v *ViewElement
		tt := ui.NewTester(func() { v = View("![hero](hero.svg)", o) }, 320, 240)
		defer tt.Close()
		check := func(want *ui.Bitmap, count int) {
			t.Helper()
			for range 3 {
				tt.Frame()
				synctest.Wait()
			}
			if calls != count {
				t.Fatalf("块图加载 %d 次，期望 %d 次", calls, count)
			}
			img, ok := tt.AccessByRole(ui.RoleImage, "hero")
			if !ok {
				t.Fatal("未显示块图")
			}
			point := img.Bounds.Center()
			pixel := tt.Image().RGBAAt(int(point.X), int(point.Y))
			if (want == first && pixel.R <= pixel.G) || (want == second && pixel.G <= pixel.R) {
				t.Fatalf("块图颜色未更新 %v", pixel)
			}
			opened = nil
			tt.ClickAt(point)
			if opened != want {
				t.Fatal("灯箱打开的图片与显示图片不符")
			}
		}
		check(first, 1)
		for i := range maxCachedMarkdownImages {
			v.st.imageInfo(strconv.Itoa(i)+".svg", "", "", false)
		}
		synctest.Wait()
		if _, ok := o.Images.images[o.imageCacheKey("hero.svg")]; ok || len(o.Images.images) > maxCachedMarkdownImages {
			t.Fatal("超过容量后未淘汰最旧的图片")
		}
		check(first, 1)
		o.SetImage("hero.svg", second)
		check(second, 1)
		o.SetImage("hero.svg", nil)
		check(second, 1)
		o.SetImage("hero.svg", first)
		check(first, 1)
		o.ClearImages()
		check(second, 2)
		assertCleanTester(t, tt)
	})
}

func TestSetImageConcurrentInitialization(t *testing.T) {
	o := &Options{}
	bmp := solidTestBitmap(color.RGBA{R: 240, A: 255})
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() { o.SetImage(strconv.Itoa(i), bmp) })
	}
	wg.Wait()
	if count := len(o.Images.images); count != 12 {
		t.Fatalf("并发注入后缓存有 %d 项，期望 12 项", count)
	}
}

func TestMarkdownImageConcurrentCancelAndPanicReleaseSemaphore(t *testing.T) {
	green := color.RGBA{R: 20, G: 200, B: 40, A: 255}
	bmp := solidTestBitmap(green)
	started := make(chan string, markdownImageWorkers+2)
	canceled := make(chan string, markdownImageWorkers+2)
	panicMode := atomic.Bool{}

	o := &Options{
		LoadImage: func(ctx context.Context, url string) (ui.ImageSource, error) {
			if panicMode.Load() {
				panic("boom:" + url)
			}
			if url == "fast.png" {
				return bmp, nil
			}
			started <- url
			<-ctx.Done()
			canceled <- url
			return nil, ctx.Err()
		},
	}

	// 1. 挂载 4 张慢图占满并发槽，再挂载第 5 张等待槽位；卸载 4 张慢图必须取消在途 ctx 并放行第 5 张。
	showSlow := ui.NewSignal(true)
	showFast := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			ui.Show(showSlow.Get, func() {
				View("![s0](slow0.png)\n\n![s1](slow1.png)\n\n![s2](slow2.png)\n\n![s3](slow3.png)", o)
			})
			ui.Show(showFast.Get, func() {
				View("![fast](fast.png)", o)
			})
		})
	}, 260, 200)
	defer tt.Close()
	tt.Frame()
	for range markdownImageWorkers {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("等待 4 张慢图占满并发槽超时")
		}
	}

	showFast.Set(true)
	tt.Frame()
	showSlow.Set(false)
	tt.Frame()
	for range markdownImageWorkers {
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("卸载慢图视图后在途 LoadImage 未收到 ctx.Done()")
		}
	}
	waitImageColor(t, tt, "fast", green, 260)

	// 2. 连续触发超过并发上限次数的 panic 后，信号量槽位不得泄漏或死锁。
	panicMode.Store(true)
	for i := range markdownImageWorkers * 2 {
		url := fmt.Sprintf("panic-%d.png", i)
		e := &imageEntry{state: ImageLoading}
		key := o.imageCacheKey(url)
		o.Images.mu.Lock()
		o.Images.images[key] = e
		o.Images.mu.Unlock()
		o.Images.loadImage(context.Background(), key, url, e, o.LoadImage)
		if e.state != ImageFailed || e.err == nil {
			t.Fatalf("panic 加载应记录为 ImageFailed 且携带错误：state=%v err=%v", e.state, e.err)
		}
	}
	panicMode.Store(false)
	okEntry := &imageEntry{state: ImageLoading}
	okKey := o.imageCacheKey("after-panic.png")
	o.Images.mu.Lock()
	o.Images.images[okKey] = okEntry
	o.Images.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		o.Images.loadImage(context.Background(), okKey, "after-panic.png", okEntry, func(context.Context, string) (ui.ImageSource, error) {
			return bmp, nil
		})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("panic 恢复后信号量槽位泄漏导致后续加载死锁")
	}
	if okEntry.state != ImageReady || okEntry.src != bmp {
		t.Fatalf("panic 恢复后正常加载未就绪：state=%v src=%v", okEntry.state, okEntry.src)
	}
	assertCleanTester(t, tt)
}

func TestMarkdownImageNaturalAspectRatioAndReadingPaneStopsAfterFrame(t *testing.T) {
	// 1. 验证移除手工 style.Dynamic AspectRatio 后，beta.20 原生按原图比例缩放受 MaxWidth 约束的图片。
	wideImg := image.NewRGBA(image.Rect(0, 0, 200, 100))
	draw.Draw(wideImg, wideImg.Bounds(), image.NewUniform(color.RGBA{R: 30, G: 130, B: 230, A: 255}), image.Point{}, draw.Src)
	wideBmp := ui.NewBitmap(wideImg)
	o := &Options{}
	o.SetImage("wide.png", wideBmp)
	tt := ui.NewTester(func() {
		ui.Column().Style().Children(func() {
			View("![wide](wide.png)", o)
		})
	}, 100, 200)
	defer tt.Close()
	tt.Frame()
	tt.Frame()
	info, ok := tt.AccessByRole(ui.RoleImage, "wide")
	if !ok {
		t.Fatal("未找到 200x100 测试图片节点")
	}
	if info.Bounds.W < 99 || info.Bounds.W > 101 || info.Bounds.H < 49 || info.Bounds.H > 51 {
		t.Fatalf("图片应按原图 2:1 比例自适应为 ~100x50，实际=%+v", info.Bounds)
	}
	assertCleanTester(t, tt)

	// 2. 验证未溢出 ReadingPane 首帧后不再保留活跃 AfterFrame/未追踪告警。
	shortTT := ui.NewTester(func() {
		ReadingPane(ReadingPaneSpec{
			Key:      "short-reading",
			Source:   func() string { return "短文档" },
			Progress: 0.5,
			Height:   300,
		})
	}, 320, 320)
	defer shortTT.Close()
	shortTT.Frame()
	shortTT.Frame()
	shortTT.Frame()
	assertCleanTester(t, shortTT)
}
