// attachments_outgoing.go 负责发送载荷拼装（含文件夹路径与无内容 bodiless 占位）及媒体图片写入系统剪贴板。
package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// ComposeOutgoingPayload 把用户文字、单条引用文本和待发附件整理成最终发给 agent 的文本与图片块。
func ComposeOutgoingPayload(text, quote string, atts []state.PendingAttachment) (outText string, images []llm.Content) {
	var quotes []state.DraftQuote
	if q := strings.TrimSpace(quote); q != "" {
		quotes = []state.DraftQuote{{Text: q}}
	}
	return ComposeOutgoingPayloadWithQuotes(text, quotes, atts)
}

// ComposeOutgoingPayloadWithQuotes 把用户文字、多条对话引用和待发附件整理成最终发给 agent 的文本与图片块。
func ComposeOutgoingPayloadWithQuotes(text string, quotes []state.DraftQuote, atts []state.PendingAttachment) (outText string, images []llm.Content) {
	var parts []string
	for _, item := range quotes {
		if q := strings.TrimSpace(item.Text); q != "" {
			quoted := "> " + strings.ReplaceAll(q, "\n", "\n> ")
			parts = append(parts, quoted)
		}
	}
	for _, att := range atts {
		if att.IsImage {
			images = append(images, llm.Content{
				Type:      "image",
				MediaType: att.MediaType,
				Path:      att.MediaPath,
				Name:      att.Name,
			})
			continue
		}
		if att.IsFolder && att.SourcePath != "" {
			parts = append(parts, kit.FormatAttachmentFolderPrompt(att.Name, att.SourcePath))
			continue
		}
		if att.Bodiless || (att.TextBody == "" && att.SourcePath != "") {
			parts = append(parts, kit.FormatAttachmentBodilessStub(att.Name, att.MediaType, att.SourcePath))
			continue
		}
		parts = append(parts, fmt.Sprintf("```text\n// 附件：%s\n%s\n```", att.Name, strings.TrimRight(att.TextBody, "\n")))
	}
	if t := strings.TrimSpace(text); t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, "\n\n"), images
}

// copyMediaImageToClipboard 将 session-media 中的图片转为 PNG 写入系统剪贴板。
func (a *view) copyMediaImageToClipboard(svc ui.Services, relPath string) error {
	if strings.TrimSpace(relPath) == "" {
		return errors.New(locales.AttachImageEmpty())
	}
	fullPath := filepath.Join(a.mediaDir(), filepath.Base(relPath))
	if filepath.IsAbs(relPath) {
		fullPath = filepath.Clean(relPath)
	}
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return err
	}
	pngBytes := raw
	if http.DetectContentType(raw) != "image/png" {
		img, _, decErr := image.Decode(bytes.NewReader(raw))
		if decErr != nil {
			return decErr
		}
		var buf bytes.Buffer
		if encErr := png.Encode(&buf, img); encErr != nil {
			return encErr
		}
		pngBytes = buf.Bytes()
	}
	svc.WriteClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
	return nil
}
