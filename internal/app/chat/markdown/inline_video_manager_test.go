// inline_video_manager_test.go 验证窗格级单活跃内联视频托管器的互斥切换、断点记忆、跨窗格隔离与滚出释放。
package markdown

import (
	"image"
	"image/color"
	"io"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type stubInlineVideoDecoder struct {
	frames int
	idx    int
	step   time.Duration
	img    *image.RGBA
}

func newStubInlineVideoDecoder(frames int, step time.Duration) *stubInlineVideoDecoder {
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	for y := range 6 {
		for x := range 8 {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: 80, B: 140, A: 255})
		}
	}
	return &stubInlineVideoDecoder{frames: frames, step: step, img: img}
}

func (d *stubInlineVideoDecoder) Duration() time.Duration {
	return time.Duration(d.frames) * d.step
}

func (d *stubInlineVideoDecoder) Next() (ui.VideoFrame, error) {
	if d.idx >= d.frames {
		return ui.VideoFrame{}, io.EOF
	}
	d.idx++
	return ui.VideoFrame{Image: d.img, Duration: d.step}, nil
}

func (d *stubInlineVideoDecoder) Rewind() error {
	d.idx = 0
	return nil
}

func (d *stubInlineVideoDecoder) Seek(target time.Duration) (time.Duration, error) {
	i := min(d.frames-1, max(0, int(target/d.step)))
	d.idx = i
	return time.Duration(i) * d.step, nil
}

func TestInlineVideoManagerSingleActiveAndResume(t *testing.T) {
	opened := map[string]*ui.VideoPlayer{}
	mgr := &InlineVideoManager{
		openFn: func(path string) (*ui.VideoPlayer, error) {
			vp, err := ui.NewVideoPlayer(newStubInlineVideoDecoder(50, 200*time.Millisecond))
			if err != nil {
				return nil, err
			}
			opened[path] = vp
			return vp, nil
		},
	}

	// 1. 激活视频 A，随后切换到视频 B：A 应暂停释放并记录断点。
	if _, err := mgr.Activate("primary", "k-a", "/work/a.mp4"); err != nil {
		t.Fatalf("Activate A: %v", err)
	}
	mgr.RecordPosition("k-a", 4*time.Second)
	k1, vpA := mgr.PeekActive("primary")
	if k1 != "k-a" || vpA == nil {
		t.Fatalf("期望主窗格活跃项为 k-a，got key=%q vp=%v", k1, vpA)
	}

	if _, err := mgr.Activate("primary", "k-b", "/work/b.mp4"); err != nil {
		t.Fatalf("Activate B: %v", err)
	}
	if vpA.Playing() {
		t.Fatalf("切换至 B 后原视频 A 必须已暂停释放")
	}
	k2, vpB := mgr.PeekActive("primary")
	if k2 != "k-b" || vpB == nil {
		t.Fatalf("期望主窗格活跃项切为 k-b，got key=%q", k2)
	}

	// 2. 分屏另一窗格独立激活不互相覆盖。
	if _, err := mgr.Activate("secondary", "k-c", "/work/c.mp4"); err != nil {
		t.Fatalf("Activate C on secondary: %v", err)
	}
	if kSec, _ := mgr.PeekActive("secondary"); kSec != "k-c" {
		t.Fatalf("副窗格应独立激活 k-c，got=%q", kSec)
	}
	if kPri, _ := mgr.PeekActive("primary"); kPri != "k-b" {
		t.Fatalf("副窗格激活不应影响主窗格 k-b，got=%q", kPri)
	}

	// 3. 虚拟列表滚出释放：带断点停放；重新激活 A 应取回上次记录的 4s 断点。
	mgr.Deactivate("primary", "k-b", 6*time.Second)
	if kAfter, vpAfter := mgr.PeekActive("primary"); kAfter != "" || vpAfter != nil {
		t.Fatalf("Deactivate 后主窗格应置空，got key=%q vp=%v", kAfter, vpAfter)
	}
	if got := mgr.ResumePosition("k-b"); got != 6*time.Second {
		t.Fatalf("Deactivate 后应保留 6s 断点，got=%v", got)
	}
	resumeA, err := mgr.Activate("primary", "k-a", "/work/a.mp4")
	if err != nil {
		t.Fatalf("Re-activate A: %v", err)
	}
	if resumeA != 4*time.Second {
		t.Fatalf("重新激活 A 应返回先前的 4s 断点，got=%v", resumeA)
	}

	mgr.DeactivatePane("primary")
	mgr.DeactivatePane("secondary")
}
