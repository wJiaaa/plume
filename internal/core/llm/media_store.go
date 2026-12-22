// media_store.go 定义 Plume 唯一内容寻址媒体仓库（<DataDir>/media/{blobs,thumbs,wire}）的目录约定、
// 安全对象 ID 校验、原子落盘与防软链逃逸路径解析原语，核心入口为 MediaRoot、WriteMediaBlobAtomic 与 ResolveMediaBlobPath。
package llm

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/infra/storage/atomicfile"
)

const (
	// MediaDirName 是数据目录下唯一托管媒体根目录名（<DataDir>/media）。
	MediaDirName = "media"
	// MediaBlobsSubdir 存放按内容哈希命名的不可变原件（<DataDir>/media/blobs）。
	MediaBlobsSubdir = "blobs"
	// MediaThumbsSubdir 存放共享磁盘缩略图缓存（<DataDir>/media/thumbs）。
	MediaThumbsSubdir = "thumbs"
	// MediaWireSubdir 存放面向模型的多模态发包压缩缓存（<DataDir>/media/wire）。
	MediaWireSubdir = "wire"
	// MaxManagedMediaBytes 是单个插件可读托管媒体对象的硬上限（16 MiB）。
	MaxManagedMediaBytes = 16 * 1024 * 1024
)

// MediaRoot 返回 Plume 唯一托管媒体根目录（<DataDir>/media）；dataDir 为空时返回空串。
func MediaRoot(dataDir string) string {
	trimmed := strings.TrimSpace(dataDir)
	if trimmed == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(trimmed), MediaDirName)
}

// MediaBlobsDir 返回托管媒体原件目录（<mediaRoot>/blobs）；mediaRoot 为空时返回空串。
func MediaBlobsDir(mediaRoot string) string {
	trimmed := strings.TrimSpace(mediaRoot)
	if trimmed == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(trimmed), MediaBlobsSubdir)
}

// MediaThumbsDir 返回托管媒体缩略图缓存目录（<mediaRoot>/thumbs）；mediaRoot 为空时返回空串。
func MediaThumbsDir(mediaRoot string) string {
	trimmed := strings.TrimSpace(mediaRoot)
	if trimmed == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(trimmed), MediaThumbsSubdir)
}

// MediaWireDir 返回面向模型发包的压缩缓存目录（<mediaRoot>/wire）；mediaRoot 为空时返回空串。
func MediaWireDir(mediaRoot string) string {
	trimmed := strings.TrimSpace(mediaRoot)
	if trimmed == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(trimmed), MediaWireSubdir)
}

// IsSafeMediaObjectID 校验单段受管媒体对象 ID（仅允许安全 ASCII 字符，≤ 128 字节，拒绝路径分隔符、穿越与隐藏文件）。
func IsSafeMediaObjectID(id string) bool {
	if len(id) == 0 || len(id) > 128 || !utf8.ValidString(id) || id == "." || id == ".." {
		return false
	}
	if id[0] == '.' || id[len(id)-1] == '.' || id[0] == ' ' || id[len(id)-1] == ' ' {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_'
		if !ok {
			return false
		}
	}
	return filepath.Base(id) == id
}

// NormalizeMediaExt 按 MIME 与原文件名回退推导安全小写扩展名（如 ".png" / ".pdf" / ".bin"）。
func NormalizeMediaExt(mimeType, fallbackName string) string {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if semi := strings.IndexByte(mt, ';'); semi >= 0 {
		mt = strings.TrimSpace(mt[:semi])
	}
	switch mt {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	case "application/pdf":
		return ".pdf"
	case "text/plain":
		return ".txt"
	case "audio/mpeg":
		return ".mp3"
	}
	return sanitizeMediaExt(filepath.Ext(strings.TrimSpace(fallbackName)))
}

func sanitizeMediaExt(rawExt string) string {
	ext := strings.ToLower(strings.TrimSpace(rawExt))
	if len(ext) < 2 || len(ext) > 16 || ext[0] != '.' {
		return ".bin"
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return ".bin"
		}
	}
	return ext
}

// WriteMediaBlobAtomic 将不可变字节按 SHA-256 内容哈希原子写入 <mediaRoot>/blobs/<object_id>（0600），
// 已有同哈希常规文件时刷新修改时间以避开并发 GC 竞态，严防目录或目标符号链接越界。
func WriteMediaBlobAtomic(mediaRoot, ext string, data []byte) (objectID, absPath string, err error) {
	cleanRoot := strings.TrimSpace(mediaRoot)
	if cleanRoot == "" {
		return "", "", errors.New("mediaRoot is empty")
	}
	if len(data) == 0 {
		return "", "", errors.New("media blob data is empty")
	}
	cleanRoot = filepath.Clean(cleanRoot)
	if err := ensureSafeMediaDir(cleanRoot); err != nil {
		return "", "", err
	}
	blobsDir := filepath.Join(cleanRoot, MediaBlobsSubdir)
	if err := ensureSafeMediaDir(blobsDir); err != nil {
		return "", "", err
	}

	safeExt := sanitizeMediaExt(ext)
	sum := sha256.Sum256(data)
	objectID = hex.EncodeToString(sum[:16]) + safeExt
	target := filepath.Join(blobsDir, objectID)

	if info, statErr := os.Lstat(target); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return "", "", os.ErrPermission
		}
		now := time.Now()
		if chErr := os.Chtimes(target, now, now); chErr != nil {
			if wErr := atomicfile.WritePrivate(target, data); wErr != nil {
				return "", "", wErr
			}
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", "", statErr
	} else if wErr := atomicfile.WritePrivate(target, data); wErr != nil {
		return "", "", wErr
	}
	if err := verifyPathWithinDir(blobsDir, target); err != nil {
		return "", "", err
	}
	return objectID, target, nil
}

// ResolveMediaBlobPath 将单段受管对象 ID 解析为 <mediaRoot>/blobs/<object_id> 的真实常规文件路径，
// 拒绝任何非单段路径、符号链接及祖先软链逃逸。
func ResolveMediaBlobPath(mediaRoot, objectID string) (string, os.FileInfo, error) {
	cleanRoot := strings.TrimSpace(mediaRoot)
	id := strings.TrimSpace(objectID)
	if cleanRoot == "" || !IsSafeMediaObjectID(id) {
		return "", nil, os.ErrPermission
	}
	blobsDir := MediaBlobsDir(cleanRoot)
	dirInfo, err := os.Lstat(blobsDir)
	if err != nil {
		return "", nil, err
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return "", nil, os.ErrPermission
	}
	target := filepath.Join(blobsDir, id)
	info, err := os.Lstat(target)
	if err != nil {
		return "", nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", nil, os.ErrPermission
	}
	if err := verifyPathWithinDir(blobsDir, target); err != nil {
		return "", nil, err
	}
	return target, info, nil
}

// ExtractManagedMediaObjectID 从单段对象 ID 或指向 <mediaRoot>/blobs/<object_id>（含无 root 时的 .../media/blobs/<object_id>）
// 的路径中提取安全受管对象 ID。
func ExtractManagedMediaObjectID(mediaRoot, raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if IsSafeMediaObjectID(trimmed) {
		return trimmed, true
	}
	if cleanRoot := strings.TrimSpace(mediaRoot); cleanRoot != "" && filepath.IsAbs(trimmed) {
		cleanTarget := filepath.Clean(trimmed)
		blobsDir := filepath.Clean(MediaBlobsDir(cleanRoot))
		base := filepath.Base(cleanTarget)
		if IsSafeMediaObjectID(base) && sameDirPath(filepath.Dir(cleanTarget), blobsDir) {
			return base, true
		}
	}
	norm := strings.ReplaceAll(trimmed, `\`, "/")
	marker := "/" + MediaDirName + "/" + MediaBlobsSubdir + "/"
	if idx := strings.LastIndex(norm, marker); idx >= 0 {
		rest := norm[idx+len(marker):]
		if IsSafeMediaObjectID(rest) {
			return rest, true
		}
	} else if after, ok := strings.CutPrefix(norm, MediaDirName+"/"+MediaBlobsSubdir+"/"); ok && IsSafeMediaObjectID(after) {
		return after, true
	}
	return "", false
}

func ensureSafeMediaDir(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return os.ErrPermission
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.MkdirAll(dir, 0o700)
}

func verifyPathWithinDir(rootDir, target string) error {
	realRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return err
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(realRoot, realTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return os.ErrPermission
	}
	return nil
}

func sameDirPath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && filepath.Clean(ra) == filepath.Clean(rb)
}
