// video_block_test.go 验证 Markdown 引擎对 ![alt](video.mp4) 与独立行视频链接的识别、流式占位与回退链接行为。
package markdown

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMarkdownVideoBlockAndStandaloneLinkRouting(t *testing.T) {
	var seen []VideoBlockInfo
	opts := &Options{
		RenderVideo: func(info VideoBlockInfo) bool {
			seen = append(seen, info)
			ui.Text("VIDEO:" + info.URL)
			return true
		},
	}

	// 1. ![alt](video.mp4) 命中 RenderVideo，FromLink=false。
	tt1 := ui.NewTester(func() {
		View("![录屏演示](demo.mp4)", opts).Key("v1")
	}, 600, 200)
	defer tt1.Close()
	tt1.Frame()
	if len(seen) != 1 || seen[0].URL != "demo.mp4" || seen[0].Alt != "录屏演示" || seen[0].FromLink {
		t.Fatalf("![alt](demo.mp4) 应命中 RenderVideo(FromLink=false)，got=%+v", seen)
	}
	if !tt1.HasText("VIDEO:demo.mp4") {
		t.Fatalf("未渲染自定义视频节点，texts=%v", tt1.Texts())
	}

	// 2. 独立行 [标题](clip.mov) 命中 RenderVideo，FromLink=true。
	seen = nil
	tt2 := ui.NewTester(func() {
		View("[对比录像](clip.mov)", opts).Key("v2")
	}, 600, 200)
	defer tt2.Close()
	tt2.Frame()
	if len(seen) != 1 || seen[0].URL != "clip.mov" || seen[0].Alt != "对比录像" || !seen[0].FromLink {
		t.Fatalf("独立行视频链接应命中 RenderVideo(FromLink=true)，got=%+v", seen)
	}

	// 3. 句中行内视频链接保持普通文字链接，不触发 RenderVideo。
	seen = nil
	tt3 := ui.NewTester(func() {
		View("这里提到的 [对比录像](clip.mov) 请在侧栏看。", opts).Key("v3")
	}, 600, 200)
	defer tt3.Close()
	tt3.Frame()
	if len(seen) != 0 {
		t.Fatalf("句中行内视频链接不应触发块级 RenderVideo，got=%+v", seen)
	}

	// 4. RenderVideo 返回 false 时应回退为普通可点击链接。
	var clickedURL string
	optsFallback := &Options{
		RenderVideo: func(VideoBlockInfo) bool { return false },
		OnLink:      func(u string) { clickedURL = u },
	}
	tt4 := ui.NewTester(func() {
		View("[无法解码](bad.mkv)", optsFallback).Key("v4")
	}, 600, 200)
	defer tt4.Close()
	tt4.Frame()
	if err := tt4.Click("无法解码"); err != nil {
		t.Fatalf("回退链接未渲染或不可点击：%v，texts=%v", err, tt4.Texts())
	}
	tt4.Frame()
	if clickedURL != "bad.mkv" {
		t.Fatalf("点击回退链接应回调 OnLink(bad.mkv)，got=%q", clickedURL)
	}

	// 5. 流式未闭合媒体语法仅占位，不提前触发 RenderVideo。
	seen = nil
	src := ui.NewSignal("![流式中](stream.mp4")
	done := ui.NewSignal(false)
	tt5 := ui.NewTester(func() {
		Stream(src, done, opts).Key("v5")
	}, 600, 200)
	defer tt5.Close()
	tt5.Frame()
	if len(seen) != 0 {
		t.Fatalf("流式未闭合时不应触发 RenderVideo，got=%+v", seen)
	}
}
