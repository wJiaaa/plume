// chat_copy_pages.go 负责复制助手回答时聚合本轮已展示网页的文字与截图快照写入剪贴板。
package transcript

import (
	"encoding/base64"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// replyToolResults 返回回答 m 所在这一轮里、到 m 为止的全部工具调用。
func replyToolResults(view *state.SessionView, m *statetranscript.ChatMessage) []*statetranscript.ToolCallEntry {
	if view == nil {
		return m.ToolCalls
	}
	end := slices.Index(view.Messages, m)
	if end < 0 {
		return m.ToolCalls
	}
	start := end
	for start > 0 && !view.Messages[start-1].Mine {
		start--
	}
	var calls []*statetranscript.ToolCallEntry
	for _, step := range view.Messages[start : end+1] {
		calls = append(calls, step.ToolCalls...)
	}
	return calls
}

// copyReplyWithPages 复制回答；这一轮展示过网页时连同截图和文字一起放进剪贴板。
func (a *view) copyReplyWithPages(view *state.SessionView, cp *pane.ChatPane, m *statetranscript.ChatMessage, reply string, msgs locales.Messages) {
	c := ui.Current()
	var parts []string
	var shots []llm.Content
	for _, call := range replyToolResults(view, m) {
		if call == nil || len(call.Details) == 0 {
			continue
		}
		text, png, ok := a.host.PageCopy(paneSessionID(cp, view), call.Details)
		if !ok {
			continue
		}
		parts = append(parts, text)
		if len(png) > 0 {
			shots = append(shots, llm.Content{Type: "image", MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(png)})
		}
	}
	if reply != "" {
		parts = append(parts, reply)
	}
	text := strings.Join(parts, "\n\n")
	if len(shots) > 0 && a.host.Composer != nil && a.host.Composer.BuildMessageClipboardData != nil {
		if data, ok := a.host.Composer.BuildMessageClipboardData(text, shots, nil, "", msgs); ok {
			c.Clipboard().SetData(data)
			return
		}
	}
	c.WriteClipboard(text)
}
