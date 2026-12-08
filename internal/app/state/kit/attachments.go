// attachments.go 提供对齐 Electron 版的附件门类识别、二进制嗅探、占位名编号、图标映射与模型提示词格式化纯函数。
// 本文件不依赖 internal/app/state，供 desktop/media、chat/composer 与 shell 零环复用。
package kit

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// AttachmentKind 标识附件的 13 种语义门类（与 Electron file-kind.ts 一一对应）。
type AttachmentKind string

const (
	AttachmentKindImage      AttachmentKind = "image"
	AttachmentKindVideo      AttachmentKind = "video"
	AttachmentKindAudio      AttachmentKind = "audio"
	AttachmentKindPDF        AttachmentKind = "pdf"
	AttachmentKindWord       AttachmentKind = "word"
	AttachmentKindExcel      AttachmentKind = "excel"
	AttachmentKindPowerPoint AttachmentKind = "powerpoint"
	AttachmentKindArchive    AttachmentKind = "archive"
	AttachmentKindDesign     AttachmentKind = "design"
	AttachmentKindFont       AttachmentKind = "font"
	AttachmentKindBinary     AttachmentKind = "binary"
	AttachmentKindText       AttachmentKind = "text"
	AttachmentKindFolder     AttachmentKind = "folder"
)

// MaxAttachmentBatchCount 限制单次拖入或文件选择批量附加的最大文件数（对齐 Electron MAX_FILES）。
const MaxAttachmentBatchCount = 8

var attachmentKindByExt = map[string]AttachmentKind{
	"png": AttachmentKindImage, "jpg": AttachmentKindImage, "jpeg": AttachmentKindImage,
	"gif": AttachmentKindImage, "webp": AttachmentKindImage, "bmp": AttachmentKindImage,
	"svg": AttachmentKindImage, "avif": AttachmentKindImage, "heic": AttachmentKindImage,
	"ico": AttachmentKindImage, "tiff": AttachmentKindImage, "tif": AttachmentKindImage,

	"mp4": AttachmentKindVideo, "mov": AttachmentKindVideo, "avi": AttachmentKindVideo,
	"mkv": AttachmentKindVideo, "webm": AttachmentKindVideo, "flv": AttachmentKindVideo,
	"wmv": AttachmentKindVideo, "m4v": AttachmentKindVideo, "mpeg": AttachmentKindVideo,
	"mpg": AttachmentKindVideo,

	"mp3": AttachmentKindAudio, "wav": AttachmentKindAudio, "flac": AttachmentKindAudio,
	"aac": AttachmentKindAudio, "ogg": AttachmentKindAudio, "m4a": AttachmentKindAudio,
	"wma": AttachmentKindAudio, "opus": AttachmentKindAudio, "aiff": AttachmentKindAudio,

	"pdf": AttachmentKindPDF,

	"doc": AttachmentKindWord, "docx": AttachmentKindWord, "rtf": AttachmentKindWord,
	"odt": AttachmentKindWord, "pages": AttachmentKindWord,

	"xls": AttachmentKindExcel, "xlsx": AttachmentKindExcel, "xlsm": AttachmentKindExcel,
	"xlsb": AttachmentKindExcel, "ods": AttachmentKindExcel, "numbers": AttachmentKindExcel,
	"csv": AttachmentKindExcel, "tsv": AttachmentKindExcel,

	"ppt": AttachmentKindPowerPoint, "pptx": AttachmentKindPowerPoint,
	"odp": AttachmentKindPowerPoint, "key": AttachmentKindPowerPoint,

	"zip": AttachmentKindArchive, "rar": AttachmentKindArchive, "7z": AttachmentKindArchive,
	"tar": AttachmentKindArchive, "gz": AttachmentKindArchive, "bz2": AttachmentKindArchive,
	"xz": AttachmentKindArchive, "dmg": AttachmentKindArchive, "iso": AttachmentKindArchive,
	"jar": AttachmentKindArchive, "war": AttachmentKindArchive,

	"ttf": AttachmentKindFont, "otf": AttachmentKindFont, "woff": AttachmentKindFont,
	"woff2": AttachmentKindFont, "eot": AttachmentKindFont,

	"exe": AttachmentKindBinary, "dll": AttachmentKindBinary, "so": AttachmentKindBinary,
	"dylib": AttachmentKindBinary, "bin": AttachmentKindBinary, "node": AttachmentKindBinary,
	"class": AttachmentKindBinary, "pyc": AttachmentKindBinary, "wasm": AttachmentKindBinary,
	"db": AttachmentKindBinary, "sqlite": AttachmentKindBinary, "sqlite3": AttachmentKindBinary,

	"psd": AttachmentKindDesign, "ai": AttachmentKindDesign, "sketch": AttachmentKindDesign,
	"fig": AttachmentKindDesign, "xd": AttachmentKindDesign, "afdesign": AttachmentKindDesign,
	"blend": AttachmentKindDesign,
}

var placeholderStemRE = regexp.MustCompile(`(?i)^(image|photo|picture|screenshot|screen[\s_-]?shot|clipboard|pasted[\s_-]?image|untitled)([\s_-]*\(?\d+\)?)?$`)

func lowerExtNoDot(name string) string {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(name)))
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot >= len(base)-1 {
		return ""
	}
	return base[dot+1:]
}

// DetectAttachmentKind 先按扩展名、再按 MIME 推断附件门类；无法识别的默认视为文本（读取前仍会经 LooksBinary 复核）。
func DetectAttachmentKind(name, mimeType string) AttachmentKind {
	if kind, ok := attachmentKindByExt[lowerExtNoDot(name)]; ok {
		return kind
	}
	mime := strings.ToLower(strings.TrimSpace(mimeType))
	switch {
	case strings.HasPrefix(mime, "image/"):
		return AttachmentKindImage
	case strings.HasPrefix(mime, "video/"):
		return AttachmentKindVideo
	case strings.HasPrefix(mime, "audio/"):
		return AttachmentKindAudio
	case strings.HasPrefix(mime, "font/"):
		return AttachmentKindFont
	case mime == "application/pdf":
		return AttachmentKindPDF
	case strings.Contains(mime, "wordprocessing") || mime == "application/msword":
		return AttachmentKindWord
	case strings.Contains(mime, "spreadsheet") || mime == "application/vnd.ms-excel":
		return AttachmentKindExcel
	case strings.Contains(mime, "presentation") || mime == "application/vnd.ms-powerpoint":
		return AttachmentKindPowerPoint
	case strings.Contains(mime, "zip") || strings.Contains(mime, "compressed") || strings.Contains(mime, "tar"):
		return AttachmentKindArchive
	case strings.HasPrefix(mime, "text/") || strings.Contains(mime, "json") || strings.Contains(mime, "xml") || strings.Contains(mime, "javascript"):
		return AttachmentKindText
	default:
		return AttachmentKindText
	}
}

// IsReadableAsText 判断某附件门类是否可直接按 UTF-8 文本读取进提示词（csv/tsv 图标属表格但内容可读）。
func IsReadableAsText(kind AttachmentKind, name string) bool {
	if kind == AttachmentKindText {
		return true
	}
	ext := lowerExtNoDot(name)
	return ext == "csv" || ext == "tsv"
}

// LooksBinary 抽样检查前 8 KiB：出现 NUL 字节或非法 C0 控制字符占比 > 5% 时判定为二进制。
func LooksBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	suspicious := 0
	for _, b := range sample {
		if b == 0 {
			return true
		}
		if b < 0x09 || (b > 0x0d && b < 0x20) {
			suspicious++
		}
	}
	return float64(suspicious)/float64(len(sample)) > 0.05
}

// IsPlaceholderFileName 判断文件名是否属于无辨识度占位名（如 image.png、screenshot、剪贴板图片等）。
func IsPlaceholderFileName(name, clipboardBase string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	stem := trimmed
	if dot := strings.LastIndexByte(trimmed, '.'); dot > 0 {
		stem = trimmed[:dot]
	}
	if clipboardBase != "" && (trimmed == clipboardBase || stem == clipboardBase) {
		return true
	}
	return placeholderStemRE.MatchString(stem)
}

// AttachmentKindLabel 返回门类的本地化展示名称。
func AttachmentKindLabel(m locales.Messages, kind AttachmentKind) string {
	switch kind {
	case AttachmentKindImage:
		return m.FileKindImage()
	case AttachmentKindVideo:
		return m.FileKindVideo()
	case AttachmentKindAudio:
		return m.FileKindAudio()
	case AttachmentKindPDF:
		return m.FileKindPdf()
	case AttachmentKindWord:
		return m.FileKindWord()
	case AttachmentKindExcel:
		return m.FileKindSpreadsheet()
	case AttachmentKindPowerPoint:
		return m.FileKindSlides()
	case AttachmentKindArchive:
		return m.FileKindArchive()
	case AttachmentKindDesign:
		return m.FileKindDesign()
	case AttachmentKindFont:
		return m.FileKindFont()
	case AttachmentKindBinary:
		return m.FileKindBinary()
	case AttachmentKindFolder:
		return m.FileKindFolder()
	default:
		return m.FileKindText()
	}
}

// AttachmentDisplayName 计算附件在正文内联芯片里的展示名：
// 图片一律按同门类序号称呼（图片 1 / Image 1），无意义占位名同样让位给序号，其余本地文件保留原名。
func AttachmentDisplayName(name string, kind AttachmentKind, kindIndex int, m locales.Messages) string {
	if kindIndex < 1 {
		kindIndex = 1
	}
	if kind == AttachmentKindImage || IsPlaceholderFileName(name, m.AttachClipboardName()) {
		return fmt.Sprintf("%s %d", AttachmentKindLabel(m, kind), kindIndex)
	}
	return name
}

// AttachmentIconAndColor 返回正文芯片前缀图标与语义颜色：
// 源代码/配置扩展名优先使用精确代码图标色，其余按 Electron 13 种门类约定色呈现。
func AttachmentIconAndColor(name string, kind AttachmentKind, p theme.Palette) (*ui.SVG, s.Color) {
	if kind == AttachmentKindFolder {
		return icons.Folder, theme.FolderIconColor(p.DarkMix)
	}
	if kind == AttachmentKindText {
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rs", ".css", ".scss", ".less", ".html", ".htm", ".xml":
			return icons.FileCode, theme.FileExtColor(ext, p)
		case ".json", ".jsonc", ".yaml", ".yml", ".toml":
			return icons.FileJson, theme.FileExtColor(ext, p)
		case ".sh", ".bash", ".zsh":
			return icons.Terminal, theme.FileExtColor(ext, p)
		case ".md", ".mdx", ".txt":
			return icons.FileText, theme.FileExtColor(ext, p)
		}
		return icons.File, theme.AttachmentKindColor(string(kind), p)
	}
	col := theme.AttachmentKindColor(string(kind), p)
	switch kind {
	case AttachmentKindImage:
		return icons.Image, col
	case AttachmentKindVideo:
		return icons.Film, col
	case AttachmentKindAudio:
		return icons.Music, col
	case AttachmentKindPDF, AttachmentKindWord:
		return icons.FileText, col
	case AttachmentKindExcel:
		return icons.FileSpreadsheet, col
	case AttachmentKindPowerPoint:
		return icons.Presentation, col
	case AttachmentKindArchive:
		return icons.FileArchive, col
	case AttachmentKindDesign:
		return icons.Palette, col
	case AttachmentKindFont:
		return icons.FileType, col
	case AttachmentKindBinary:
		return icons.Binary, col
	default:
		return icons.File, col
	}
}

// FormatAttachmentFolderPrompt 生成发给模型的文件夹路径提示块（固定英文，不随界面语言改变）。
func FormatAttachmentFolderPrompt(name, path string) string {
	return fmt.Sprintf("[Attached folder: %s — folder at %s; contents not included, read it with your tools if needed]", name, strconv.Quote(path))
}

// FormatAttachmentBodilessStub 生成发给模型的无内容二进制/大文件提示块（固定英文，不随界面语言改变）。
func FormatAttachmentBodilessStub(name, mimeType, path string) string {
	var b strings.Builder
	b.WriteString("[Attached file: ")
	b.WriteString(name)
	if mime := strings.TrimSpace(mimeType); mime != "" {
		b.WriteString(" (")
		b.WriteString(mime)
		b.WriteString(")")
	}
	if clean := strings.TrimSpace(path); clean != "" {
		b.WriteString(" (at ")
		b.WriteString(strconv.Quote(clean))
		b.WriteString(")")
	}
	b.WriteString(" — contents not included]")
	return b.String()
}

// SentBubbleCache 按消息原始内容、附件元数据与语言缓存用户气泡的解析结果，
// 避免流式输出或滚动期间每帧重复剥离大附件正文、扫描 bodiless 标记与切分内联芯片。
type SentBubbleCache struct {
	rawText     string
	displayText string
	locale      string
	images      []llm.Content
	fileRefs    []llm.FileAttachment
	valid       bool

	Spoken   string
	Files    []SentAttachment
	Segments []SentTextSegment
	HasChips bool
}

// Ensure 在输入或语言未变时直接复用缓存，变化时重新计算正文、附件清单与内联芯片切分结果。
func (c *SentBubbleCache) Ensure(rawText, displayText string, images []llm.Content, fileRefs []llm.FileAttachment, locale string, m locales.Messages) {
	if c.valid &&
		c.rawText == rawText &&
		c.displayText == displayText &&
		c.locale == locale &&
		sameImageAttachments(c.images, images) &&
		slices.Equal(c.fileRefs, fileRefs) {
		return
	}
	c.rawText = rawText
	c.displayText = displayText
	c.locale = locale
	c.images = append(c.images[:0], images...)
	c.fileRefs = append(c.fileRefs[:0], fileRefs...)
	c.Spoken = UserSpokenText(rawText, displayText)
	c.Files = ResolveSentAttachments(images, fileRefs, rawText, m)
	c.Segments, c.HasChips = SplitUserBubbleText(c.Spoken, c.Files)
	c.valid = true
}

func sameImageAttachments(a, b []llm.Content) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Label != b[i].Label || a[i].Path != b[i].Path || a[i].SourcePath != b[i].SourcePath {
			return false
		}
	}
	return true
}

// InlineQuoteSlot 描述待展开的一条行内引文占位标识与正文。
type InlineQuoteSlot struct {
	Token string
	Text  string
}

// ExpandInlineQuoteSlots 将正文中的【quote:<id>】占位符原位展开为 Markdown 引用块，并返回未在正文中出现的槽位索引。
func ExpandInlineQuoteSlots(text string, slots []InlineQuoteSlot) (string, []int) {
	if len(slots) == 0 {
		return strings.TrimSpace(text), nil
	}
	chips := make([]richinput.InlineChip, 0, len(slots))
	idxByToken := make(map[string]int, len(slots))
	allUnplaced := make([]int, len(slots))
	for i, slot := range slots {
		allUnplaced[i] = i
		if slot.Token != "" {
			chips = append(chips, richinput.InlineChip{ID: slot.Token, Token: slot.Token})
			idxByToken[slot.Token] = i
		}
	}
	if len(chips) == 0 || !strings.Contains(text, "【") {
		return strings.TrimSpace(text), allUnplaced
	}
	hits := richinput.ScanChipPlaceholders(text, chips)
	if len(hits) == 0 {
		return strings.TrimSpace(text), allUnplaced
	}
	placed := make([]bool, len(slots))
	var blocks []string
	cursor := 0
	for _, hit := range hits {
		if before := strings.TrimSpace(text[cursor:hit.Start]); before != "" {
			blocks = append(blocks, before)
		}
		if idx, ok := idxByToken[hit.Chip.ID]; ok {
			placed[idx] = true
			if q := strings.TrimSpace(slots[idx].Text); q != "" {
				blocks = append(blocks, "> "+strings.ReplaceAll(q, "\n", "\n> "))
			}
		}
		cursor = hit.End
	}
	if tail := strings.TrimSpace(text[cursor:]); tail != "" {
		blocks = append(blocks, tail)
	}
	var unplaced []int
	for i := range slots {
		if !placed[i] {
			unplaced = append(unplaced, i)
		}
	}
	return strings.Join(blocks, "\n\n"), unplaced
}
