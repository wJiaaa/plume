// tool_read.go 实现全能 read 工具：大纲模式、≤5MB 图片多模态回传与 BMP 提示、文档抽字、长行窗口、大文件流式读、已读持久化与 scheme://。
package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/doctext"
	"plume/internal/infra/locales"
)

const (
	readDefaultLines          = 2000
	readOutputBudgetChars     = 35_400
	readLongLineThreshold     = 2000
	readDefaultCharLimit      = 2000
	readMaxCharLimit          = 30_000
	readMaxImageBytes         = 20 * 1024 * 1024
	readStreamAboveBytes      = 8 * 1024 * 1024
	readOutlineMinLines       = 800
	readOutlineBudgetMinLines = 300
)

var outlineCodeExts = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".py": true, ".rs": true, ".java": true, ".kt": true, ".swift": true, ".c": true, ".cc": true,
	".cpp": true, ".h": true, ".hpp": true, ".cs": true, ".rb": true, ".php": true, ".scala": true,
	".lua": true, ".sh": true, ".bash": true, ".zsh": true, ".vue": true, ".svelte": true,
}

type readTool struct{}

// ReadOnly 返回 true，文件与资源读取属于只读操作。
func (readTool) ReadOnly() bool { return true }

// Meta 返回 read 文件读取工具的元数据。
func (readTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "read", Kind: prompt.ToolKindView, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 read 工具的 JSON Schema 定义。
func (readTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "read",
		Description: "Read text, code, documents (PDF/Office/spreadsheets/archive listings), or images (<=5MB). Supports outline mode, line windows (offset/limit), long-line slicing (char_offset/char_limit), and registered scheme:// URIs (such as scratch:// and artifact://).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":        map[string]any{"type": "string", "description": "Workspace-relative path, absolute path, or registered scheme:// resource URI"},
				"offset":      map[string]any{"type": "integer", "description": "1-based starting line number (default 1)"},
				"limit":       map[string]any{"type": "integer", "description": "Maximum number of lines to read (default 2000)"},
				"char_offset": map[string]any{"type": "integer", "description": "1-based starting character index for slicing very long lines"},
				"char_limit":  map[string]any{"type": "integer", "description": "Maximum characters per long-line window (default 2000, max 30000)"},
			},
			"required": []string{"path"},
		},
	}
}

// Execute 校验访问边界后读取本地文件、图片或虚拟资源协议内容，并按半开行区间切片返回。
func (readTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	rawInput := normalizeReadArgs(input)
	var args struct {
		Path       string `json:"path"`
		Offset     int    `json:"offset"`
		Limit      int    `json:"limit"`
		CharOffset int    `json:"char_offset"`
		CharLimit  int    `json:"char_limit"`
	}
	if err := json.Unmarshal(rawInput, &args); err != nil || strings.TrimSpace(args.Path) == "" {
		return agent.ToolOutput{Content: "缺少有效的 path 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("read")}
	}
	if err := rejectVirtualMediaURI(args.Path); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(strings.TrimSpace(args.Path))}
	}
	// 1. 支持直接只读解析 artifact:// / scratch:// 等已注册资源协议；
	// 可定位到磁盘的 scratch:// 文件复用本地读盘管线，确保图片/PDF/二进制识别与行区间 MarkFileRead 一致。
	var abs, shown string
	scratchRangeRead := false
	if tc != nil && tc.Resources != nil && tc.Resources.CanResolve(args.Path) {
		var scratchAuthErr error
		abs, shown, scratchRangeRead, scratchAuthErr = resolveScratchReadTarget(ctx, tc, args.Path, &args.Offset, &args.Limit)
		if scratchAuthErr != nil {
			return agent.ToolOutput{Content: scratchAuthErr.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(args.Path)}
		}
		if abs == "" {
			res, err := resolveToolResource(ctx, tc, args.Path)
			if err != nil {
				return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(args.Path)}
			}
			text, lineCount := formatResourceSlice(res.Content, res.URL, args.Offset, args.Limit)
			if res.Origin != "" {
				text = resources.WrapOriginResource(res.URL, res.Origin, text)
			}
			return agent.ToolOutput{Content: text, Summary: locales.ToolSummaryReadPathLines(res.URL, lineCount)}
		}
	}

	if abs == "" {
		var denied *agent.ToolOutput
		abs, denied = checkReadApproval(ctx, tc, "read", args.Path)
		if denied != nil {
			return *denied
		}
		shown = workspace.DisplayPath(tc.Scope.CWD, abs)
	}
	info, err := os.Stat(abs)
	if err != nil {
		msg := err.Error()
		if os.IsNotExist(err) {
			if cands := findSameNamedCandidates(tc.Scope.CWD, args.Path); len(cands) > 0 {
				msg += "\n工作区内同名候选文件：\n- " + strings.Join(cands, "\n- ")
			}
		}
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
	}
	if err := validateReadFile(info, shown); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
	}
	ext := strings.ToLower(filepath.Ext(abs))

	// 2. BMP 图片显式提示不支持的图片格式（避免多模态模型报 400 或被误报未知二进制）。
	if ext == ".bmp" {
		return agent.ToolOutput{
			Content: fmt.Sprintf("%s 为不支持的图片格式（BMP），请先转换为 PNG/JPEG/WebP 后再读取。", shown),
			IsError: true,
			Summary: locales.ToolSummaryReadFailed(filepath.Base(abs)),
		}
	}

	// 3. 图片多模态回传：校验真实 magic bytes 与像素上限，优先无损落盘 <DataDir>/media/blobs/ 避免数 MB base64 落库。
	if mt := supportedVisionImageMIME(ext); mt != "" {
		if info.Size() > readMaxImageBytes {
			return agent.ToolOutput{
				Content: fmt.Sprintf("图片 %s 大小 %.2f MB，超过 20 MB 读取上限。", shown, float64(info.Size())/(1024*1024)),
				IsError: true,
				Summary: locales.ToolSummaryReadFailed(filepath.Base(abs)),
			}
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
		}
		detected := detectSupportedImageMagic(raw)
		if detected == "" {
			return agent.ToolOutput{Content: fmt.Sprintf("图片 %s 文件头损坏或并非有效的 PNG/JPEG/GIF/WebP 图像。", shown), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
		}
		if !llm.IsImageDimensionsSafe(raw) {
			return agent.ToolOutput{Content: fmt.Sprintf("图片 %s 分辨率超过安全解码上限（64MP），已拒绝读取以防内存溢出。", shown), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
		}
		MarkFileRead(tc.Scope.DataDir, tc.SessionID, abs, false, false)
		imgBlock := llm.Content{Type: "image", MediaType: detected, Name: filepath.Base(abs)}
		if tc != nil && strings.TrimSpace(tc.Scope.DataDir) != "" {
			if relPath, optMT, _, saveErr := llm.SaveMediaAsset(llm.MediaRoot(tc.Scope.DataDir), filepath.Base(abs), raw, detected); saveErr == nil && relPath != "" {
				imgBlock.MediaType, imgBlock.Path = optMT, relPath
			}
		}
		if imgBlock.Path == "" {
			if optRaw, optMT, _, optErr := llm.OptimizeLocalImageLossless(raw, detected); optErr == nil && len(optRaw) > 0 {
				imgBlock.MediaType, imgBlock.Data = optMT, base64.StdEncoding.EncodeToString(optRaw)
			} else {
				imgBlock.Data = base64.StdEncoding.EncodeToString(raw)
			}
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf("[%s] 图片文件（%s，%d 字节）已作为多模态图片返回。", shown, imgBlock.MediaType, len(raw)),
			Images:  []llm.Content{imgBlock},
			Summary: locales.ToolSummaryReadPathLines(shown, 1),
		}
	}

	// 4. 文档文字层抽字（PDF/DOCX/ODT/PPTX/ODP/XLSX/XLSM/XLSB/ODS/ZIP_LIKE）。
	if doctext.IsExtractableExt(ext) {
		res, err := doctext.Extract(abs)
		if err != nil {
			return agent.ToolOutput{Content: fmt.Sprintf("读取文档 %s 失败：%v", shown, err), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
		}
		if res != nil {
			if note := unreadableDocumentNote(res.Unreadable, shown); note != "" {
				return agent.ToolOutput{Content: note, IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
			}
			MarkFileRead(tc.Scope.DataDir, tc.SessionID, abs, false, false)
			if res.ImageOnly {
				return agent.ToolOutput{
					Content: fmt.Sprintf("[%s has no text layer — it is a scan or an image-only document. Reading it needs OCR.]", shown),
					Summary: locales.ToolSummaryReadPathLines(shown, 0),
				}
			}
			text, lineCount, _ := formatReadContent(res.Text, shown, args.Offset, args.Limit, args.CharOffset, args.CharLimit, false)
			if res.Truncated {
				text += fmt.Sprintf("\n\n[文档抽字已截断至 %d 字符，原文约 %d 字符]", doctext.MaxChars, res.FullLength)
			}
			return agent.ToolOutput{Content: text, Summary: locales.ToolSummaryReadPathLines(shown, lineCount)}
		}
	}

	// 5. >8MiB 大文本流式按行读取，避免整文件进内存。
	if info.Size() > readStreamAboveBytes {
		return readLargeTextStreaming(tc, abs, shown, args.Offset, args.Limit, args.CharOffset, args.CharLimit)
	}

	raw, err := os.ReadFile(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
	}
	if _, msg := classifyUnreadableBytes(raw); msg != "" {
		return agent.ToolOutput{
			Content: msg,
			IsError: true,
			Summary: locales.ToolSummaryBinaryUnreadable(filepath.Base(abs)),
		}
	}
	decoded, _ := decodeTextLayout(raw)
	allowOutline := args.Offset == 0 && args.Limit == 0 && args.CharOffset == 0 && args.CharLimit == 0 && outlineCodeExts[ext]
	text, lineCount, partial := formatReadContent(decoded, shown, args.Offset, args.Limit, args.CharOffset, args.CharLimit, allowOutline)
	markFileRead(tc.Scope.DataDir, tc.SessionID, abs, readFileRecord{IsText: true, Partial: partial || scratchRangeRead}, raw)
	return agent.ToolOutput{
		Content: text,
		Summary: locales.ToolSummaryReadPathLines(shown, lineCount),
	}
}

// unreadableDocumentNote 说明文档为什么没抽出文字；没有这种情况返回空。加密和结构不支持都不能说成扫描件，否则模型会去做 OCR。
func unreadableDocumentNote(reason doctext.UnreadableReason, shown string) string {
	switch reason {
	case doctext.UnreadableEncrypted:
		return fmt.Sprintf("[%s is an encrypted PDF, so its text could not be read here. It is not a scan and does not need OCR. Ask the user for an unprotected copy, or read it with an external tool such as pdftotext if one is installed.]", shown)
	case doctext.UnreadableUnsupported:
		return fmt.Sprintf("[The text of %s could not be read: this PDF stores its content in a form the built-in reader does not support, or the file is damaged. It is not empty and not necessarily a scan. Try an external tool such as pdftotext if one is installed.]", shown)
	}
	return ""
}

func validateReadFile(info os.FileInfo, shown string) error {
	if info.IsDir() {
		return fmt.Errorf("%s 是一个目录，请改用 ls 或 glob 工具查看目录内容。", shown)
	}
	// FIFO、设备和云端占位文件都可能使读盘无限期阻塞。
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s 不是常规文件（%s），无法读取。", shown, info.Mode().Type())
	}
	if isCloudPlaceholderFile(info) {
		return cloudPlaceholderError(shown)
	}
	return nil
}

func cloudPlaceholderError(shown string) error {
	return fmt.Errorf("%s 是尚未下载到本地的云端占位文件（如 iCloud/OneDrive），请先在 Finder 中下载后再读取。", shown)
}

func classifyUnreadableBytes(raw []byte) (kind, msg string) {
	switch {
	case bytes.HasPrefix(raw, []byte{0xfe, 0xff}):
		return "utf16be", "该文件为 UTF-16 Big-Endian 编码，当前文本工具仅支持 UTF-8，请先通过外部命令（如 iconv）转换或询问用户。"
	case bytes.HasPrefix(raw, []byte{0xff, 0xfe}):
		return "utf16le", "该文件为 UTF-16 Little-Endian 编码，当前文本工具仅支持 UTF-8，请先转换为 UTF-8 后再读写。"
	case doctext.LooksBinary(raw):
		return "binary", fmt.Sprintf("二进制文件（%d 字节），无法按文本读取。", len(raw))
	case !utf8.Valid(raw):
		return "legacy_encoding", "该文件不是有效的 UTF-8 文本（可能使用 GBK、Shift-JIS 或 Windows-1252 等传统编码），为避免破坏原有编码，read/edit 已拒绝处理；可用 iconv/python 按原编码读写或询问用户是否转为 UTF-8。"
	}
	return "", ""
}

func readLargeTextStreaming(tc *agent.ToolContext, abs, shown string, offset, limit, charOffset, charLimit int) agent.ToolOutput {
	f, err := os.Open(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
	}
	defer f.Close()
	start := max(1, offset)
	if limit <= 0 {
		limit = readDefaultLines
	}
	// 行长可能超过 Scanner 的 1 MiB 上限，先按文件头区分二进制与 UTF-16。
	reader := bufio.NewReaderSize(f, 8192)
	head, err := reader.Peek(8192)
	if err != nil && err != io.EOF {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
	}
	if kind, msg := classifyUnreadableBytes(head); msg != "" && kind != "legacy_encoding" {
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummaryBinaryUnreadable(filepath.Base(abs))}
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var b strings.Builder
	fmt.Fprintf(&b, "[%s]\n", shown)
	lineNo, shownLines := 0, 0
	totalChars := 0
	for scanner.Scan() {
		lineNo++
		// 采样可能截断多字节字符，UTF-8 必须按完整行验证。
		if !utf8.Valid(scanner.Bytes()) {
			_, msg := classifyUnreadableBytes(scanner.Bytes())
			return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummaryBinaryUnreadable(filepath.Base(abs))}
		}
		if lineNo < start {
			continue
		}
		if shownLines >= limit || totalChars >= readOutputBudgetChars {
			break
		}
		line := strings.TrimRight(scanner.Text(), "\r")
		rendered, _ := formatSingleLineWindow(lineNo, line, charOffset, charLimit)
		b.WriteString(rendered)
		b.WriteByte('\n')
		shownLines++
		totalChars += len(rendered)
	}
	if err := scanner.Err(); err != nil {
		return agent.ToolOutput{Content: fmt.Sprintf("流式读取 %s 失败：%v", shown, err), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
	}
	if shownLines == 0 {
		fmt.Fprintf(&b, "共 %d 行，offset=%d 超出范围。", lineNo, start)
		return agent.ToolOutput{Content: b.String(), Summary: locales.ToolSummaryReadPathLines(shown, 0)}
	}
	fmt.Fprintf(&b, "\n…（大文件流式读取：已显示第 %d–%d 行，可传 offset=%d 续读）", start, start+shownLines-1, start+shownLines)
	MarkFileRead(tc.Scope.DataDir, tc.SessionID, abs, true, true)
	return agent.ToolOutput{Content: b.String(), Summary: locales.ToolSummaryReadPathLines(shown, shownLines)}
}

// shouldUseCodeOutline 仅在代码文件达到 ≥800 行，或 ≥300 行且正文已超出单次输出字符预算时启用结构大纲，
// 因为常规 300–650 行模块化文件单次输出即可完整读完，不应被迫多走一轮大纲与分段重读。
func shouldUseCodeOutline(lines []string, rawLen int) bool {
	return len(lines) >= readOutlineMinLines || (len(lines) >= readOutlineBudgetMinLines && rawLen > readOutputBudgetChars)
}

func formatReadContent(raw, shown string, offset, limit, charOffset, charLimit int, allowOutline bool) (content string, lineCount int, partial bool) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	if allowOutline && shouldUseCodeOutline(lines, len(raw)) {
		if outline, ok := buildCodeOutline(lines, shown); ok {
			return outline, len(lines), true
		}
	}
	start := max(1, offset)
	if limit <= 0 {
		limit = readDefaultLines
	}
	if start > len(lines) {
		return fmt.Sprintf("[%s]\n共 %d 行，offset=%d 超出范围。", shown, len(lines), start), 0, true
	}
	end := min(len(lines), start-1+limit)
	var b strings.Builder
	fmt.Fprintf(&b, "[%s]\n", shown)
	budgetUsed := 0
	actualEnd := start - 1
	budgetCut := false
	anyLineClipped := false
	for i := start - 1; i < end; i++ {
		rendered, clipped := formatSingleLineWindow(i+1, lines[i], charOffset, charLimit)
		if actualEnd > start-1 && budgetUsed+len(rendered) > readOutputBudgetChars {
			budgetCut = true
			break
		}
		if clipped {
			anyLineClipped = true
		}
		b.WriteString(rendered)
		b.WriteByte('\n')
		budgetUsed += len(rendered)
		actualEnd = i + 1
	}
	partial = start > 1 || actualEnd < len(lines) || budgetCut || anyLineClipped
	if start > 1 || actualEnd < len(lines) || budgetCut {
		fmt.Fprintf(&b, "\n…（已显示第 %d–%d 行，共 %d 行；如需续读请传 offset=%d）", start, actualEnd, len(lines), actualEnd+1)
	}
	return b.String(), actualEnd - (start - 1), partial
}

func formatSingleLineWindow(lineNo int, line string, charOffset, charLimit int) (string, bool) {
	runes := []rune(line)
	if len(runes) <= readLongLineThreshold && charOffset <= 1 && charLimit <= 0 {
		return fmt.Sprintf("%4d→%s", lineNo, line), false
	}
	cStart := max(1, charOffset)
	cLim := charLimit
	if cLim <= 0 {
		cLim = readDefaultCharLimit
	}
	if cLim > readMaxCharLimit {
		cLim = readMaxCharLimit
	}
	if cStart-1 >= len(runes) {
		return fmt.Sprintf("%4d→ [行长 %d 字符，char_offset=%d 超出范围]", lineNo, len(runes), cStart), true
	}
	cEnd := min(len(runes), cStart-1+cLim)
	slice := string(runes[cStart-1 : cEnd])
	if cStart > 1 || cEnd < len(runes) {
		return fmt.Sprintf("%4d→%s … [字符 %d–%d / 共 %d，可传 char_offset=%d 续读]", lineNo, slice, cStart, cEnd, len(runes), cEnd+1), true
	}
	return fmt.Sprintf("%4d→%s", lineNo, slice), false
}

func formatResourceSlice(raw, shown string, offset, limit int) (string, int) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	start := max(1, offset)
	if limit <= 0 {
		limit = readDefaultLines
	}
	if start > len(lines) {
		return fmt.Sprintf("%s 共 %d 行，offset=%d 超出范围。", shown, len(lines), start), 0
	}
	end := min(len(lines), start-1+limit)
	var b strings.Builder
	for i := start - 1; i < end; i++ {
		fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
	}
	if end < len(lines) {
		fmt.Fprintf(&b, "\n…（已显示第 %d–%d 行，共 %d 行）", start, end, len(lines))
	}
	return b.String(), end - (start - 1)
}

func supportedVisionImageMIME(ext string) string {
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

func detectSupportedImageMagic(raw []byte) string {
	switch {
	case len(raw) >= 8 && bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "image/png"
	case len(raw) >= 3 && raw[0] == 0xFF && raw[1] == 0xD8 && raw[2] == 0xFF:
		return "image/jpeg"
	case len(raw) >= 6 && (bytes.HasPrefix(raw, []byte("GIF87a")) || bytes.HasPrefix(raw, []byte("GIF89a"))):
		return "image/gif"
	case len(raw) >= 12 && bytes.Equal(raw[:4], []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP")):
		return "image/webp"
	default:
		return ""
	}
}
