// plugin_media.go 基于统一内容寻址媒体仓库（<DataDir>/media/blobs）与 sessions.db media_refs 归属索引，
// 实现面向插件沙箱与隔离 WebView 的安全 media:// 作用域视图（严防跨会话越权、目录穿越与软链逃逸）。
package sessionops

import (
	"cmp"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	_ "golang.org/x/image/webp"

	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext/media"
)

// ImageGenMediaSessionID 是模型生图与画廊批注结果归属的持久化共享媒体作用域。
const ImageGenMediaSessionID = media.MediaNamespaceImageGen

// ScreenCaptureMediaSessionID 是屏幕采集结果归属的持久化共享媒体作用域。
const ScreenCaptureMediaSessionID = media.MediaNamespaceScreenCap

// MaxPluginMediaBytes 是单个插件可读媒体文件的硬上限（16 MiB），超限时在读盘前立即拒收。
const MaxPluginMediaBytes = llm.MaxManagedMediaBytes

var (
	_ media.MediaOps       = PluginMediaStore{}
	_ media.RangeReader    = PluginMediaStore{}
	_ media.MediaMetaOps   = PluginMediaStore{}
	_ media.MediaAssetOps  = PluginMediaStore{}
	_ media.ObjectResolver = PluginMediaStore{}
)

// PluginMediaStore 是唯一 CAS 媒体库上的会话作用域视图：
// 物理原件统一落盘在 <DataDir>/media/blobs/<object_id>，归属与跨会话边界由 Store（media_refs）权威裁决。
type PluginMediaStore struct {
	DataDir string
	Store   *session.Store
}

func isSafeMediaScope(seg string) bool {
	if len(seg) == 0 || len(seg) > 128 || !utf8.ValidString(seg) || seg == "." || seg == ".." {
		return false
	}
	if last := seg[len(seg)-1]; last == '.' || last == ' ' {
		return false
	}
	for _, r := range seg {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:<>|?*"`, r) {
			return false
		}
	}
	return filepath.Base(seg) == seg
}

func (m PluginMediaStore) mediaRoot() (string, error) {
	root := llm.MediaRoot(m.DataDir)
	if root == "" {
		return "", errors.New("media data directory is unavailable")
	}
	return root, nil
}

func (m PluginMediaStore) requireStore() (*session.Store, error) {
	if m.Store == nil {
		return nil, errors.New("media ownership store is unavailable")
	}
	return m.Store, nil
}

// Save 将媒体字节内容原子写入 <DataDir>/media/blobs/<object_id> 并在 media_refs 登记 scope 归属，
// 返回规范 `media://<scope>/<object_id>` 引用。
func (m PluginMediaStore) Save(ctx context.Context, sid, mimeType string, data []byte) (string, error) {
	cleanSID := strings.TrimSpace(sid)
	if !isSafeMediaScope(cleanSID) {
		return "", errors.New("invalid media session id")
	}
	root, err := m.mediaRoot()
	if err != nil {
		return "", err
	}
	store, err := m.requireStore()
	if err != nil {
		return "", err
	}
	ext := llm.NormalizeMediaExt(mimeType, "")
	objectID, _, err := llm.WriteMediaBlobAtomic(root, ext, data)
	if err != nil {
		return "", err
	}
	if err := store.RecordMediaRef(ctx, cleanSID, objectID, strings.TrimSpace(mimeType)); err != nil {
		return "", err
	}
	return "media://" + cleanSID + "/" + objectID, nil
}

func (m PluginMediaStore) resolveScopedBlob(ctx context.Context, scope, objectID string) (string, string, int64, int64, error) {
	if !isSafeMediaScope(scope) || !llm.IsSafeMediaObjectID(objectID) {
		return "", "", 0, 0, os.ErrPermission
	}
	root, err := m.mediaRoot()
	if err != nil {
		return "", "", 0, 0, err
	}
	store, err := m.requireStore()
	if err != nil {
		return "", "", 0, 0, err
	}
	has, err := store.HasMediaRef(ctx, scope, objectID)
	if err != nil {
		return "", "", 0, 0, err
	}
	if !has {
		return "", "", 0, 0, os.ErrNotExist
	}
	absPath, info, err := llm.ResolveMediaBlobPath(root, objectID)
	if err != nil {
		return "", "", 0, 0, err
	}
	mt := cmp.Or(mime.TypeByExtension(filepath.Ext(objectID)), "application/octet-stream")
	return absPath, mt, info.Size(), info.ModTime().Unix(), nil
}

func (m PluginMediaStore) resolveAuthorized(ctx context.Context, callerSID, mediaRef string) (objectID, absPath, mimeType string, size int64, err error) {
	targetSID, fileName, err := media.ValidateAuthorizedMediaRef(callerSID, mediaRef)
	if err != nil {
		return "", "", "", 0, err
	}
	absPath, mimeType, size, _, err = m.resolveScopedBlob(ctx, targetSID, fileName)
	if err != nil {
		return "", "", "", 0, err
	}
	return fileName, absPath, mimeType, size, nil
}

// Read 按跨会话授权与 media_refs 归属校验读取目标受管媒体文件，严禁越权、路径穿越与软链逃逸。
func (m PluginMediaStore) Read(ctx context.Context, sid, mediaRef string) (string, []byte, error) {
	_, absPath, mimeType, size, err := m.resolveAuthorized(ctx, sid, mediaRef)
	if err != nil {
		return "", nil, err
	}
	if size > MaxPluginMediaBytes {
		return "", nil, errors.New("media object exceeds 16 MiB limit")
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", nil, err
	}
	return mimeType, data, nil
}

// ReadRange 按字节范围读取目标受管媒体分片，避免大图片在分片传输时重复全量读盘。
func (m PluginMediaStore) ReadRange(ctx context.Context, sid, mediaRef string, offset, maxBytes int) (string, []byte, int, error) {
	if offset < 0 || maxBytes <= 0 {
		return "", nil, 0, errors.New("invalid media read range")
	}
	_, absPath, mimeType, size, err := m.resolveAuthorized(ctx, sid, mediaRef)
	if err != nil {
		return "", nil, 0, err
	}
	if size > MaxPluginMediaBytes {
		return "", nil, 0, errors.New("media object exceeds 16 MiB limit")
	}
	total := int(size)
	if offset >= total {
		return mimeType, []byte{}, total, nil
	}
	f, err := os.Open(absPath)
	if err != nil {
		return "", nil, 0, err
	}
	defer func() { _ = f.Close() }() // 只读分片句柄关闭错误无害。
	if offset > 0 {
		if _, err := f.Seek(int64(offset), io.SeekStart); err != nil {
			return "", nil, 0, err
		}
	}
	want := min(maxBytes, total-offset)
	buf := make([]byte, want)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", nil, 0, err
	}
	return mimeType, buf[:n], total, nil
}

// ResolveAuthorizedObject 校验 callerSID 对 mediaRef 的跨会话权限与归属后返回单段受管对象 ID。
func (m PluginMediaStore) ResolveAuthorizedObject(ctx context.Context, callerSID, mediaRef string) (string, error) {
	objectID, _, _, _, err := m.resolveAuthorized(ctx, callerSID, mediaRef)
	return objectID, err
}

// ResolveAuthorizedMediaFile 校验 callerSID 对 mediaRef 的跨会话权限与归属后返回本地常规文件绝对路径与 MIME。
func (m PluginMediaStore) ResolveAuthorizedMediaFile(ctx context.Context, callerSID, mediaRef string) (string, string, error) {
	_, absPath, mimeType, _, err := m.resolveAuthorized(ctx, callerSID, mediaRef)
	return absPath, mimeType, err
}

// ResolveMediaFile 将已通过跨会话授权校验的标准 `media://<scope>/<object_id>` 引用解析为本地常规文件绝对路径与 MIME。
func (m PluginMediaStore) ResolveMediaFile(ctx context.Context, mediaRef string) (string, string, error) {
	trimmed := strings.TrimSpace(mediaRef)
	if !strings.HasPrefix(trimmed, "media://") {
		return "", "", os.ErrPermission
	}
	scope, objectID, ok := strings.Cut(strings.TrimPrefix(trimmed, "media://"), "/")
	if !ok {
		return "", "", os.ErrPermission
	}
	absPath, mimeType, _, _, err := m.resolveScopedBlob(ctx, scope, objectID)
	return absPath, mimeType, err
}

// ResolveAuthorizedDeviceMediaFile 先经 media.ValidateClipboardMediaRef 校验跨会话授权与图片扩展名白名单，
// 再经归属索引解析为受控目录内的本地常规文件绝对路径。
func (m PluginMediaStore) ResolveAuthorizedDeviceMediaFile(ctx context.Context, callerSID, mediaRef string) (string, error) {
	canonicalRef, err := media.ValidateClipboardMediaRef(callerSID, mediaRef)
	if err != nil {
		return "", err
	}
	absPath, _, err := m.ResolveMediaFile(ctx, canonicalRef)
	return absPath, err
}

// ReadBoundedDeviceMediaBytes 在读盘前经 os.Stat 校验文件大小不超过 MaxPluginMediaBytes（16 MiB）后返回字节内容。
func ReadBoundedDeviceMediaBytes(absPath string) ([]byte, error) {
	if info, err := os.Stat(absPath); err != nil {
		return nil, err
	} else if info.Size() > MaxPluginMediaBytes {
		return nil, errors.New("media object exceeds 16 MiB limit")
	}
	return os.ReadFile(absPath)
}

// List 按 media_refs 归属表列出目标作用域下全部仍存在的常规媒体引用（含用户附件、截图与生图）。
func (m PluginMediaStore) List(ctx context.Context, sid string) ([]string, error) {
	cleanSID := strings.TrimSpace(sid)
	if !isSafeMediaScope(cleanSID) {
		return nil, errors.New("invalid media session id")
	}
	root, err := m.mediaRoot()
	if err != nil {
		return nil, err
	}
	store, err := m.requireStore()
	if err != nil {
		return nil, err
	}
	entries, err := store.ListMediaRefs(ctx, cleanSID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if _, _, rerr := llm.ResolveMediaBlobPath(root, entry.ObjectID); rerr != nil {
			continue
		}
		out = append(out, "media://"+cleanSID+"/"+entry.ObjectID)
	}
	return out, nil
}

// ListMeta 按 media_refs 归属表返回目标作用域下全部媒体的体积、MIME、图像头宽高与更新时间快照。
func (m PluginMediaStore) ListMeta(ctx context.Context, sid string) ([]media.MediaMetaItem, error) {
	cleanSID := strings.TrimSpace(sid)
	if !isSafeMediaScope(cleanSID) {
		return nil, errors.New("invalid media session id")
	}
	root, err := m.mediaRoot()
	if err != nil {
		return nil, err
	}
	store, err := m.requireStore()
	if err != nil {
		return nil, err
	}
	entries, err := store.ListMediaRefs(ctx, cleanSID)
	if err != nil {
		return nil, err
	}
	out := make([]media.MediaMetaItem, 0, len(entries))
	for _, entry := range entries {
		absPath, info, rerr := llm.ResolveMediaBlobPath(root, entry.ObjectID)
		if rerr != nil {
			continue
		}
		ref := "media://" + cleanSID + "/" + entry.ObjectID
		mt := cmp.Or(strings.TrimSpace(entry.MIME), mime.TypeByExtension(filepath.Ext(entry.ObjectID)), "application/octet-stream")
		updatedUnix := entry.CreatedAt / 1000
		if updatedUnix <= 0 {
			updatedUnix = info.ModTime().Unix()
		}
		w, h := probeBlobImageDims(absPath, mt)
		out = append(out, media.MediaMetaItem{
			MediaRef:      ref,
			ThumbRef:      ref,
			SessionID:     cleanSID,
			MIME:          mt,
			Size:          info.Size(),
			Width:         w,
			Height:        h,
			UpdatedAtUnix: updatedUnix,
		})
	}
	return out, nil
}

func probeBlobImageDims(absPath, mimeType string) (int, int) {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/") {
		return 0, 0
	}
	f, err := os.Open(absPath)
	if err != nil {
		return 0, 0
	}
	defer func() { _ = f.Close() }() // 仅探测图像头，关闭错误无害。
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}
