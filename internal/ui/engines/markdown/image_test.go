package markdown

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const tinySVG = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16"/></svg>`

func TestFileImagesRejectsTraversalAndAbsolutePaths(t *testing.T) {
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

	load := FileImages(base)
	if src, err := load("ok.svg"); err != nil || src == nil {
		t.Fatalf("目录内合法 SVG 应加载成功：src=%v err=%v", src, err)
	}
	for _, bad := range []string{outsideFile, "../" + filepath.Base(outside) + "/secret.svg", "escape.svg"} {
		if _, err := load(bad); !errors.Is(err, os.ErrPermission) {
			t.Errorf("FileImages(%q) err = %v, want os.ErrPermission", bad, err)
		}
	}
}

func TestPendingImageDoesNotTriggerLoadImage(t *testing.T) {
	var calls atomic.Int32
	called := make(chan struct{}, 4)
	opts := &Options{
		LoadImage: func(url string) (ui.ImageSource, error) {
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

func TestFileImagesDirCreatedLaterAndRevealClockRollback(t *testing.T) {
	laterDir := filepath.Join(t.TempDir(), "created-later")
	load := FileImages(laterDir)
	if err := os.MkdirAll(laterDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(laterDir, "ok.svg"), []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	if src, err := load("ok.svg"); err != nil || src == nil {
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
	if src, err := loader(extFile); err != nil || src == nil {
		t.Fatalf("LocalFileImages 应允许通过校验的本机绝对路径：src=%v err=%v", src, err)
	}
	if src, err := loader("sym.svg"); err != nil || src == nil {
		t.Fatalf("LocalFileImages 应允许通过校验的本机软链：src=%v err=%v", src, err)
	}
	if _, err := loader(denyPath); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("未通过 validate 的路径应返回 ErrPermission，got=%v", err)
	}

	// 验证远程图片策略：默认关闭（回复态保持链接胶囊、不触发 LoadImage），开启后 HTTPS 触发 LoadImage。
	var remoteCalls atomic.Int32
	called := make(chan struct{}, 2)
	opts := &Options{
		LoadImage: func(raw string) (ui.ImageSource, error) {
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
		LoadImage: func(url string) (ui.ImageSource, error) {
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
	opts := &Options{LoadImage: func(string) (ui.ImageSource, error) {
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
		LoadImage: func(string) (ui.ImageSource, error) {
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
	o := &Options{LoadImage: func(string) (ui.ImageSource, error) {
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
		LoadImage: func(rawURL string) (ui.ImageSource, error) {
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
