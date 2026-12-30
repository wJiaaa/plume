// attachments_async.go 提供面向 UI 剪贴板粘贴与拖选大图的非阻塞异步接入能力：先插轻量占位附件，后台完成安全校验、无损优化落盘与内存缩略图预热后再回填。
package media

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// AsyncImageResult 封装后台异步优化落盘后的图片附件结果与预热位图，经主线程 Dispatch 写回目标草稿。
type AsyncImageResult struct {
	AttachmentID string
	Name         string
	MediaType    string
	MediaPath    string
	SourcePath   string
	Prewarmed    map[string]*ui.Bitmap
	Err          error
}

// PreparePendingImagePlaceholder 立即生成一个加载态图片占位附件，0ms 不阻塞 UI 主线程。
func PreparePendingImagePlaceholder(a *state.App, name, sourcePath string) pane.PendingAttachment {
	a.Composer.NextAttachmentID++
	if strings.TrimSpace(name) == "" {
		if sourcePath != "" {
			name = filepath.Base(sourcePath)
		} else {
			name = locales.AttachClipboardName() + ".png"
		}
	}
	return pane.PendingAttachment{
		Id:         fmt.Sprintf("att-%d", a.Composer.NextAttachmentID),
		Name:       name,
		Kind:       kit.AttachmentKindImage,
		IsImage:    true,
		SourcePath: sourcePath,
		Loading:    true,
	}
}

// StartAsyncImageBytes 在受限后台池中完成粘贴图片字节的安全尺寸校验、无损优化落盘与两档缩略图内存预热，完成后通过 onDone 回到主线程。
func StartAsyncImageBytes(a *state.App, attID, name string, raw []byte, mediaType string, onDone func(AsyncImageResult)) {
	dir := llm.MediaRoot(a.DataDir)
	rawCopy := append([]byte(nil), raw...)
	update := a.RT.Dispatch
	runMediaDecodeJob(a.RT, func() {
		res := processAsyncImageBytes(dir, attID, name, "", false, rawCopy, mediaType)
		update(func() {
			applyPrewarmedBitmaps(a, res.Prewarmed)
			if onDone != nil {
				onDone(res)
			}
		})
	})
}

// StartAsyncImageFile 在受限后台池中读取本地图片文件并执行安全尺寸校验、无损优化落盘与缩略图内存预热。
func StartAsyncImageFile(a *state.App, attID, cleanPath string, onDone func(AsyncImageResult)) {
	dir := llm.MediaRoot(a.DataDir)
	name := filepath.Base(cleanPath)
	update := a.RT.Dispatch
	runMediaDecodeJob(a.RT, func() {
		linfo, lerr := os.Lstat(cleanPath)
		if lerr != nil {
			update(func() {
				if onDone != nil {
					onDone(AsyncImageResult{AttachmentID: attID, Err: lerr})
				}
			})
			return
		}
		isSymlink := linfo.Mode()&os.ModeSymlink != 0
		info, err := os.Stat(cleanPath)
		if err != nil {
			update(func() {
				if onDone != nil {
					onDone(AsyncImageResult{AttachmentID: attID, Err: err})
				}
			})
			return
		}
		if info.Size() > llm.WireImageMaxSourceBytes {
			update(func() {
				if onDone != nil {
					onDone(AsyncImageResult{AttachmentID: attID, Err: os.ErrInvalid})
				}
			})
			return
		}
		raw, err := os.ReadFile(cleanPath)
		if err != nil {
			update(func() {
				if onDone != nil {
					onDone(AsyncImageResult{AttachmentID: attID, Err: err})
				}
			})
			return
		}
		res := processAsyncImageBytes(dir, attID, name, cleanPath, isSymlink, raw, "")
		update(func() {
			applyPrewarmedBitmaps(a, res.Prewarmed)
			if onDone != nil {
				onDone(res)
			}
		})
	})
}

func processAsyncImageBytes(mediaDir, attID, name, srcPath string, isSymlink bool, raw []byte, mediaType string) AsyncImageResult {
	res := AsyncImageResult{AttachmentID: attID, Name: name, SourcePath: srcPath}
	if len(raw) == 0 {
		res.Err = fmt.Errorf("%s", locales.AttachImageEmpty())
		return res
	}
	if len(raw) > llm.WireImageMaxSourceBytes {
		res.Err = fmt.Errorf("%s", locales.AttachImageTooLarge())
		return res
	}
	if !llm.IsImageDimensionsSafe(raw) {
		res.Err = fmt.Errorf("%s", locales.AttachImageTooLarge())
		return res
	}
	if mediaType == "" {
		mediaType = detectImageMediaType(raw, name)
	}
	if extForImageMediaType(mediaType) == "" {
		res.Err = fmt.Errorf("%s", locales.AttachImageUnsupported(mediaType))
		return res
	}
	var (
		filename string
		optMT    string
		optRaw   []byte
	)
	if existingID, ok := existingManagedMediaBlobID(mediaDir, srcPath, isSymlink); ok {
		filename = existingID
		optMT = mediaType
		optRaw = raw
	} else {
		var err error
		filename, optMT, _, err = llm.SaveMediaAsset(mediaDir, name, raw, mediaType)
		if err != nil {
			res.Err = err
			return res
		}
		if blobPath, _, rerr := llm.ResolveMediaBlobPath(mediaDir, filename); rerr == nil {
			optRaw, _ = os.ReadFile(blobPath)
		}
		if len(optRaw) == 0 {
			optRaw = raw
		}
	}
	res.MediaType = optMT
	res.MediaPath = filename
	if strings.TrimSpace(res.Name) == "" {
		res.Name = locales.AttachClipboardName() + extForImageMediaType(optMT)
	}
	res.Prewarmed = buildThumbBitmapsInMemory(mediaDir, filename, optRaw, optMT)
	return res
}

func applyPrewarmedBitmaps(a *state.App, prewarmed map[string]*ui.Bitmap) {
	if a == nil || len(prewarmed) == 0 {
		return
	}
	a.Composer.MediaBitmaps.Init()
	for k, bmp := range prewarmed {
		if bmp != nil {
			a.Composer.MediaBitmaps.PutWithBudget(k, bmp, maxMediaBitmapEntries, maxMediaBitmapBytes)
		}
	}
	a.Composer.MediaBitmaps.Bump()
}

// AsyncImageThresholdBytes 区分轻量小图与高清大图：<=256 KiB 在主线程快速无损落盘（<1ms 且缩略图仍走后台池，无加载态闪烁）；
// 超过该阈值的高清截图/相机原图走非阻塞异步管线，0ms 插入加载占位芯片，避免阻塞 UI 渲染线程。
const AsyncImageThresholdBytes = 256 * 1024

// IsLikelyRasterImageFile 在零读盘前提下通过扩展名判断是否为栅格图片。
func IsLikelyRasterImageFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	default:
		return false
	}
}

// ShouldAttachImageFileAsync 在零全量读盘前提下仅通过扩展名与文件体积决定是否启用异步大图接入管线。
func ShouldAttachImageFileAsync(path string) bool {
	if !IsLikelyRasterImageFile(path) {
		return false
	}
	info, err := os.Stat(filepath.Clean(path))
	return err == nil && !info.IsDir() && info.Size() > AsyncImageThresholdBytes
}
