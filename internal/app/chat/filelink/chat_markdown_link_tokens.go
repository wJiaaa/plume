// chat_markdown_link_tokens.go 为对话 Markdown 文件签提供进程内随机 Nonce 令牌签发与校验，彻底阻断恶意 Markdown 伪造伪协议绕过路径边界。
package filelink

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"plume/internal/app/state/kit/pane"
)

const (
	LocalLinkScheme      = "plume-local://"
	maxMarkdownLinkCache = 2048
)

var (
	mdLinkNonceOnce sync.Once
	mdLinkNonce     string

	mdLinkMu     sync.RWMutex
	mdLinkSeq    uint64
	mdLocalByID  = map[string]pane.WorkspaceFileRef{}
	mdLocalByKey = map[string]string{}
)

func markdownLinkSessionNonce() string {
	mdLinkNonceOnce.Do(func() {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			mdLinkNonce = "plume-fallback-nonce"
			return
		}
		mdLinkNonce = hex.EncodeToString(buf[:])
	})
	return mdLinkNonce
}

// escapeFileURLPath 对 file:// 路径逐段做 URL 转义，保留斜杠与 Windows 盘符冒号，与解析侧 url.PathUnescape 对称。
func EscapeFileURLPath(absPath string) string {
	slashed := filepath.ToSlash(absPath)
	parts := strings.Split(slashed, "/")
	for i, seg := range parts {
		if i == 0 && len(seg) == 2 && seg[1] == ':' {
			continue
		}
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

// encodeFileLinkDest 把工作区内绝对路径编码成对称转义的 file:// 目标链接。
func EncodeFileLinkDest(absPath string, line int) string {
	u := "file://" + EscapeFileURLPath(absPath)
	if line > 0 {
		u += fmt.Sprintf("#L%d", line)
	}
	return u
}

// encodeLocalFileLinkDest 供 CodeLink 编码行内代码本机文件签：工作区内用 file://，工作区外用进程内随机 Nonce 鉴权令牌。
func EncodeLocalFileLinkDest(ref pane.WorkspaceFileRef) string {
	if !ref.External {
		return EncodeFileLinkDest(ref.AbsPath, ref.Line)
	}
	nonce := markdownLinkSessionNonce()
	key := fmt.Sprintf("%s|%d|%d|%v", ref.AbsPath, ref.Line, ref.EndLine, ref.IsDir)
	mdLinkMu.Lock()
	defer mdLinkMu.Unlock()
	if id, ok := mdLocalByKey[key]; ok {
		return LocalLinkScheme + nonce + "/" + id
	}
	if len(mdLocalByID) >= maxMarkdownLinkCache {
		clear(mdLocalByID)
		clear(mdLocalByKey)
	}
	mdLinkSeq++
	id := strconv.FormatUint(mdLinkSeq, 36)
	mdLocalByID[id] = ref
	mdLocalByKey[key] = id
	return LocalLinkScheme + nonce + "/" + id
}

// decodeLocalFileLinkDest 校验随机 Nonce 并还原仅由本进程 CodeLink 签发的工作区外只读文件签。
func decodeLocalFileLinkDest(dest string) (pane.WorkspaceFileRef, bool) {
	if !strings.HasPrefix(dest, LocalLinkScheme) {
		return pane.WorkspaceFileRef{}, false
	}
	rest := strings.TrimPrefix(dest, LocalLinkScheme)
	nonce, id, ok := strings.Cut(rest, "/")
	if !ok || nonce != markdownLinkSessionNonce() || id == "" {
		return pane.WorkspaceFileRef{}, false
	}
	mdLinkMu.RLock()
	ref, exists := mdLocalByID[id]
	mdLinkMu.RUnlock()
	return ref, exists
}
