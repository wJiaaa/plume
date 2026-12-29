// page_copy.go 取出对话里已展示网页的标题、文字和截图，供复制回答与导出会话使用。
package web

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"

	viewspreview "plume/internal/app/pluginviews/web/preview"
	"plume/internal/infra/locales"
)

// PageCopy 返回一次工具调用所展示网页的文字与截图；不是网页或没有展示过时 ok 为假。
func (h *Host) PageCopy(ctx context.Context, sessionID string, details json.RawMessage) (text string, png []byte, ok bool) {
	id, title, shot, ok := viewspreview.PublishedPage(details)
	if h == nil || !ok {
		return "", nil, false
	}
	parts := []string{"**" + cmp.Or(title, locales.RichUiPluginName()) + "**"}
	if svc := h.EnsureService(); svc != nil {
		if snap, found := svc.PreviewStore().Get(id); found && snap.Text != "" {
			parts = append(parts, snap.Text)
		}
	}
	if shot != "" {
		// 截图取不到时仍保留文字，不让整次复制或导出失败。
		_, png, _ = h.mediaStore().Read(ctx, sessionID, shot)
	}
	return strings.Join(parts, "\n\n"), png, true
}
