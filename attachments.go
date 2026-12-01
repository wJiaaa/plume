package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
)

const (
	maxImageAttachmentBytes = 10 * 1024 * 1024 // 10 MiB
	maxTextAttachmentBytes  = 512 * 1024       // 512 KiB
)

// pendingAttachment 是输入框上挂着、尚未发出的附件（图片或文本文件）。
type pendingAttachment struct {
	id        string
	name      string
	isImage   bool
	mediaType string
	// 图片已内容寻址落盘在 <dataDir>/session-media/<mediaPath>
	mediaPath string
	// 文本文件内容（发送时拼进用户消息正文）
	textBody string
}

func (a *app) mediaDir() string {
	return filepath.Join(a.dataDir, "session-media")
}

// saveImageAttachment 把图片字节按内容哈希存进 session-media/，返回待发附件。
func (a *app) saveImageAttachment(name string, raw []byte, mediaType string) (pendingAttachment, error) {
	if len(raw) == 0 {
		return pendingAttachment{}, fmt.Errorf("图片内容为空")
	}
	if len(raw) > maxImageAttachmentBytes {
		return pendingAttachment{}, fmt.Errorf("图片超过 10 MiB 上限")
	}
	if mediaType == "" {
		mediaType = detectImageMediaType(raw, name)
	}
	ext := extForImageMediaType(mediaType)
	if ext == "" {
		return pendingAttachment{}, fmt.Errorf("暂不支持的图片格式：%s", mediaType)
	}
	dir := a.mediaDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return pendingAttachment{}, err
	}
	sum := sha256.Sum256(raw)
	filename := hex.EncodeToString(sum[:16]) + ext
	dst := filepath.Join(dir, filename)
	if _, err := os.Stat(dst); err != nil {
		if err := os.WriteFile(dst, raw, 0o600); err != nil {
			return pendingAttachment{}, err
		}
	}
	if name == "" {
		name = "剪贴板图片" + ext
	}
	a.nextAttachmentID++
	return pendingAttachment{
		id:        fmt.Sprintf("att-%d", a.nextAttachmentID),
		name:      name,
		isImage:   true,
		mediaType: mediaType,
		mediaPath: filename,
	}, nil
}

// loadFileAttachment 读取本地文件：图片落盘进 session-media/，UTF-8 文本文件作为文本片段附上。
func (a *app) loadFileAttachment(path string) (pendingAttachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return pendingAttachment{}, err
	}
	if info.IsDir() {
		return pendingAttachment{}, fmt.Errorf("不能直接附加文件夹：%s", filepath.Base(path))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return pendingAttachment{}, err
	}
	name := filepath.Base(path)
	if mt := detectImageMediaType(raw, name); extForImageMediaType(mt) != "" {
		return a.saveImageAttachment(name, raw, mt)
	}
	if len(raw) > maxTextAttachmentBytes {
		return pendingAttachment{}, fmt.Errorf("文本文件 %s 超过 512 KiB 上限", name)
	}
	if !utf8.Valid(raw) {
		return pendingAttachment{}, fmt.Errorf("不支持的二进制文件：%s", name)
	}
	a.nextAttachmentID++
	return pendingAttachment{
		id:       fmt.Sprintf("att-%d", a.nextAttachmentID),
		name:     name,
		isImage:  false,
		textBody: string(raw),
	}, nil
}

// mediaBitmap 读取并缓存 session-media/ 里的位图，避免每帧重复解码。
func (a *app) mediaBitmap(relPath string) *ui.Bitmap {
	if relPath == "" {
		return nil
	}
	if a.mediaBitmaps == nil {
		a.mediaBitmaps = map[string]*ui.Bitmap{}
	}
	if bmp, ok := a.mediaBitmaps[relPath]; ok {
		return bmp
	}
	raw, err := os.ReadFile(filepath.Join(a.mediaDir(), filepath.Base(relPath)))
	if err != nil {
		a.mediaBitmaps[relPath] = nil
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		a.mediaBitmaps[relPath] = nil
		return nil
	}
	a.mediaBitmaps[relPath] = bmp
	return bmp
}

// composeOutgoingPayload 把用户文字、单条引用文本和待发附件整理成最终发给 agent 的文本与图片块。
func composeOutgoingPayload(text, quote string, atts []pendingAttachment) (outText string, images []llm.Content) {
	var quotes []draftQuote
	if q := strings.TrimSpace(quote); q != "" {
		quotes = []draftQuote{{text: q}}
	}
	return composeOutgoingPayloadWithQuotes(text, quotes, atts)
}

// composeOutgoingPayloadWithQuotes 把用户文字、多条对话引用和待发附件整理成最终发给 agent 的文本与图片块。
func composeOutgoingPayloadWithQuotes(text string, quotes []draftQuote, atts []pendingAttachment) (outText string, images []llm.Content) {
	var parts []string
	for _, item := range quotes {
		if q := strings.TrimSpace(item.text); q != "" {
			quoted := "> " + strings.ReplaceAll(q, "\n", "\n> ")
			parts = append(parts, quoted)
		}
	}
	for _, att := range atts {
		if att.isImage {
			images = append(images, llm.Content{
				Type:      "image",
				MediaType: att.mediaType,
				Path:      att.mediaPath,
				Name:      att.name,
			})
			continue
		}
		parts = append(parts, fmt.Sprintf("```text\n// 附件：%s\n%s\n```", att.name, strings.TrimRight(att.textBody, "\n")))
	}
	if t := strings.TrimSpace(text); t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, "\n\n"), images
}

func detectImageMediaType(raw []byte, name string) string {
	sniff := http.DetectContentType(raw)
	if strings.HasPrefix(sniff, "image/") {
		return sniff
	}
	switch strings.ToLower(filepath.Ext(name)) {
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

func extForImageMediaType(mediaType string) string {
	switch strings.ToLower(mediaType) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}
