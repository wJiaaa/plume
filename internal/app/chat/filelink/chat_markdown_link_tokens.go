// chat_markdown_link_tokens.go 为对话 Markdown 文件签与同名候选签提供进程内随机 Nonce 令牌签发与校验，彻底阻断恶意 Markdown 伪造伪协议绕过路径边界。
package filelink

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"plume/internal/app/state/kit/pane"
	"plume/internal/core/workspace"
)

const (
	LocalLinkScheme      = "plume-local://"
	candidatesLinkScheme = "plume-candidates://"
	maxMarkdownLinkCache = 2048
)

type signedCandidatesEntry struct {
	cwd        string
	raw        string
	line       int
	candidates []string
}

var (
	mdLinkNonceOnce sync.Once
	mdLinkNonce     string

	mdLinkMu          sync.RWMutex
	mdLinkSeq         uint64
	mdLocalByID       = map[string]pane.WorkspaceFileRef{}
	mdLocalByKey      = map[string]string{}
	mdCandidatesByID  = map[string]signedCandidatesEntry{}
	mdCandidatesByKey = map[string]string{}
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

// encodeCandidatesLinkDest 把多个同名候选编码成仅本进程可解的随机 Nonce 令牌（先强制剔除敏感路径）。
func EncodeCandidatesLinkDest(cwd, raw string, line int, candidates []string) string {
	safe := make([]string, 0, len(candidates))
	for _, c := range candidates {
		canon := workspace.Canonical(c)
		if workspace.IsSecretPath(canon) {
			continue
		}
		if err := workspace.IsSafeLocalPreviewPath(c, nil); err != nil {
			continue
		}
		safe = append(safe, c)
	}
	if len(safe) == 0 {
		return ""
	}
	nonce := markdownLinkSessionNonce()
	key := fmt.Sprintf("%s|%s|%d|%s", cwd, raw, line, strings.Join(safe, "\x00"))
	mdLinkMu.Lock()
	defer mdLinkMu.Unlock()
	if id, ok := mdCandidatesByKey[key]; ok {
		return candidatesLinkScheme + nonce + "/" + id
	}
	if len(mdCandidatesByID) >= maxMarkdownLinkCache {
		clear(mdCandidatesByID)
		clear(mdCandidatesByKey)
	}
	mdLinkSeq++
	id := strconv.FormatUint(mdLinkSeq, 36)
	mdCandidatesByID[id] = signedCandidatesEntry{
		cwd:        cwd,
		raw:        raw,
		line:       line,
		candidates: slices.Clone(safe),
	}
	mdCandidatesByKey[key] = id
	return candidatesLinkScheme + nonce + "/" + id
}

// decodeCandidatesLinkDest 校验随机 Nonce 并还原仅由本进程签发的同名候选列表；伪造的 URL 一律拒绝。
func DecodeCandidatesLinkDest(dest string) (raw string, line int, candidates []string, ok bool) {
	if !strings.HasPrefix(dest, candidatesLinkScheme) {
		return "", 0, nil, false
	}
	rest := strings.TrimPrefix(dest, candidatesLinkScheme)
	nonce, id, found := strings.Cut(rest, "/")
	if !found || nonce != markdownLinkSessionNonce() || id == "" {
		return "", 0, nil, false
	}
	mdLinkMu.RLock()
	entry, exists := mdCandidatesByID[id]
	mdLinkMu.RUnlock()
	if !exists || len(entry.candidates) == 0 {
		return "", 0, nil, false
	}
	return entry.raw, entry.line, slices.Clone(entry.candidates), true
}
