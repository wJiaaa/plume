// attachments_outgoing.go 负责发送载荷拼装（含文件夹路径与无内容 bodiless 占位）及媒体图片写入系统剪贴板。
package media

import (
	"bytes"
	"errors"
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
