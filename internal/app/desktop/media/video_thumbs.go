// video_thumbs.go 通过 mygo/ui/video.Reader 在受限并发后台池异步抽取本地视频首帧与时长尺寸，主线程仅做 O(1) 缓存查询。
package media

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)

const (
	maxVideoThumbEntries = 96
	// VideoThumbInlineMax 为 Markdown 正文内联裸视频提供 Retina 清晰度首帧封面（最长边 960px）。
	VideoThumbInlineMax = 960
)

type decodedVideoThumb struct {
	yuv *ui.YUVImage
	w   int
	h   int
	dur time.Duration
	err error
}

// videoThumbDecodeFn 允许单测在不依赖真实编码器文件的场景下注入抽帧实现。
var videoThumbDecodeFn = decodeVideoThumbFrame

func decodeVideoThumbFrame(absPath string, maxSide int) decodedVideoThumb {
	info, err := os.Stat(absPath)
	if err != nil {
		return decodedVideoThumb{err: err}
	}
	if !info.Mode().IsRegular() {
		return decodedVideoThumb{err: os.ErrInvalid}
	}
	r, err := video.NewReader(absPath, video.ReaderOptions{
		MaxWidth:  maxSide,
		MaxHeight: maxSide,
	})
	if err != nil {
		return decodedVideoThumb{err: err}
	}
	defer func() {
		_ = r.Close() // 只读解码器关闭失败不影响已取出的像素平面
	}()

	w, h := r.Size()
	dur := r.Duration()
	sampleAt := time.Duration(0)
	if dur > 2*time.Second {
		sampleAt = 500 * time.Millisecond
	} else if dur > 400*time.Millisecond {
		sampleAt = dur / 4
	}

	yuv, _, err := r.Frame(sampleAt)
	if (err != nil || yuv == nil) && sampleAt > 0 {
		yuv, _, err = r.Frame(0)
	}
	if err != nil || yuv == nil {
		if err == nil {
			err = os.ErrInvalid
		}
		return decodedVideoThumb{err: err}
	}
	return decodedVideoThumb{
		yuv: yuv,
		w:   max(w, yuv.Width),
		h:   max(h, yuv.Height),
		dur: max(time.Duration(0), dur),
	}
}

func videoThumbCacheKey(absPath string, maxSide int) string {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if clean == "" || clean == "." {
		return ""
	}
	if maxSide <= 0 {
		maxSide = MediaThumbCardMax
	}
	return fmt.Sprintf("vthumb:%d:%s", maxSide, clean)
}

func commitVideoThumbResult(a *state.App, key string, res decodedVideoThumb) {
	if a == nil || key == "" {
		return
	}
	if res.err != nil || res.yuv == nil || res.yuv.Width <= 0 || res.yuv.Height <= 0 {
		a.Composer.VideoThumbs.MarkFailed(key)
		a.Composer.VideoThumbs.Bump()
		return
	}
	// MyGo 要求 Bitmap.UpdateYUV 必须在 UI 主线程调用，后台只传输纯内存 YUVImage 平面。
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	bmp.UpdateYUV(res.yuv)
	a.Composer.VideoThumbs.Put(key, pane.VideoThumbMeta{
		Bitmap:   bmp,
		Width:    res.w,
		Height:   res.h,
		Duration: res.dur,
	}, maxVideoThumbEntries)
	a.Composer.VideoThumbs.Bump()
}

// VideoThumbState 查询本地视频的封面缩略图与自然宽高/时长；未命中时在后台受限解码池抽帧并回主线程刷新。
func VideoThumbState(a *state.App, absPath string, maxSide int) (pane.VideoThumbMeta, bool) {
	if a == nil {
		return pane.VideoThumbMeta{}, false
	}
	clean := filepath.Clean(strings.TrimSpace(absPath))
	key := videoThumbCacheKey(clean, maxSide)
	if key == "" {
		return pane.VideoThumbMeta{}, false
	}
	if meta, ok := a.Composer.VideoThumbs.Get(key); ok {
		return meta, false
	}
	if a.Composer.VideoThumbs.Failed[key] {
		return pane.VideoThumbMeta{Failed: true}, false
	}
	a.Composer.VideoThumbs.Init()
	if a.Composer.VideoThumbs.Loading[key] {
		return pane.VideoThumbMeta{Loading: true}, true
	}

	var dispatch func(func())
	if a.RT != nil {
		dispatch = a.RT.DispatchFn()
	}
	if dispatch == nil {
		res := videoThumbDecodeFn(clean, maxSide)
		commitVideoThumbResult(a, key, res)
		if meta, ok := a.Composer.VideoThumbs.Get(key); ok {
			return meta, false
		}
		return pane.VideoThumbMeta{Failed: true}, false
	}

	a.Composer.VideoThumbs.Loading[key] = true
	runMediaDecodeJob(a.RT, func() {
		res := videoThumbDecodeFn(clean, maxSide)
		dispatch(func() {
			commitVideoThumbResult(a, key, res)
		})
	})
	return pane.VideoThumbMeta{Loading: true}, true
}
