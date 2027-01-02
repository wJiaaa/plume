// streaming_preview.go 实现输入框当前光标处的浅灰流式草稿预览（Begin/Update/Commit/Cancel）。
// 本文件借助 richtext.Attributes.Tag 隔离临时预览跨度，并在连续更新期间保持恒定单步撤销栈，
// 定稿后按一次撤销即可完整撤回整段流式输入且不破坏用户手工编辑。
package richinput

import (
	"unicode/utf8"

	"github.com/egoist/mygo/ui/richtext"
)

// StreamingPreviewTag 标识输入框中尚未定稿的流式草稿文本（例如实时语音转文字临时结果），
// 由 EditorOptions.TagStyle 渲染为浅灰提示色，定稿时剥离该标签转为正常正文色。
const StreamingPreviewTag = "plume:streaming_preview"

// HasStreamingPreview 报告当前输入框是否存在活跃的浅灰流式草稿会话。
func (s *State) HasStreamingPreview() bool {
	if s == nil {
		return false
	}
	return s.previewActive
}

func (s *State) resetStreamingPreviewState() {
	if s == nil {
		return
	}
	s.previewActive = false
	s.previewDirty = false
	s.previewStart = 0
	s.previewEnd = 0
	s.previewDocVer = 0
}

// BeginStreamingPreview 在当前光标或选区位置开启一段流式草稿预览。
// 若此前存在未闭合的旧预览，先取消清理旧灰字再在当前光标处重新开启。
func (s *State) BeginStreamingPreview(value *string) {
	if s == nil {
		return
	}
	doc := s.EnsureDoc()
	if !s.initialized {
		s.SyncExternal(value)
	}
	if s.previewActive {
		s.CancelStreamingPreview(value)
	}
	n := doc.Text().Len()
	anchor, caret := doc.Selection()
	start, end := min(anchor, caret), max(anchor, caret)
	start = max(0, min(start, n))
	end = max(start, min(end, n))
	s.previewActive = true
	s.previewDirty = false
	s.previewStart = start
	s.previewEnd = end
	s.previewDocVer = doc.Version()
}

// UpdateStreamingPreview 将当前流式预览区间原地更新为浅灰色临时文本 text，并将光标移至预览末尾。
// 连续流式更新期间自动复用单步撤销栈，避免按字拆碎用户撤销历史；若用户中途手动编辑文档，
// 则按 StreamingPreviewTag 重新定位区间，绝不覆盖或误撤用户正文。
func (s *State) UpdateStreamingPreview(text string, value *string) {
	if s == nil {
		return
	}
	if !s.previewActive {
		s.BeginStreamingPreview(value)
	}
	doc := s.EnsureDoc()
	start, end, canCoalesce := s.resolveStreamingRange(doc)
	if canCoalesce && s.previewDirty && doc.CanUndo() {
		// 因为每次流式识别可能高频推送多次中间文本，所以先撤销上一帧灰字再写入新帧，使撤销栈恒定仅占 1 步。
		doc.Undo()
		n := doc.Text().Len()
		start = max(0, min(s.previewStart, n))
		end = max(start, min(s.previewEnd, n))
	} else if !s.previewDirty {
		doc.BreakUndoCoalescing()
	}

	previewAttr := richtext.Attributes{Tag: StreamingPreviewTag}
	nextEnd := start + utf8.RuneCountInString(text)
	doc.Edit(func(e *richtext.Edit) {
		e.Name("Streaming Preview")
		e.ReplaceString(start, end, text, previewAttr)
		e.Select(nextEnd, nextEnd)
	})
	doc.SetTypingAttributes(richtext.Attributes{})

	s.previewDirty = true
	s.previewStart = start
	s.previewEnd = end
	s.previewDocVer = doc.Version()
	s.syncPreviewMarkdown(doc, value)
}

// CommitStreamingPreview 将活跃的流式浅灰预览定稿为正常正文文本 text（去除 StreamingPreviewTag）。
// 当 text 为空且无初始选区待替换时直接清理灰字，不在撤销栈留存空操作。
func (s *State) CommitStreamingPreview(text string, value *string) {
	if s == nil {
		return
	}
	doc := s.EnsureDoc()
	if !s.previewActive {
		if text == "" {
			return
		}
		s.BeginStreamingPreview(value)
	}
	start, end, canCoalesce := s.resolveStreamingRange(doc)
	if canCoalesce && s.previewDirty && doc.CanUndo() {
		doc.Undo()
		n := doc.Text().Len()
		start = max(0, min(s.previewStart, n))
		end = max(start, min(s.previewEnd, n))
	}
	if start != end || text != "" {
		nextEnd := start + utf8.RuneCountInString(text)
		doc.Edit(func(e *richtext.Edit) {
			e.Name("Voice Input")
			e.ReplaceString(start, end, text, richtext.Attributes{})
			e.Select(nextEnd, nextEnd)
		})
	} else {
		doc.SetSelection(start, start)
	}
	doc.SetTypingAttributes(richtext.Attributes{})
	s.resetStreamingPreviewState()
	s.syncPreviewMarkdown(doc, value)
}

// CancelStreamingPreview 取消当前流式预览并清除全部浅灰临时文本，恢复到开启前的文档与光标状态。
func (s *State) CancelStreamingPreview(value *string) {
	if s == nil || !s.previewActive {
		return
	}
	doc := s.EnsureDoc()
	start, end, canCoalesce := s.resolveStreamingRange(doc)
	if canCoalesce && s.previewDirty && doc.CanUndo() {
		doc.Undo()
	} else if taggedStart, taggedEnd, ok := findStreamingPreviewRange(doc.Text()); ok {
		doc.Edit(func(e *richtext.Edit) {
			e.Name("Cancel Streaming Preview")
			e.ReplaceString(taggedStart, taggedEnd, "", richtext.Attributes{})
			e.Select(taggedStart, taggedStart)
		})
	} else if s.previewDirty && end > start {
		doc.SetSelection(start, start)
	}
	doc.SetTypingAttributes(richtext.Attributes{})
	s.resetStreamingPreviewState()
	s.syncPreviewMarkdown(doc, value)
}

func (s *State) resolveStreamingRange(doc *richtext.Document) (start, end int, canCoalesce bool) {
	t := doc.Text()
	n := t.Len()
	if doc.Version() == s.previewDocVer {
		if !s.previewDirty {
			st := max(0, min(s.previewStart, n))
			en := max(st, min(s.previewEnd, n))
			return st, en, true
		}
		if ts, te, ok := findStreamingPreviewRange(t); ok {
			return ts, te, true
		}
		st := max(0, min(s.previewStart, n))
		return st, st, true
	}
	if ts, te, ok := findStreamingPreviewRange(t); ok {
		return ts, te, false
	}
	anchor, caret := doc.Selection()
	st, en := min(anchor, caret), max(anchor, caret)
	return max(0, min(st, n)), max(st, min(en, n)), false
}

func findStreamingPreviewRange(t richtext.Text) (start, end int, ok bool) {
	n := t.Len()
	if n == 0 {
		return 0, 0, false
	}
	for off, run := range t.Runs(0, n) {
		if run.Attributes.Tag != StreamingPreviewTag {
			continue
		}
		runLen := utf8.RuneCountInString(run.Text)
		if !ok {
			start = off
			end = off + runLen
			ok = true
		} else {
			end = off + runLen
		}
	}
	return start, end, ok
}

func (s *State) syncPreviewMarkdown(doc *richtext.Document, value *string) {
	md := SerializeMarkdown(doc.Text())
	if value != nil {
		*value = md
	}
	s.LastSyncedMD = md
	s.LastDocVersion = doc.Version()
	s.initialized = true
	s.pruneChipCaches()
}
