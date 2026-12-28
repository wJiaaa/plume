// startpage_store.go 封装起始页与地址栏星标对 browserdata.BrowserSettings 单轨事实源的读写：
// 全部 6 项写操作（删/重排/背景/重置/切引擎/删引擎）均显式回传 error 并触发错误 Toast（严禁吞错）。
package browser

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type startPageEngineItem struct {
	ID     string
	Name   string
	Custom bool
}

func (c *startPageController) settings() browserdata.BrowserSettings {
	if c == nil {
		return browserdata.DefaultBrowserSettings()
	}
	if c.host != nil && c.host.Settings != nil {
		return c.host.Settings().Normalize()
	}
	return c.mem.Normalize()
}

func (c *startPageController) saveApp(item browserdata.StartPageApp) error {
	if c.host != nil && c.host.SaveApp != nil {
		return c.host.SaveApp(item)
	}
	_, err := c.mem.SaveStartPageApp(item)
	return err
}

func (c *startPageController) deleteApp(id string) error {
	if c.host != nil && c.host.DeleteApp != nil {
		if err := c.host.DeleteApp(id); err != nil {
			c.reportSaveError(err)
			return err
		}
		return nil
	}
	c.mem.DeleteStartPageApp(id)
	return nil
}

func (c *startPageController) reorderApps(fromID, toID string) error {
	if c.host != nil && c.host.ReorderApps != nil {
		if err := c.host.ReorderApps(fromID, toID); err != nil {
			c.reportSaveError(err)
			return err
		}
		return nil
	}
	c.mem.ReorderStartPageApps(fromID, toID)
	return nil
}

func (c *startPageController) toggleFavorite(title, rawURL string) (bool, error) {
	if c.host != nil && c.host.ToggleFavorite != nil {
		added, err := c.host.ToggleFavorite(title, rawURL)
		if err != nil {
			c.reportSaveError(err)
			return false, err
		}
		return added, nil
	}
	added, _, err := c.mem.ToggleBookmark(title, rawURL)
	if err != nil {
		c.reportSaveError(err)
		return false, err
	}
	return added, nil
}

func (c *startPageController) updateBackground(mode, preset, customFile string, blur *bool, blurLevel int) error {
	if c.host != nil && c.host.UpdateBackground != nil {
		if err := c.host.UpdateBackground(mode, preset, customFile, blur, blurLevel); err != nil {
			c.reportSaveError(err)
			return err
		}
		return nil
	}
	if mode != "" {
		c.mem.StartPage.Background.Mode = mode
	}
	if preset != "" {
		c.mem.StartPage.Background.Preset = preset
	}
	if customFile != "" {
		c.mem.StartPage.Background.CustomFile = customFile
	}
	if blur != nil {
		v := *blur
		c.mem.StartPage.Background.Blur = &v
	}
	if blurLevel > 0 {
		c.mem.StartPage.Background.BlurLevel = blurLevel
	}
	c.mem.StartPage.Background = c.mem.StartPage.Background.Normalize()
	return nil
}

func (c *startPageController) resetBackground() error {
	if c.host != nil && c.host.ResetBackground != nil {
		if err := c.host.ResetBackground(); err != nil {
			c.reportSaveError(err)
			return err
		}
		return nil
	}
	c.mem.StartPage.Background = browserdata.DefaultStartPageBackground()
	return nil
}

func (c *startPageController) setSearchEngine(id string) error {
	if c.host != nil && c.host.SetSearchEngine != nil {
		if err := c.host.SetSearchEngine(id); err != nil {
			c.reportSaveError(err)
			return err
		}
		return nil
	}
	c.mem.SearchEngine = id
	c.mem = c.mem.Normalize()
	return nil
}

func (c *startPageController) addSearchEngine(name, tmpl string) error {
	if c.host != nil && c.host.AddSearchEngine != nil {
		return c.host.AddSearchEngine(name, tmpl)
	}
	_, err := c.mem.AddCustomSearchEngine(name, tmpl, true)
	return err
}

func (c *startPageController) removeSearchEngine(id string) error {
	if c.host != nil && c.host.RemoveSearchEngine != nil {
		if err := c.host.RemoveSearchEngine(id); err != nil {
			c.reportSaveError(err)
			return err
		}
		return nil
	}
	c.mem.RemoveCustomSearchEngine(id)
	return nil
}

func (c *startPageController) startPageSearchEngines(m locales.Messages) []startPageEngineItem {
	st := c.settings()
	all := st.AllSearchEngines()
	items := make([]startPageEngineItem, 0, len(all))
	for _, eng := range all {
		name := eng.Name
		switch eng.ID {
		case "bing":
			name = m.BrowserStartEngineBing()
		case "google":
			name = m.BrowserStartEngineGoogle()
		}
		items = append(items, startPageEngineItem{
			ID:     eng.ID,
			Name:   name,
			Custom: !browserdata.IsBuiltinSearchEngine(eng.ID),
		})
	}
	return items
}

func (c *startPageController) currentSearchEngine(m locales.Messages) startPageEngineItem {
	st := c.settings()
	for _, it := range c.startPageSearchEngines(m) {
		if it.ID == st.SearchEngine {
			return it
		}
	}
	return startPageEngineItem{ID: browserdata.DefaultSearchEngineID, Name: m.BrowserStartEngineBing()}
}

func renderStartPageEngineGlyph(r ui.Reader[theme.Palette], engineID string, size float32) {
	switch engineID {
	case "bing":
		display.ThemedImage(display.ThemedImageSpec{Light: icons.GlyphBing.Light, Dark: icons.GlyphBing.Dark, Size: size + 2.5})
	case "google":
		display.ThemedImage(display.ThemedImageSpec{Light: icons.GlyphGoogle.Light, Dark: icons.GlyphGoogle.Dark, Size: size})
	default:
		iconSize := max(float32(11), size*0.58)
		ui.Box().Style(
			s.Width(size), s.Height(size), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RPill), s.Background(cur.Accent.Alpha(0.16)))
			}),
		).Children(func() {
			ui.Icon(icons.Search).Style(
				s.Width(iconSize), s.Height(iconSize), s.NoShrink(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
			)
		})
	}
}
