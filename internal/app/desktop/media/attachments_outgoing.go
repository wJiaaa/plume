// attachments_outgoing.go 负责发送载荷拼装（含文件夹路径与无内容 bodiless 占位）及媒体图片写入系统剪贴板。
package media

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// ComposeOutgoingPayload 把用户文字、单条引用文本和待发附件整理成最终发给 agent 的文本与图片块。
func ComposeOutgoingPayload(text, quote string, atts []pane.PendingAttachment) (outText string, images []llm.Content) {
	var quotes []pane.DraftQuote
	if q := strings.TrimSpace(quote); q != "" {
		quotes = []pane.DraftQuote{{Text: q}}
	}
	return ComposeOutgoingPayloadWithQuotes(text, quotes, atts)
}

// copyMediaImageToClipboard 将托管媒体（<DataDir>/media/blobs/）或绝对路径图片转为 PNG 写入系统剪贴板。
func (a *view) copyMediaImageToClipboard(cb ui.Clipboard, relPath string) error {
	trimmed := strings.TrimSpace(relPath)
	if trimmed == "" {
		return errors.New(locales.AttachImageEmpty())
	}
	var fullPath string
	if filepath.IsAbs(trimmed) {
		fullPath = filepath.Clean(trimmed)
	} else {
		resolved, _, err := llm.ResolveMediaBlobPath(a.mediaDir(), trimmed)
		if err != nil {
			return err
		}
		fullPath = resolved
	}
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return err
	}
	pngBytes, err := encodeImageBytesAsPNG(raw)
	if err != nil {
		return err
	}
	cb.SetData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
	return nil
}
