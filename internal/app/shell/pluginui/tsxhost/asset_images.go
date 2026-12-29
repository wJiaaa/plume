// asset_images.go 为外部 TSX 插件的 <PlumeImageRef> 与 <PlumeComposer> 提及头像提供受控只读 asset:// 静态图解析：
// 严格核验 manifest uiAssets 白名单、非软链、8 MiB 与 64MP 尺寸上限，异步缩放解码并按插件隔离缓存（零 sync.Mutex）。
package tsxhost

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	_ "golang.org/x/image/webp"

	"plume/internal/ui/tokens/theme"
)

const (
	assetImageScheme          = "asset://"
	maxStagedImageAssetBytes  = 8 * 1024 * 1024
	maxStagedImageAssetPixels = 64_000_000
	maxStagedImageAssetSide   = 16384
	maxDecodedAssetsPerPlugin = 256
)

type assetImageCacheKey struct {
	pluginID   string
	generation string
	relPath    string
	maxSide    int
}

type assetImageEntry struct {
	ready bool
	bmp   *ui.Bitmap
}

type pluginAssetImageStore struct {
	entries  sync.Map // assetImageCacheKey -> *assetImageEntry
	counts   sync.Map // pluginID -> *atomic.Int32
	epochs   sync.Map // pluginID -> *atomic.Uint64
	inflight sync.Map // assetImageCacheKey -> struct{}
	revAtom  atomic.Uint64
	revSig   atomic.Pointer[ui.Signal[uint64]]
}

func (s *pluginAssetImageStore) ensureRevSignal() *ui.Signal[uint64] {
	if sig := s.revSig.Load(); sig != nil {
		return sig
	}
	fresh := ui.NewSignal(s.revAtom.Load())
	if s.revSig.CompareAndSwap(nil, fresh) {
		return fresh
	}
	return s.revSig.Load()
}

func (s *pluginAssetImageStore) readyRev() uint64 {
	if s == nil {
		return 0
	}
	return s.ensureRevSignal().Get()
}

func (s *pluginAssetImageStore) bumpRevAsync(uiCtx *ui.Context) {
	next := s.revAtom.Add(1)
	if uiCtx == nil || s.revSig.Load() == nil {
		return
	}
	uiCtx.Post(func() {
		if cur := s.revSig.Load(); cur != nil && cur.Peek() < next {
			cur.Set(next)
		}
	})
}

func (s *pluginAssetImageStore) bumpRevSync() {
	next := s.revAtom.Add(1)
	if sig := s.revSig.Load(); sig != nil && sig.Peek() < next {
		sig.Set(next)
	}
}

func (s *pluginAssetImageStore) pluginEpoch(pluginID string) *atomic.Uint64 {
	val, _ := s.epochs.LoadOrStore(pluginID, &atomic.Uint64{})
	return val.(*atomic.Uint64)
}

func (s *pluginAssetImageStore) resolve(
	host *Host,
	pluginID, rawRef string,
	maxSide int,
) (*ui.Bitmap, bool) {
	if s == nil || host == nil || host.StagedUIAssets == nil {
		return nil, false
	}
	pid := strings.TrimSpace(pluginID)
	relUI, ok := parseAssetImageRelPath(rawRef)
	if pid == "" || !ok {
		return nil, false
	}
	stagedDir, gen, assets, stagedOK := host.StagedUIAssets(pid)
	if !stagedOK || strings.TrimSpace(stagedDir) == "" {
		return nil, false
	}
	if !isDeclaredStagedImageAsset(assets, relUI) {
		return nil, false
	}
	normSide := normalizeAssetImageMaxSide(maxSide)
	key := assetImageCacheKey{
		pluginID:   pid,
		generation: strings.TrimSpace(gen),
		relPath:    relUI,
		maxSide:    normSide,
	}
	if val, hit := s.entries.Load(key); hit {
		ent := val.(*assetImageEntry)
		return ent.bmp, ent.ready && ent.bmp != nil
	}
	if _, loaded := s.inflight.LoadOrStore(key, struct{}{}); loaded {
		return nil, false
	}
	if !s.reserveSlot(pid) {
		s.inflight.Delete(key)
		return nil, false
	}
	epochPtr := s.pluginEpoch(pid)
	startEpoch := epochPtr.Load()
	uiCtx := theme.TryCurrentUI()
	// 仅在存在活跃异步 UI 调度器时卸载后台协程，无头同步单测直接就地完成解码。
	if uiCtx != nil {
		go func() {
			defer s.inflight.Delete(key)
			bmp := loadAndDecodeStagedImage(stagedDir, relUI, normSide)
			if epochPtr.Load() != startEpoch {
				return
			}
			s.entries.Store(key, &assetImageEntry{ready: true, bmp: bmp})
			if bmp != nil {
				s.bumpRevAsync(uiCtx)
			}
		}()
		return nil, false
	}
	defer s.inflight.Delete(key)
	bmp := loadAndDecodeStagedImage(stagedDir, relUI, normSide)
	if epochPtr.Load() != startEpoch {
		return nil, false
	}
	s.entries.Store(key, &assetImageEntry{ready: true, bmp: bmp})
	if bmp != nil {
		s.bumpRevSync()
	}
	return bmp, bmp != nil
}

func (s *pluginAssetImageStore) isDeclaredForPlugin(host *Host, pluginID, rawRef string) bool {
	if s == nil || host == nil || host.StagedUIAssets == nil {
		return false
	}
	relUI, ok := parseAssetImageRelPath(rawRef)
	if !ok {
		return false
	}
	_, _, assets, stagedOK := host.StagedUIAssets(strings.TrimSpace(pluginID))
	return stagedOK && isDeclaredStagedImageAsset(assets, relUI)
}

func (s *pluginAssetImageStore) reserveSlot(pluginID string) bool {
	val, _ := s.counts.LoadOrStore(pluginID, &atomic.Int32{})
	cnt := val.(*atomic.Int32)
	if cnt.Add(1) > maxDecodedAssetsPerPlugin {
		cnt.Add(-1)
		return false
	}
	return true
}

func (s *pluginAssetImageStore) clearPlugin(pluginID string) {
	pid := strings.TrimSpace(pluginID)
	if s == nil || pid == "" {
		return
	}
	s.pluginEpoch(pid).Add(1)
	s.entries.Range(func(k, _ any) bool {
		if ak, ok := k.(assetImageCacheKey); ok && ak.pluginID == pid {
			s.entries.Delete(k)
		}
		return true
	})
	s.counts.Delete(pid)
}

func (s *pluginAssetImageStore) clearAll() {
	if s == nil {
		return
	}
	s.epochs.Range(func(_, v any) bool {
		if ep, ok := v.(*atomic.Uint64); ok {
			ep.Add(1)
		}
		return true
	})
	s.entries.Range(func(k, _ any) bool {
		s.entries.Delete(k)
		return true
	})
	s.counts.Range(func(k, _ any) bool {
		s.counts.Delete(k)
		return true
	})
}

func isAssetImageRef(raw string) bool {
	return strings.HasPrefix(strings.TrimSpace(raw), assetImageScheme)
}

func parseAssetImageRelPath(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, assetImageScheme) {
		return "", false
	}
	body := strings.TrimPrefix(trimmed, assetImageScheme)
	if body == "" || strings.ContainsRune(body, 0) || strings.Contains(body, `\`) || strings.HasPrefix(body, "/") {
		return "", false
	}
	if strings.Contains(body, "..") {
		return "", false
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+body), "/")
	if cleaned == "" || !fs.ValidPath(cleaned) {
		return "", false
	}
	relUI := cleaned
	if !strings.HasPrefix(relUI, "ui/") {
		relUI = "ui/" + cleaned
	}
	switch strings.ToLower(path.Ext(relUI)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return relUI, true
	default:
		return "", false
	}
}

func isDeclaredStagedImageAsset(assets []pluginapi.AssetDigest, wantUIPath string) bool {
	for _, a := range assets {
		norm := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(strings.TrimSpace(a.Path), `\`, "/")), "/")
		if norm == wantUIPath {
			return true
		}
	}
	return false
}

func normalizeAssetImageMaxSide(maxSide int) int {
	if maxSide <= 0 {
		return 0
	}
	if maxSide > 2048 {
		return 2048
	}
	return maxSide
}

func loadAndDecodeStagedImage(stagedDir, relUIPath string, maxSide int) *ui.Bitmap {
	cleanRoot := filepath.Clean(strings.TrimSpace(stagedDir))
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return nil
	}
	relFromUI := strings.TrimPrefix(relUIPath, "ui/")
	if relFromUI == "" || !fs.ValidPath(relFromUI) {
		return nil
	}
	full := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(relFromUI)))
	relCheck, relErr := filepath.Rel(cleanRoot, full)
	if relErr != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return nil
	}
	info, lerr := os.Lstat(full)
	if lerr != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxStagedImageAssetBytes {
		return nil
	}
	realParent, perr := filepath.EvalSymlinks(filepath.Dir(full))
	if perr != nil {
		return nil
	}
	pRel, prErr := filepath.Rel(filepath.Clean(realRoot), filepath.Clean(realParent))
	if prErr != nil || pRel == ".." || strings.HasPrefix(pRel, ".."+string(filepath.Separator)) {
		return nil
	}
	f, oerr := os.Open(full)
	if oerr != nil {
		return nil
	}
	defer func() { _ = f.Close() }() // 只读资产文件关闭失败不影响已读字节
	raw, rerr := io.ReadAll(io.LimitReader(f, maxStagedImageAssetBytes+1))
	if rerr != nil || len(raw) == 0 || len(raw) > maxStagedImageAssetBytes {
		return nil
	}
	if !isSafeAssetImageDimensions(raw) {
		return nil
	}
	var bmp *ui.Bitmap
	if maxSide > 0 {
		bmp, err = ui.DecodeBitmapScaled(raw, maxSide)
	} else {
		bmp, err = ui.DecodeBitmap(raw)
	}
	if err != nil {
		return nil
	}
	return bmp
}

func isSafeAssetImageDimensions(raw []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return false
	}
	if cfg.Width > maxStagedImageAssetSide || cfg.Height > maxStagedImageAssetSide {
		return false
	}
	return int64(cfg.Width)*int64(cfg.Height) <= maxStagedImageAssetPixels
}
