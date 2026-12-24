// tools.go 负责注册内置工具集，并提供参数别名规范化、scratch:// 映射、BOM/CRLF 保真、写前串行队列与统一读写审批。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

const (
	maxToolOutputBytes = 24 * 1024
	defaultBashTimeout = 30 * time.Second
	maxBashTimeout     = 120 * time.Second
)

// defaultSkipDirs 为非 Git 或回落目录遍历时默认跳过的构建与缓存目录（16 项）。
var defaultSkipDirs = map[string]bool{
	".git": true, "node_modules": true, ".build": true, ".next": true,
	"dist": true, "build": true, "target": true, "out": true,
	".cache": true, ".venv": true, "venv": true, "__pycache__": true,
	".tox": true, ".mypy_cache": true, ".pytest_cache": true, "coverage": true,
}

// RegisterBuiltins 向 agent.Registry 注册全部基础内置工具。
func RegisterBuiltins(reg *agent.Registry) {
	reg.RegisterTool(readTool{})
	reg.RegisterTool(writeTool{})
	reg.RegisterTool(editTool{})
	reg.RegisterTool(lsTool{})
	reg.RegisterTool(globTool{})
	reg.RegisterTool(grepTool{})
	reg.RegisterTool(bashTool{})
	reg.RegisterTool(recallTool{})
	reg.RegisterTool(todoWriteTool{})
	reg.RegisterTool(askUserTool{})
	reg.RegisterTool(submitPlanTool{})
}

func truncateOutput(s string) string {
	if len(s) <= maxToolOutputBytes {
		return s
	}
	head := trimUTF8Prefix(s, maxToolOutputBytes*2/3)
	tail := trimUTF8Suffix(s, maxToolOutputBytes/3)
	omitted := len(s) - len(head) - len(tail)
	if omitted <= 0 {
		return s
	}
	return head + fmt.Sprintf("\n\n…（输出过长，中间已省略 %d 字节）…\n\n", omitted) + tail
}

// trimUTF8Prefix 在不超过 maxBytes 字节的前提下回退到合法完整 UTF-8 rune 边界（同时剔除末尾已截断的不完整多字节残片）。
func trimUTF8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	i := min(len(s), maxBytes)
	for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	// 若调用方已提前按字节截断了 s（如缓冲上限），末尾可能残留 1–3 字节不完整多字节头，逐字节回退至完整 rune。
	for trimmed := 0; trimmed < 4 && i > 0; trimmed++ {
		r, size := utf8.DecodeLastRuneInString(s[:i])
		if r != utf8.RuneError || size != 1 {
			break
		}
		// 若原字节本来就是单字节非法值（<0x80 不可能，≥0x80 且未形成合法 rune），回退剥除残片。
		i--
	}
	return s[:i]
}

// trimUTF8Suffix 在不超过 maxBytes 字节的前提下前进到合法 UTF-8 rune 边界。
func trimUTF8Suffix(s string, maxBytes int) string {
	if len(s) <= maxBytes || maxBytes <= 0 {
		if maxBytes <= 0 {
			return ""
		}
		return s
	}
	i := len(s) - maxBytes
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

// cappedBuffer 为外部命令 stderr 提供硬上限缓冲，防止海量错误输出 OOM。
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

// Write 实现 io.Writer，在达到 limit 字节上限前写入内存缓冲并丢弃超出字节同时置位 truncated。
func (c *cappedBuffer) Write(p []byte) (int, error) {
	if remain := c.limit - c.buf.Len(); remain > 0 {
		if len(p) > remain {
			c.buf.Write(p[:remain])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

// String 返回当前缓冲中已保存的字符串内容。
func (c *cappedBuffer) String() string { return c.buf.String() }

// textLayout 记录文件原有的 UTF-8 BOM 与行尾符（LF / CRLF），写回时无损保真。
type textLayout struct {
	hasBOM bool
	eol    string
}

func decodeTextLayout(raw []byte) (string, textLayout) {
	layout := textLayout{eol: "\n"}
	data := raw
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		layout.hasBOM = true
		data = data[3:]
	}
	crlfCount := bytes.Count(data, []byte("\r\n"))
	lfCount := bytes.Count(data, []byte("\n"))
	if crlfCount > 0 && crlfCount*2 >= lfCount {
		layout.eol = "\r\n"
	}
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	return norm, layout
}

func encodeTextLayout(norm string, layout textLayout) []byte {
	s := strings.ReplaceAll(norm, "\r\n", "\n")
	if layout.eol == "\r\n" {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	if layout.hasBOM {
		return append([]byte{0xEF, 0xBB, 0xBF}, []byte(s)...)
	}
	return []byte(s)
}

// fileWriteLocks 按规范化文件路径提供单文件写前串行锁，避免同一文件的并发写/改互相踩踏。
var (
	fileWriteLocksMu sync.Mutex
	fileWriteLocks   = map[string]*sync.Mutex{}
)

func lockFileWritePath(absPath string) func() {
	key := workspace.Canonical(absPath)
	fileWriteLocksMu.Lock()
	mu, ok := fileWriteLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		fileWriteLocks[key] = mu
	}
	fileWriteLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// rejectVirtualMediaURI 拦截误将受管图片虚拟句柄 media:// 传给本地文件工具的调用，返回明确纠偏说明。
func rejectVirtualMediaURI(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(trimmed), "media://") {
		return nil
	}
	return fmt.Errorf("%s 是仅供 image_generate 工具使用的内部图片句柄，不是本地文件或可浏览目录；生成图片已直接展示在对话图片卡片中，无需用文件工具查找或读取。", trimmed)
}

// resolveScratchURI 将 scratch://... 路径映射为当前会话的真实临时目录磁盘路径（防路径穿越）。
func resolveScratchURI(tc *agent.ToolContext, raw string) (string, error) {
	if err := rejectVirtualMediaURI(raw); err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "scratch://") {
		return raw, nil
	}
	if tc == nil || len(tc.Scope.ScratchDirs) == 0 {
		return "", fmt.Errorf("当前会话未配置 scratch 临时目录，无法解析 %s", trimmed)
	}
	rel := strings.TrimPrefix(trimmed, "scratch://")
	rel = strings.TrimLeft(rel, "/")
	base := tc.Scope.ScratchDirs[0]
	target := filepath.Clean(filepath.Join(base, filepath.FromSlash(rel)))
	if !workspace.WithinOrIs(base, target) {
		return "", fmt.Errorf("scratch:// 路径越界：%s", trimmed)
	}
	return target, nil
}

// normalizeReadArgs 兼容模型常见参数别名（file/filePath/charOffset/charLimit）。
func normalizeReadArgs(raw json.RawMessage) json.RawMessage {
	return remapJSONAliases(raw, map[string]string{
		"file":       "path",
		"filePath":   "path",
		"file_path":  "path",
		"charOffset": "char_offset",
		"charLimit":  "char_limit",
	})
}

func normalizePathAlias(raw json.RawMessage) json.RawMessage {
	return remapJSONAliases(raw, map[string]string{
		"file":      "path",
		"filePath":  "path",
		"file_path": "path",
		"dir":       "path",
		"cwd":       "path",
	})
}

func normalizeSearchArgs(raw json.RawMessage) json.RawMessage {
	return remapJSONAliases(raw, map[string]string{
		"query":           "pattern",
		"search":          "pattern",
		"dir":             "path",
		"cwd":             "path",
		"file":            "path",
		"filePath":        "path",
		"caseInsensitive": "case_insensitive",
		"filesOnly":       "files_only",
	})
}

func remapJSONAliases(raw json.RawMessage, aliases map[string]string) json.RawMessage {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
		return raw
	}
	changed := false
	for alias, canon := range aliases {
		if _, exists := m[canon]; !exists {
			if v, ok := m[alias]; ok {
				m[canon] = v
				changed = true
			}
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

// deniedSummary 是被拒那张工具卡上的一句话：「帮我批准」自动拦下时写「已拦下：原因」，其余照旧。
func deniedSummary(blocked bool, reason, fallback string) string {
	if blocked {
		return approval.BlockedSummary(reason)
	}
	return fallback
}

func checkReadApproval(ctx context.Context, tc *agent.ToolContext, toolName, rawPath string) (string, *agent.ToolOutput) {
	for {
		dec := approval.EvaluateRead(tc.Scope, rawPath, approval.PermissionMode(tc.Permission))
		shown := workspace.DisplayPath(tc.Scope.CWD, dec.Path)
		if dec.Denied {
			sum := deniedSummary(dec.Blocked, dec.Reason, locales.ToolSummaryDeniedRead(filepath.Base(shown)))
			return "", &agent.ToolOutput{Content: dec.DenyMessage, IsError: true, Status: "denied", Summary: sum}
		}
		if !dec.NeedAsk {
			return dec.Path, nil
		}
		ok, err := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:     toolName,
			Title:        locales.ToolAskReadTitle(),
			Summary:      shown,
			Reason:       dec.Reason,
			Detail:       dec.Path,
			Subject:      dec.Subject,
			Plugin:       dec.Plugin,
			AllowAlways:  dec.AllowAlways,
			MustAskHuman: dec.MustAskHuman,
			Rejudge:      true,
		})
		if errors.Is(err, agent.ErrPermissionChanged) && ctx.Err() == nil {
			continue // 卡挂着时用户切了档：按新档位从头再判
		}
		if err != nil || !ok {
			status := "denied"
			if ctx.Err() != nil {
				status = "stopped"
			}
			return "", &agent.ToolOutput{Content: "用户拒绝了读取：" + shown, IsError: true, Status: status, Summary: locales.ToolSummaryDeniedRead(filepath.Base(shown))}
		}
		return dec.Path, nil
	}
}

func checkWriteApproval(ctx context.Context, tc *agent.ToolContext, toolName, rawPath, oldText, newText string) (string, *agent.ToolOutput) {
	for {
		dec := approval.EvaluateWrite(tc.Scope, rawPath, approval.PermissionMode(tc.Permission), tc.EffectiveReadOnly)
		shown := workspace.DisplayPath(tc.Scope.CWD, dec.Path)
		if dec.Denied {
			sum := deniedSummary(dec.Blocked, dec.Reason, locales.ToolSummaryDeniedEdit(filepath.Base(shown)))
			return "", &agent.ToolOutput{Content: dec.DenyMessage, IsError: true, Status: "denied", Summary: sum}
		}
		if !dec.NeedAsk {
			return dec.Path, nil
		}
		title := locales.ToolAskEditTitle()
		if toolName == "write" {
			title = locales.ToolAskWriteTitle()
		}
		ok, err := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:     toolName,
			Title:        title,
			Summary:      shown,
			Reason:       dec.Reason,
			Detail:       dec.Path,
			DiffPath:     shown,
			DiffOld:      oldText,
			DiffNew:      newText,
			Subject:      dec.Subject,
			Plugin:       dec.Plugin,
			AllowAlways:  dec.AllowAlways,
			MustAskHuman: dec.MustAskHuman,
			Rejudge:      true,
		})
		if errors.Is(err, agent.ErrPermissionChanged) && ctx.Err() == nil {
			continue // 卡挂着时用户切了档：按新档位从头再判
		}
		if err != nil || !ok {
			status := "denied"
			if ctx.Err() != nil {
				status = "stopped"
			}
			return "", &agent.ToolOutput{Content: "用户拒绝了写入：" + shown, IsError: true, Status: status, Summary: locales.ToolSummaryDeniedEdit(filepath.Base(shown))}
		}
		return dec.Path, nil
	}
}

// isUnmaterializedChatWorkspace 判断目标路径是否恰好指向尚未惰性创建的聊天工作区根目录，
// 以便只读探测工具（ls/glob/grep）零副作用返回空结果而非报错。
func isUnmaterializedChatWorkspace(scope workspace.Scope, abs string, statErr error) bool {
	if !scope.ChatWorkspace || strings.TrimSpace(scope.CWD) == "" || !os.IsNotExist(statErr) {
		return false
	}
	return workspace.SameFilePath(workspace.Canonical(abs), workspace.Canonical(scope.CWD))
}

// rejectEmptyCWDRelativePath 防止在 CWD 为空时用相对路径意外落向只读根目录 `/`。
func rejectEmptyCWDRelativePath(scope workspace.Scope, raw string) string {
	if strings.TrimSpace(scope.CWD) != "" {
		return ""
	}
	p := strings.TrimSpace(raw)
	if p == "" || p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) || filepath.IsAbs(p) {
		return ""
	}
	return "当前会话尚未绑定可写工作目录，无法解析相对路径 " + p + "，请先选择项目或改用绝对路径。"
}
