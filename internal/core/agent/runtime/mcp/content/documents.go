// documents.go 实现 MCP 嵌入文档（Word/Excel/ODS/PowerPoint/SQLite）按会话隔离的内容寻址快照落盘与防篡改只读读取。
package content

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

var (
	docExtPattern = regexp.MustCompile(`\.(docx|docm|dotx|dotm|xlsx|xlsm|xltx|xltm|xlsb|xls|ods|pptx|pptm|ppsx|ppsm|potx|potm|sqlite|sqlite3|db)$`)
	docIDPattern  = regexp.MustCompile(`^[a-f0-9]{64}\.(docx|docm|dotx|dotm|xlsx|xlsm|xltx|xltm|xlsb|xls|ods|pptx|pptm|ppsx|ppsm|potx|potm|sqlite|sqlite3|db)$`)
	ctrlCharsRe   = regexp.MustCompile(`[\x00-\x1f\x7f]`)

	mimeExtensions = map[string]string{
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   "docx",
		"application/vnd.ms-word.document.macroenabled.12":                          "docm",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.template":   "dotx",
		"application/vnd.ms-word.template.macroenabled.12":                          "dotm",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         "xlsx",
		"application/vnd.ms-excel.sheet.macroenabled.12":                            "xlsm",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.template":      "xltx",
		"application/vnd.ms-excel.template.macroenabled.12":                         "xltm",
		"application/vnd.ms-excel.sheet.binary.macroenabled.12":                     "xlsb",
		"application/vnd.ms-excel":                                                  "xls",
		"application/vnd.oasis.opendocument.spreadsheet":                            "ods",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
		"application/vnd.ms-powerpoint.presentation.macroenabled.12":                "pptm",
		"application/vnd.openxmlformats-officedocument.presentationml.slideshow":    "ppsx",
		"application/vnd.ms-powerpoint.slideshow.macroenabled.12":                   "ppsm",
		"application/vnd.openxmlformats-officedocument.presentationml.template":     "potx",
		"application/vnd.ms-powerpoint.template.macroenabled.12":                    "potm",
		"application/vnd.sqlite3":                                                   "sqlite",
		"application/x-sqlite3":                                                     "sqlite",
	}
)

// IsValidDocumentList 校验文档引用列表是否满足数量（1..16）、ID 格式、名称长度与总大小（≤64MiB）红线。
func IsValidDocumentList(docs []DocumentRef) bool {
	if len(docs) == 0 || len(docs) > MaxDocuments {
		return false
	}
	total := 0
	for _, d := range docs {
		nameRunes := utf8.RuneCountInString(d.Name)
		if !docIDPattern.MatchString(d.ID) || nameRunes == 0 || nameRunes > 240 || d.Bytes <= 0 || d.Bytes > MaxDocumentBytes {
			return false
		}
		total += d.Bytes
		if total > MaxDocumentBytes {
			return false
		}
	}
	return true
}

// DocumentStore 管理 <dataDir>/documents/<sha256(sessionID)>/<sha256(bytes)>.<ext> 中的嵌入文档只读快照。
// 只落盘服务端直接返回的嵌入二进制内容，绝不发起任何外链下载。
type DocumentStore struct {
	root    string
	mu      sync.Mutex
	touched map[string]bool
}

// NewDocumentStore 创建嵌入文档快照存储实例。
func NewDocumentStore(root string) *DocumentStore {
	return &DocumentStore{
		root:    strings.TrimSpace(root),
		touched: make(map[string]bool),
	}
}

func (s *DocumentStore) sessionDir(sessionID string) (string, error) {
	if s == nil || s.root == "" {
		return "", errors.New("mcp documents: store root is empty")
	}
	if sessionID == "" || len(sessionID) > 256 {
		return "", errors.New("mcp documents: invalid session id")
	}
	sum := sha256.Sum256([]byte(sessionID))
	return filepath.Join(s.root, hex.EncodeToString(sum[:])), nil
}

// Save 验证扩展名/MIME 与 Base64 字节上限，解码后经 SaveBytes 原子落盘至当前会话隔离目录。
// 非支持文档格式或超限时返回 (nil, nil) 表示跳过而非错误。
func (s *DocumentStore) Save(sessionID, uri, mime, blob string) (*DocumentRef, error) {
	if s == nil || s.root == "" || blob == "" {
		return nil, nil
	}
	if resolveDocumentName(uri, mime) == "" {
		return nil, nil
	}
	maxB64Len := ((MaxDocumentBytes + 2) / 3) * 4
	if len(blob) > maxB64Len || len(blob)%4 != 0 || !isStrictBase64(blob) {
		return nil, nil
	}
	data, err := base64.StdEncoding.DecodeString(blob)
	if err != nil || len(data) == 0 || len(data) > MaxDocumentBytes {
		return nil, nil
	}
	return s.SaveBytes(sessionID, data, mime, uri)
}

// SaveBytes 直接将已解码的原始二进制文档以临时文件原子 rename 落盘至当前会话隔离目录（0600），
// 避免二进制资源二次 Base64 编解码带来的内存峰值，同时杜绝并发读看到半截写入文件。
func (s *DocumentStore) SaveBytes(sessionID string, data []byte, mime, name string) (*DocumentRef, error) {
	if s == nil || s.root == "" || len(data) == 0 || len(data) > MaxDocumentBytes {
		return nil, nil
	}
	resolved := resolveDocumentName(name, mime)
	if resolved == "" {
		return nil, nil
	}
	dot := strings.LastIndexByte(resolved, '.')
	if dot < 0 {
		return nil, nil
	}
	ext := strings.ToLower(resolved[dot+1:])
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:]) + "." + ext
	if !docIDPattern.MatchString(id) {
		return nil, nil
	}

	dir, err := s.sessionDir(sessionID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.touched[dir] = true
	s.mu.Unlock()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("mcp documents: mkdir: %w", err)
	}
	target := filepath.Join(dir, id)
	if info, serr := os.Lstat(target); serr == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		return &DocumentRef{ID: id, Name: resolved, Bytes: len(data)}, nil
	}
	if err := writeDocAtomic(dir, target, data); err != nil {
		return nil, err
	}
	return &DocumentRef{ID: id, Name: resolved, Bytes: len(data)}, nil
}

func writeDocAtomic(dir, target string, data []byte) error {
	var randBuf [6]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return fmt.Errorf("mcp documents: rand tmp name: %w", err)
	}
	tmp := filepath.Join(dir, ".tmp-"+hex.EncodeToString(randBuf[:]))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("mcp documents: create tmp: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close() // 异常提前退出时关闭临时文件描述符
		}
		_ = os.Remove(tmp) // 清理未成功 rename 的临时文件，成功 rename 后忽略 ErrNotExist
	}()
	if _, werr := f.Write(data); werr != nil {
		return fmt.Errorf("mcp documents: write body: %w", werr)
	}
	if serr := f.Sync(); serr != nil {
		return fmt.Errorf("mcp documents: sync: %w", serr)
	}
	if cerr := f.Close(); cerr != nil {
		return fmt.Errorf("mcp documents: close: %w", cerr)
	}
	closed = true
	if cherr := os.Chmod(tmp, 0o600); cherr != nil {
		return fmt.Errorf("mcp documents: chmod: %w", cherr)
	}
	if rerr := os.Rename(tmp, target); rerr != nil {
		// 内容寻址快照若已被并发写入就绪，直接复用目标文件。
		if info, serr := os.Lstat(target); serr == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
			return nil
		}
		return fmt.Errorf("mcp documents: rename: %w", rerr)
	}
	return nil
}

// Read 安全读取指定会话与文档 ID 的快照字节：严格校验 ID 正则、拒绝符号链接、限制 64MiB 并重算 SHA-256 防篡改。
func (s *DocumentStore) Read(ctx context.Context, sessionID, docID string) ([]byte, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !docIDPattern.MatchString(docID) {
		return nil, errors.New("mcp documents: invalid document id")
	}
	dir, err := s.sessionDir(sessionID)
	if err != nil {
		return nil, err
	}
	if info, lerr := os.Lstat(dir); lerr != nil {
		return nil, lerr
	} else if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("mcp documents: session dir is not a safe directory")
	}

	target := filepath.Join(dir, docID)
	info, err := os.Lstat(target)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("mcp documents: target is symlink or non-regular file")
	}
	if info.Size() <= 0 || info.Size() > MaxDocumentBytes {
		return nil, errors.New("mcp documents: invalid document size")
	}

	f, err := os.Open(target)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // 只读快照文件关闭失败不影响已校验字节结果

	hasher := sha256.New()
	buf := make([]byte, 256*1024)
	out := make([]byte, 0, info.Size())
	for {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			if len(out)+n > MaxDocumentBytes {
				return nil, errors.New("mcp documents: snapshot exceeds 64 MiB")
			}
			chunk := buf[:n]
			_, _ = hasher.Write(chunk) // sha256.Hash.Write 按标准库契约永不返回非 nil 错误
			out = append(out, chunk...)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}
	expectedHash := strings.SplitN(docID, ".", 2)[0]
	if hex.EncodeToString(hasher.Sum(nil)) != expectedHash {
		return nil, errors.New("mcp documents: snapshot hash mismatch")
	}
	return out, nil
}

// BuildPreviewRequest 构造绑定当前文档存储与会话隔离读取回调的 DocumentPreviewRequest。
func (s *DocumentStore) BuildPreviewRequest(sessionID string, doc DocumentRef) DocumentPreviewRequest {
	return DocumentPreviewRequest{
		SessionID: sessionID,
		Document:  doc,
		Identity:  sessionID + ":" + doc.ID,
		ReadBytes: func(ctx context.Context) ([]byte, error) {
			return s.Read(ctx, sessionID, doc.ID)
		},
	}
}

// Remove 删除指定会话的全部嵌入文档快照目录。
func (s *DocumentStore) Remove(sessionID string) error {
	dir, err := s.sessionDir(sessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.touched, dir)
	s.mu.Unlock()
	if rerr := os.RemoveAll(dir); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		return rerr
	}
	return nil
}

// KeepOnly 清理不在存活会话清单中的孤儿文档快照目录。
func (s *DocumentStore) KeepOnly(liveSessions []string) error {
	if s == nil || s.root == "" {
		return nil
	}
	kept := make(map[string]bool)
	s.mu.Lock()
	for dir := range s.touched {
		kept[dir] = true
	}
	s.mu.Unlock()
	for _, sid := range liveSessions {
		if dir, err := s.sessionDir(sid); err == nil {
			kept[dir] = true
		}
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var errs []error
	for _, e := range entries {
		full := filepath.Join(s.root, e.Name())
		if !kept[full] {
			if rerr := os.RemoveAll(full); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				errs = append(errs, rerr)
			}
		}
	}
	return errors.Join(errs...)
}

func resolveDocumentName(rawURI, mime string) string {
	pathPart := rawURI
	if idx := strings.IndexAny(pathPart, "?#"); idx >= 0 {
		pathPart = pathPart[:idx]
	}
	decoded, err := url.PathUnescape(pathPart)
	if err != nil {
		return ""
	}
	base := decoded
	if idx := strings.LastIndexAny(base, `/\`); idx >= 0 {
		base = base[idx+1:]
	}
	base = ctrlCharsRe.ReplaceAllString(base, "")
	runes := []rune(base)
	if len(runes) > 230 {
		base = string(runes[len(runes)-230:])
	}
	if docExtPattern.MatchString(strings.ToLower(base)) {
		return base
	}
	cleanMime := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	if ext, ok := mimeExtensions[cleanMime]; ok {
		if base == "" {
			base = "document"
		}
		return base + "." + ext
	}
	return ""
}

func isStrictBase64(s string) bool {
	n := len(s)
	if n == 0 || n%4 != 0 {
		return false
	}
	pad := 0
	if s[n-1] == '=' {
		pad++
		if n >= 2 && s[n-2] == '=' {
			pad++
		}
	}
	limit := n - pad
	for i := 0; i < limit; i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/') {
			return false
		}
	}
	return true
}
