// backdrop_layer.go 负责主窗口外圈磨砂层与对话/欢迎页背景图的异步解码、离屏滤镜烘焙缓存与绘制入口。
package skinstudio

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/skinstudio/background"
	"plume/internal/ui/engines/backdrop"
	"plume/internal/ui/tokens/theme"
)

type backdropRuntime struct {
	mu      sync.Mutex
	gen     uint64
	cache   *backdrop.Cache
	loading map[string]bool
	failed  map[string]bool
}

var (
	backdropRuntimesMu sync.Mutex
	backdropRuntimes   = map[*state.App]*backdropRuntime{}
)

func backdropRuntimeFor(a *state.App) *backdropRuntime {
	backdropRuntimesMu.Lock()
	defer backdropRuntimesMu.Unlock()
	if rt, ok := backdropRuntimes[a]; ok && rt != nil {
		return rt
	}
	rt := &backdropRuntime{
		cache:   backdrop.NewCache(12),
		loading: map[string]bool{},
		failed:  map[string]bool{},
	}
	backdropRuntimes[a] = rt
	return rt
}

// ClearBackdropCache 释放指定应用实例的背景离屏烘焙缓存并递增世代号（防止后台加载竞态回写旧图）。
func ClearBackdropCache(a *state.App) {
	if a == nil {
		return
	}
	rt := backdropRuntimeFor(a)
	rt.mu.Lock()
	rt.gen++
	oldCache := rt.cache
	rt.cache = backdrop.NewCache(12)
	clear(rt.loading)
	clear(rt.failed)
	rt.mu.Unlock()
	if oldCache != nil {
		oldCache.Clear()
	}
}

func (a *view) resolveGlobalBackgroundConfig() *background.GlobalConfig {
	bg := a.Prefs.ChatBackground
	if bg == nil || !background.IsValidFileName(bg.File) {
		return nil
	}
	return &background.GlobalConfig{
		File:      bg.File,
		Fit:       background.NormalizeFit(background.FitMode(bg.Fit)),
		Strength:  background.NormalizeStrength(bg.Strength),
		Effect:    background.NormalizeEffect(background.EffectMode(bg.Effect)),
		OnNewChat: a.Prefs.ChatBackgroundShowOnNewChat(),
		InChat:    a.Prefs.ChatBackgroundShowInChat(),
	}
}

func (a *view) activeSkinBackground() (skinKey string, skinBG *background.SkinBackground) {
	skin, ok := a.activeStudioSkin()
	if !ok || skin.Background == nil {
		return "", nil
	}
	return skin.ID, skin.Background
}

// buildBackdropLayer 根据 scope（"outer" | "new_chat" | "in_chat"）挂载底层背景图与无偏色磨砂层。
// 磨砂层（Grain）与背景图完全解耦；外圈只叠磨砂，对话/新对话按皮肤优先决策叠绘背景与磨砂。
func (a *view) buildBackdropLayer(c *ui.Context, p theme.Palette, scope string) {
	grain := a.Prefs.GrainEnabled()
	if scope == "outer" {
		if !grain {
			return
		}
		backdrop.BuildBackdropOverlay(c, "plume-backdrop-outer", nil, nil, backdrop.LayerSpec{Grain: true}, p.DarkMix)
		return
	}

	bgScope := background.ScopeInChat
	if scope == string(background.ScopeNewChat) {
		bgScope = background.ScopeNewChat
	}

	skinKey, skinBG := a.activeSkinBackground()
	eff, hasBG := background.ResolveEffective(a.DataDir, skinKey, skinBG, a.resolveGlobalBackgroundConfig(), bgScope)
	if !hasBG {
		if grain {
			backdrop.BuildBackdropOverlay(c, "plume-backdrop-"+scope, nil, nil, backdrop.LayerSpec{Grain: true}, p.DarkMix)
		}
		return
	}

	rt := backdropRuntimeFor(a.App)
	engineEff := backdrop.Effect(eff.Effect)
	rt.mu.Lock()
	cache := rt.cache
	rt.mu.Unlock()
	src, bmp, _, _, ok := cache.Lookup(eff.CacheKey, engineEff)
	if !ok {
		src, bmp = a.loadBackdropResource(rt, eff, engineEff)
	}
	backdrop.BuildBackdropOverlay(c, "plume-backdrop-"+scope, src, bmp, backdrop.LayerSpec{
		Key:      eff.CacheKey,
		Fit:      backdrop.Fit(eff.Fit),
		Strength: float32(eff.Strength),
		Effect:   engineEff,
		Grain:    grain,
	}, p.DarkMix)
}

// readSafeGlobalBackdropFile 在读盘前校验位于 <dataDir>/backgrounds 根目录内、
// 使用 os.Lstat 禁软链并通过 io.LimitReader 严格限制最大读取字节数，防目录穿越、软链泄露与 OOM。
func readSafeGlobalBackdropFile(dataDir, filePath string) ([]byte, error) {
	bgDir := background.Dir(dataDir)
	if strings.TrimSpace(bgDir) == "" || strings.TrimSpace(filePath) == "" {
		return nil, background.ErrInvalidFileName
	}
	cleanDir := filepath.Clean(bgDir)
	cleanPath := filepath.Clean(filePath)
	if filepath.Dir(cleanPath) != cleanDir || !background.IsValidFileName(filepath.Base(cleanPath)) {
		return nil, background.ErrInvalidFileName
	}
	rel, err := filepath.Rel(cleanDir, cleanPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsRune(rel, filepath.Separator) {
		return nil, background.ErrInvalidFileName
	}
	if realDir, err1 := filepath.EvalSymlinks(cleanDir); err1 == nil {
		realParent, err2 := filepath.EvalSymlinks(filepath.Dir(cleanPath))
		if err2 != nil || filepath.Clean(realDir) != filepath.Clean(realParent) {
			return nil, errors.New("backdrop: invalid parent directory")
		}
	}
	linfo, err := os.Lstat(cleanPath)
	if err != nil {
		return nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return nil, errors.New("backdrop: symlink or non-regular file rejected")
	}
	if linfo.Size() > background.MaxGlobalFileBytes {
		return nil, background.ErrFileTooLarge
	}
	f, err := os.Open(cleanPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // 只读关闭错误无害
	finfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !finfo.Mode().IsRegular() {
		return nil, errors.New("backdrop: non-regular file rejected")
	}
	raw, err := io.ReadAll(io.LimitReader(f, background.MaxGlobalFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > background.MaxGlobalFileBytes {
		return nil, background.ErrFileTooLarge
	}
	return raw, nil
}

func (a *view) loadBackdropResource(rt *backdropRuntime, eff background.EffectiveLayer, engineEff backdrop.Effect) (ui.ImageSource, *ui.Bitmap) {
	entryKey := backdrop.EntryKey(eff.CacheKey, engineEff)
	rt.mu.Lock()
	if rt.failed[entryKey] || rt.loading[entryKey] {
		rt.mu.Unlock()
		return nil, nil
	}
	rt.loading[entryKey] = true
	gen := rt.gen
	cache := rt.cache
	rt.mu.Unlock()

	dataDir := a.DataDir
	readRaw := func() ([]byte, error) {
		if eff.FromSkin {
			raw, _, err := background.DecodeSkinDataURL(eff.DataURL)
			return raw, err
		}
		return readSafeGlobalBackdropFile(dataDir, eff.FilePath)
	}

	// 无头测试或未接入异步更新器时同步加载，保证单测首帧确定性。
	if a.Update == nil {
		raw, err := readRaw()
		var (
			src ui.ImageSource
			bmp *ui.Bitmap
		)
		rt.mu.Lock()
		stale := rt.gen != gen
		rt.mu.Unlock()
		if stale {
			return nil, nil
		}
		if err == nil {
			src, bmp, err = cache.Prepare(eff.CacheKey, engineEff, raw)
		}
		rt.mu.Lock()
		if rt.gen != gen {
			rt.mu.Unlock()
			cache.Clear()
			return nil, nil
		}
		delete(rt.loading, entryKey)
		if err != nil {
			rt.failed[entryKey] = true
		}
		rt.mu.Unlock()
		return src, bmp
	}

	update := a.Update
	go func() {
		raw, err := readRaw()
		rt.mu.Lock()
		if rt.gen != gen {
			rt.mu.Unlock()
			return
		}
		rt.mu.Unlock()

		if err == nil {
			_, _, err = cache.Prepare(eff.CacheKey, engineEff, raw)
		}
		rt.mu.Lock()
		if rt.gen != gen {
			rt.mu.Unlock()
			cache.Clear()
			return
		}
		delete(rt.loading, entryKey)
		if err != nil {
			rt.failed[entryKey] = true
		}
		rt.mu.Unlock()
		update(func() {})
	}()
	return nil, nil
}

// applyGlobalBackgroundFile 写入或更新全局背景文件名，保留独立配置并在后台清理孤儿旧图。
func (a *view) applyGlobalBackgroundFile(fileName string) {
	if a.Prefs.ChatBackground == nil {
		a.Prefs.ChatBackground = &state.ChatBackgroundPrefs{
			Fit:      string(background.FitCover),
			Strength: background.DefaultStrength,
			Effect:   string(background.EffectNone),
		}
	}
	a.Prefs.ChatBackground.File = fileName
	ClearBackdropCache(a.App)
	a.SavePreferences()
	a.Bus.NotifyPopoutWindows()
	if dataDir := strings.TrimSpace(a.DataDir); dataDir != "" {
		keep := fileName
		go func() { _, _ = background.PruneOrphans(dataDir, keep) }()
	}
}

func (a *view) clearGlobalBackground() {
	a.Prefs.ChatBackground = nil
	ClearBackdropCache(a.App)
	a.SavePreferences()
	a.Bus.NotifyPopoutWindows()
	if dataDir := strings.TrimSpace(a.DataDir); dataDir != "" {
		go func() { _, _ = background.PruneOrphans(dataDir) }()
	}
}

func (a *view) ensureGlobalBackgroundPrefs() *state.ChatBackgroundPrefs {
	if a.Prefs.ChatBackground == nil {
		a.Prefs.ChatBackground = &state.ChatBackgroundPrefs{
			Fit:      string(background.FitCover),
			Strength: background.DefaultStrength,
			Effect:   string(background.EffectNone),
		}
	}
	return a.Prefs.ChatBackground
}
