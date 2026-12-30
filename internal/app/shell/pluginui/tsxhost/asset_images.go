// asset_images.go 为外部 TSX 插件提供受控只读 asset:// 静态图解析与 PlumeHost.AnnotateMedia 受控 media:// 批注桥接：
// 严格核验 manifest uiAssets 白名单、非软链、8 MiB/64MP 尺寸上限与 media:// 安全引用，异步缩放解码并按插件隔离缓存（零 sync.Mutex）。
package tsxhost

import (
	"bytes"
	"context"
	"errors"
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
	lifeCtx context.Context,
	pluginID, rawRef string,
	maxSide int,
) (*ui.Bitmap, bool) {
	if s == nil || host == nil || host.Lifecycle.StagedUIAssets == nil {
		return nil, false
	}
	if lifeCtx != nil && lifeCtx.Err() != nil {
		return nil, false
	}
	pid := strings.TrimSpace(pluginID)
	relUI, ok := parseAssetImageRelPath(rawRef)
	if pid == "" || !ok {
		return nil, false
	}
	stagedDir, gen, assets, stagedOK := host.Lifecycle.StagedUIAssets(pid)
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
	cnt, reserved := s.reserveSlot(pid)
	if !reserved {
		s.inflight.Delete(key)
		return nil, false
	}
	epochPtr := s.pluginEpoch(pid)
	startEpoch := epochPtr.Load()
	uiCtx := theme.TryCurrentUI()
	// 仅在存在活跃异步 UI 调度器时卸载后台协程，无头同步单测直接就地完成解码。
	if uiCtx != nil {
		go s.decodeAndCacheAsset(lifeCtx, key, stagedDir, normSide, cnt, epochPtr, startEpoch, func() {
			s.bumpRevAsync(uiCtx)
		})
		return nil, false
	}
	return s.decodeAndCacheAsset(lifeCtx, key, stagedDir, normSide, cnt, epochPtr, startEpoch, s.bumpRevSync)
}

func (s *pluginAssetImageStore) decodeAndCacheAsset(
	lifeCtx context.Context,
	key assetImageCacheKey,
	stagedDir string,
	normSide int,
	cnt *atomic.Int32,
	epochPtr *atomic.Uint64,
	startEpoch uint64,
	onStored func(),
) (*ui.Bitmap, bool) {
	stored := false
	defer func() {
		s.inflight.Delete(key)
		// 因为取消、换代或解码异常未入缓存时仍占着配额，所以退出前归还本次预留的计数器槽位。
		if !stored {
			cnt.Add(-1)
		}
	}()
	if lifeCtx != nil && lifeCtx.Err() != nil {
		return nil, false
	}
	bmp := loadAndDecodeStagedImage(stagedDir, key.relPath, normSide)
	if epochPtr.Load() != startEpoch || (lifeCtx != nil && lifeCtx.Err() != nil) {
		return nil, false
	}
	s.entries.Store(key, &assetImageEntry{ready: true, bmp: bmp})
	stored = true
	if bmp != nil && onStored != nil {
		onStored()
	}
	return bmp, bmp != nil
}

func (s *pluginAssetImageStore) isDeclaredForPlugin(host *Host, pluginID, rawRef string) bool {
	if s == nil || host == nil || host.Lifecycle.StagedUIAssets == nil {
		return false
	}
	relUI, ok := parseAssetImageRelPath(rawRef)
	if !ok {
		return false
	}
	_, _, assets, stagedOK := host.Lifecycle.StagedUIAssets(strings.TrimSpace(pluginID))
	return stagedOK && isDeclaredStagedImageAsset(assets, relUI)
}

func (s *pluginAssetImageStore) reserveSlot(pluginID string) (*atomic.Int32, bool) {
	val, _ := s.counts.LoadOrStore(pluginID, &atomic.Int32{})
	cnt := val.(*atomic.Int32)
	if cnt.Add(1) > maxDecodedAssetsPerPlugin {
		cnt.Add(-1)
		return nil, false
	}
	return cnt, true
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

// AnnotateMedia 在受信任用户交互后拉起宿主受控批注编辑器，仅接收合法 media:// 引用并异步返回
// {status: "saved", mediaRef: "..."} 或 {status: "canceled"}，绝不暴露本地文件路径。
func (b *pluginHostBridge) AnnotateMedia(ctx context.Context, mediaRef string) (MediaAnnotateResult, error) {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return MediaAnnotateResult{Status: "error", Error: "tsx surface closed"}, errors.New("tsx surface closed")
	}
	cleanRef := strings.TrimSpace(mediaRef)
	if !pluginapi.IsSafeMediaRef(cleanRef) {
		return MediaAnnotateResult{Status: "error", Error: "invalid mediaRef"}, errors.New("invalid mediaRef: expected safe media:// reference")
	}
	if !b.rec.consumeTrustedInput() {
		return MediaAnnotateResult{Status: "error", Error: "user gesture required"}, errors.New("user gesture required to annotate media")
	}
	if b.host == nil || b.host.Media.AnnotateMedia == nil {
		return MediaAnnotateResult{Status: "error", Error: "media annotation unavailable"}, errors.New("host media annotation unavailable")
	}
	ch := make(chan MediaAnnotateResult, 1)
	b.rec.annotateMedia(b.host, cleanRef, func(res MediaAnnotateResult) {
		select {
		case ch <- res:
		default:
		}
	})
	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return MediaAnnotateResult{Status: "canceled"}, ctx.Err()
	}
}

func (rec *surfaceRecord) annotateMedia(host *Host, mediaRef string, deliver func(MediaAnnotateResult)) {
	if rec != nil && rec.closed.Load() {
		if deliver != nil {
			deliver(MediaAnnotateResult{Status: "error", Error: "tsx surface closed"})
		}
		return
	}
	if host == nil || host.Media.AnnotateMedia == nil {
		if deliver != nil {
			deliver(MediaAnnotateResult{Status: "error", Error: "media annotation unavailable"})
		}
		return
	}
	pluginID, gen, surfID, sid := "", "", "", ""
	if rec != nil {
		pluginID = rec.spec.PluginID
		gen = rec.spec.Generation
		surfID = rec.spec.SurfaceID
		sid = rec.currentSessionID()
	}
	host.Media.AnnotateMedia(pluginID, gen, surfID, sid, mediaRef, func(raw MediaAnnotateResult) {
		res := sanitizeMediaAnnotateResult(raw)
		if rec != nil {
			if rec.closed.Load() {
				return
			}
			// 因为用户批注绘制耗时无上界，确认保存本身属于宿主已核验的真实用户交互，
			// 所以仅在保存成功且返回合法 media:// 引用时刷新瞬态激活，取消或失败绝不刷新。
			if res.Status == "saved" && res.MediaRef != "" {
				rec.markTrustedInput()
			}
		}
		if deliver != nil {
			deliver(res)
		}
	})
}

func sanitizeMediaAnnotateResult(raw MediaAnnotateResult) MediaAnnotateResult {
	switch strings.ToLower(strings.TrimSpace(raw.Status)) {
	case "saved":
		ref := strings.TrimSpace(raw.MediaRef)
		if !pluginapi.IsSafeMediaRef(ref) {
			return MediaAnnotateResult{Status: "error", Error: "invalid annotated mediaRef"}
		}
		return MediaAnnotateResult{Status: "saved", MediaRef: ref}
	case "canceled":
		return MediaAnnotateResult{Status: "canceled"}
	default:
		errMsg := strings.TrimSpace(raw.Error)
		if errMsg == "" {
			errMsg = "media annotation failed"
		}
		return MediaAnnotateResult{Status: "error", Error: errMsg}
	}
}
