// startpage_ops.go 实现原生浏览器起始页的快捷应用/书签/搜索引擎 CRUD、背景更新、
// 选图上传解码像素预算校验、Favicon 抓取以及背景/图标位图加载（零互斥锁）。
package panelctrl

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	webstorage "plume/internal/app/desktop/bridge/web/storage"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
)

// ErrServiceClosed 表示底层桌面 Web 服务已关闭或尚未可用。
var ErrServiceClosed = errors.New("web: service closed")

func (c *Controller) startPageStore() *webstorage.BrowserSettingsStore {
	if c == nil {
		return nil
	}
	var svc *deskweb.Service
	if c.deps.EnsureService != nil {
		svc = c.deps.EnsureService()
	} else {
		svc = c.Service()
	}
	if svc != nil {
		return svc.BrowserSettings()
	}
	return nil
}

func (c *Controller) notifySearchEngineChanged() {
	if c != nil && c.deps.OnSearchEngineChanged != nil {
		c.deps.OnSearchEngineChanged()
	}
}

func (c *Controller) lifeCtx() context.Context {
	if c != nil && c.deps.LifeCtx != nil {
		if ctx := c.deps.LifeCtx(); ctx != nil {
			return ctx
		}
	}
	return context.Background()
}

func (c *Controller) spawn(fn func()) {
	if fn == nil {
		return
	}
	if c != nil && c.deps.Spawn != nil {
		c.deps.Spawn(fn)
		return
	}
	go fn()
}

// StartPageSettings 读取归一化后的当前浏览器起始页配置快照。
func (c *Controller) StartPageSettings() browserdata.BrowserSettings {
	if st := c.startPageStore(); st != nil {
		return st.Get().Normalize()
	}
	return browserdata.DefaultBrowserSettings()
}

// SaveStartPageApp 新建或更新起始页快捷应用条目。
func (c *Controller) SaveStartPageApp(item browserdata.StartPageApp) error {
	st := c.startPageStore()
	if st == nil {
		return ErrServiceClosed
	}
	_, _, err := st.SaveStartPageApp(item)
	return err
}

// DeleteStartPageApp 按 ID 删除起始页快捷应用条目。
func (c *Controller) DeleteStartPageApp(id string) error {
	st := c.startPageStore()
	if st == nil {
		return ErrServiceClosed
	}
	_, err := st.DeleteStartPageApp(id)
	return err
}

// ReorderStartPageApps 调整起始页快捷应用的排列顺序。
func (c *Controller) ReorderStartPageApps(fromID, toID string) error {
	st := c.startPageStore()
	if st == nil {
		return ErrServiceClosed
	}
	_, err := st.ReorderStartPageApps(fromID, toID)
	return err
}

// ToggleStartPageFavorite 切换指定页面的书签收藏状态并返回操作后是否已收藏。
func (c *Controller) ToggleStartPageFavorite(title, rawURL string) (bool, error) {
	st := c.startPageStore()
	if st == nil {
		return false, ErrServiceClosed
	}
	added, _, _, err := st.ToggleBookmark(title, rawURL)
	return added, err
}

// SetStartPageSearchEngine 切换默认搜索引擎并通知宿主同步搜索执行器。
func (c *Controller) SetStartPageSearchEngine(id string) error {
	st := c.startPageStore()
	if st == nil {
		return ErrServiceClosed
	}
	_, err := st.SetSearchEngine(id)
	c.notifySearchEngineChanged()
	return err
}

// AddStartPageSearchEngine 新增自定义搜索引擎并设为默认，同时通知宿主同步搜索执行器。
func (c *Controller) AddStartPageSearchEngine(name, tmpl string) error {
	st := c.startPageStore()
	if st == nil {
		return ErrServiceClosed
	}
	_, _, err := st.AddCustomSearchEngine(name, tmpl, true)
	c.notifySearchEngineChanged()
	return err
}

// RemoveStartPageSearchEngine 移除自定义搜索引擎并通知宿主同步搜索执行器。
func (c *Controller) RemoveStartPageSearchEngine(id string) error {
	st := c.startPageStore()
	if st == nil {
		return ErrServiceClosed
	}
	_, err := st.RemoveCustomSearchEngine(id)
	c.notifySearchEngineChanged()
	return err
}

// UpdateStartPageBackground 按传入非空字段增量更新起始页背景设置。
func (c *Controller) UpdateStartPageBackground(mode, preset, customFile string, blur *bool, blurLevel int) error {
	st := c.startPageStore()
	if st == nil {
		return ErrServiceClosed
	}
	_, err := st.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
		if mode != "" {
			b.Mode = mode
		}
		if preset != "" {
			b.Preset = preset
		}
		if customFile != "" {
			b.CustomFile = customFile
		}
		if blur != nil {
			v := *blur
			b.Blur = &v
		}
		if blurLevel > 0 {
			b.BlurLevel = blurLevel
		}
	})
	return err
}

// ResetStartPageBackground 将起始页背景配置恢复为默认值。
func (c *Controller) ResetStartPageBackground() error {
	st := c.startPageStore()
	if st == nil {
		return ErrServiceClosed
	}
	_, err := st.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
		*b = browserdata.DefaultStartPageBackground()
	})
	return err
}

// PickAndSaveStartPageImage 弹出图片选择对话框，在后台校验像素预算（MaxStartPagePixels）后落盘保存。
func (c *Controller) PickAndSaveStartPageImage(kind, title string, onSaved func(string), onErr func(string)) {
	st := c.startPageStore()
	if st == nil {
		return
	}
	c.spawn(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:   title,
			Filters: []mygo.FileFilter{{Name: "Images", Extensions: []string{"png", "jpg", "jpeg", "webp", "gif"}}},
		})
		if err != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		saved, saveErr := savePickedStartPageImage(st, kind, paths[0])
		if saveErr != nil {
			reportStartPageImageErr(onErr, saveErr)
			return
		}
		if onSaved != nil {
			onSaved(saved)
		}
	})
}

func savePickedStartPageImage(st *webstorage.BrowserSettingsStore, kind, path string) (string, error) {
	raw, err := browserdata.ReadStartPageUploadFile(path)
	if err != nil {
		return "", err
	}
	// 因为超大分辨率图片解码会造成内存峰值，所以先经 DecodeConfig 校验像素预算再完整解码。
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > browserdata.MaxStartPagePixels {
		return "", cmp.Or(err, browserdata.ErrStartPageAssetTooLarge)
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	outExt, outBytes, err := browserdata.PrepareStartPageAssetForSave(kind, filepath.Ext(path), raw, decoded)
	if err != nil {
		return "", err
	}
	return st.SaveStartPageAsset(kind, outExt, outBytes)
}

func reportStartPageImageErr(onErr func(string), err error) {
	if onErr == nil || err == nil {
		return
	}
	if errors.Is(err, browserdata.ErrStartPageAssetTooLarge) {
		onErr(locales.BrowserStartImageTooLarge(browserdata.MaxStartPageUploadBytes >> 20))
		return
	}
	onErr(locales.BrowserStartImagePickFailed(err.Error()))
}

// FetchStartPageFavicon 在后台拉取站点 Favicon PNG 并落盘至 icons 资产目录。
func (c *Controller) FetchStartPageFavicon(rawURL string, onDone func(string), onErr func(string)) {
	st := c.startPageStore()
	if st == nil {
		return
	}
	ctx := c.lifeCtx()
	c.spawn(func() {
		pngBytes, err := browserdata.FetchSiteFaviconPNG(ctx, rawURL)
		if err != nil || len(pngBytes) == 0 {
			if onErr != nil {
				onErr("fetch failed")
			}
			return
		}
		saved, sErr := st.SaveStartPageAsset("icons", "png", pngBytes)
		if sErr != nil || saved == "" {
			if onErr != nil {
				onErr("save failed")
			}
			return
		}
		if onDone != nil {
			onDone(saved)
		}
	})
}

// ResolveStartPageBgBitmap 根据背景模式解析自定义图片或烘焙默认丝绸壁纸位图。
func (c *Controller) ResolveStartPageBgBitmap(mode, preset, file string, blur bool, blurLevel int, dark bool) *ui.Bitmap {
	if mode == browserdata.StartPageBgModeNone {
		return nil
	}
	var img image.Image
	if mode == browserdata.StartPageBgModeCustom && file != "" {
		if st := c.startPageStore(); st != nil {
			if raw, err := st.ReadStartPageAsset("bg", file); err == nil && len(raw) > 0 {
				if decoded, _, dErr := image.Decode(bytes.NewReader(raw)); dErr == nil && decoded != nil {
					img = browserdata.BakeStartPageCustomBackground(decoded, blur, blurLevel)
				}
			}
		}
	}
	if img == nil {
		img = browserdata.BakeStartPageSilkWallpaper(preset, dark, blur, blurLevel, 760, 480)
	}
	return ui.NewBitmap(img)
}

// PresetStartPageBitmap 生成指定预设主题壁纸的缩略预览位图。
func (c *Controller) PresetStartPageBitmap(preset string, dark bool) *ui.Bitmap {
	return ui.NewBitmap(browserdata.BakeStartPageSilkWallpaper(preset, dark, false, browserdata.StartPageBlurLevelMedium, 180, 112))
}

// LoadStartPageIconBitmap 读取并解码起始页快捷应用图标 PNG 位图。
func (c *Controller) LoadStartPageIconBitmap(fileName string) *ui.Bitmap {
	st := c.startPageStore()
	if st == nil {
		return nil
	}
	raw, err := st.ReadStartPageAsset("icons", fileName)
	if err != nil || len(raw) == 0 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || img == nil {
		return nil
	}
	return ui.NewBitmap(img)
}
