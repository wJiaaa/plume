// entry.go 定义 media 原子业务包的控制器视图壳与对外公开入口。
package media

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
)

type view struct {
	*state.App
}

// FinishMediaBitmapLoad 将后台解码完成的媒体位图写回缓存并刷新界面。
func FinishMediaBitmapLoad(a *state.App, key string, bmp *ui.Bitmap, err error) {
	(&view{App: a}).finishMediaBitmapLoad(key, bmp, err)
}

func ForgetSessionScratchAsync(a *state.App, ids ...string) {
	(&view{App: a}).forgetSessionScratchAsync(ids...)
}

func GarbageCollectMediaAsync(a *state.App) {
	(&view{App: a}).garbageCollectMediaAsync()
}

func LoadFileAttachment(a *state.App, path string) (state.PendingAttachment, error) {
	return (&view{App: a}).loadFileAttachment(path)
}

func MediaBitmapState(a *state.App, relOrAbs string) (bmp *ui.Bitmap, loading bool) {
	return (&view{App: a}).mediaBitmapState(relOrAbs)
}

func MediaDir(a *state.App) string {
	return (&view{App: a}).mediaDir()
}

func MediaThumbBitmapState(a *state.App, relPath string, maxSide int) (bmp *ui.Bitmap, loading bool) {
	return (&view{App: a}).mediaThumbBitmapState(relPath, maxSide)
}

// OpenMarkdownImageLightbox 打开目标会话与窗格中点击的回复本地图片灯箱，收集同消息多图支持左右翻阅。
func OpenMarkdownImageLightbox(a *state.App, sessionID, paneID, cwd string, msgID int, clickedDest, clickedAlt string) {
	(&view{App: a}).openMarkdownImageLightbox(sessionID, paneID, cwd, msgID, clickedDest, clickedAlt)
}

func PruneOrphanScratchAsync(a *state.App) {
	(&view{App: a}).pruneOrphanScratchAsync()
}

func SaveImageAttachment(a *state.App, name string, raw []byte, mediaType string) (state.PendingAttachment, error) {
	return (&view{App: a}).saveImageAttachment(name, raw, mediaType)
}

// CopyMediaImageToClipboard 读取 session-media 中的图片并写入系统剪贴板。
func CopyMediaImageToClipboard(a *state.App, svc ui.Services, relPath string) error {
	return (&view{App: a}).copyMediaImageToClipboard(svc, relPath)
}
