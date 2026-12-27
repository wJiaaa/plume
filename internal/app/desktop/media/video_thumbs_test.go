// video_thumbs_test.go 验证本地视频首帧抽帧缓存的异步回写、失败记忆与 LRU 命中。
package media

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
)

func makeTestNV12(w, h int) *ui.YUVImage {
	yPlane := make([]byte, w*h)
	uvPlane := make([]byte, ((w+1)/2)*((h+1)/2)*2)
	for i := range yPlane {
		yPlane[i] = 128
	}
	for i := range uvPlane {
		uvPlane[i] = 128
	}
	return &ui.YUVImage{
		Format:  ui.NV12,
		Width:   w,
		Height:  h,
		Planes:  [3][]byte{yPlane, uvPlane},
		Strides: [3]int{w, ((w + 1) / 2) * 2},
		Matrix:  ui.BT709,
	}
}

func TestVideoThumbStateSyncAndAsyncCache(t *testing.T) {
	orig := videoThumbDecodeFn
	t.Cleanup(func() { videoThumbDecodeFn = orig })

	calls := 0
	videoThumbDecodeFn = func(path string, maxSide int) decodedVideoThumb {
		calls++
		if path == "/bad/clip.mkv" {
			return decodedVideoThumb{err: errors.New("unsupported")}
		}
		return decodedVideoThumb{
			yuv: makeTestNV12(16, 10),
			w:   1280,
			h:   720,
			dur: 18 * time.Second,
		}
	}

	a := &state.App{}
	meta, loading := VideoThumbState(a, "/work/demo.mp4", MediaThumbCardMax)
	if loading || meta.Failed || meta.Bitmap == nil || meta.Width != 1280 || meta.Height != 720 || meta.Duration != 18*time.Second {
		t.Fatalf("同步抽帧结果异常：meta=%+v loading=%v", meta, loading)
	}
	// 再次查询应命中缓存，不重复调用解码器。
	meta2, loading2 := VideoThumbState(a, "/work/demo.mp4", MediaThumbCardMax)
	if loading2 || meta2.Bitmap == nil || calls != 1 {
		t.Fatalf("二次查询应命中缓存：calls=%d loading=%v", calls, loading2)
	}

	// 失败项记入 Failed，不再重复派发。
	bad, loadingBad := VideoThumbState(a, "/bad/clip.mkv", MediaThumbCardMax)
	if loadingBad || !bad.Failed || calls != 2 {
		t.Fatalf("失败项应标记 Failed：meta=%+v calls=%d", bad, calls)
	}
	bad2, _ := VideoThumbState(a, "/bad/clip.mkv", MediaThumbCardMax)
	if !bad2.Failed || calls != 2 {
		t.Fatalf("重复查询失败项不应再次解码：calls=%d", calls)
	}

	// 异步调度模式：派发到后台解码池后由 Dispatch 回到主线程提交。
	var mu sync.Mutex
	var queued []func()
	done := make(chan struct{}, 1)
	aAsync := &state.App{RT: state.NewRuntime(state.RuntimeOptions{
		Dispatch: func(fn func()) {
			mu.Lock()
			queued = append(queued, fn)
			mu.Unlock()
			select {
			case done <- struct{}{}:
			default:
			}
		},
	})}
	t.Cleanup(func() { aAsync.RT.Close(time.Second, nil, nil) })
	metaAsync, loadingAsync := VideoThumbState(aAsync, "/work/async.mp4", VideoThumbInlineMax)
	if !loadingAsync || !metaAsync.Loading {
		t.Fatalf("异步首次查询应返回 loading=true，got meta=%+v loading=%v", metaAsync, loadingAsync)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("等待异步抽帧回调超时")
	}
	mu.Lock()
	fns := append([]func(){}, queued...)
	mu.Unlock()
	for _, fn := range fns {
		fn()
	}
	ready, stillLoading := VideoThumbState(aAsync, "/work/async.mp4", VideoThumbInlineMax)
	if stillLoading || ready.Bitmap == nil || ready.Duration != 18*time.Second {
		t.Fatalf("异步回写后应命中封面位图：meta=%+v loading=%v", ready, stillLoading)
	}
}
