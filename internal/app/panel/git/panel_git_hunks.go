// panel_git_hunks.go 实现基于 MyGo DiffState.HunkActions 与 editor.DiffPatch 的单 Hunk 补丁构造与暂存/取消暂存/丢弃操作。
package git

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func bufferTextWithLineEndings(buf *editor.Buffer) string {
	if buf == nil || buf.Len() == 0 {
		return ""
	}
	var out bytes.Buffer
	_, _ = buf.WriteTo(&out) // bytes.Buffer.Write 永不返回错误
	return out.String()
}

func splitPreserveEOL(text string) []string {
	if text == "" {
		return nil
	}
	var lines []string
	for len(text) > 0 {
		idx := strings.IndexByte(text, '\n')
		if idx < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:idx+1])
		text = text[idx+1:]
	}
	return lines
}

func joinSplicedLines(prefix, middle, suffix []string, fallbackEOL string) string {
	var b strings.Builder
	writeSlice := func(parts []string, hasMore bool) {
		for i, line := range parts {
			b.WriteString(line)
			if i == len(parts)-1 && hasMore && !strings.HasSuffix(line, "\n") {
				b.WriteString(fallbackEOL)
			}
		}
	}
	hasMiddle := len(middle) > 0
	hasSuffix := len(suffix) > 0
	writeSlice(prefix, hasMiddle || hasSuffix)
	writeSlice(middle, hasSuffix)
	writeSlice(suffix, false)
	return b.String()
}

// buildSingleHunkPatch 基于 DiffState 的单个 DiffHunk 与双侧原始缓冲区构造可被 git apply 精确应用的单 Hunk 统一补丁。
// reverse=false 构造用于 git apply --cached 的正向单块补丁（仅向 Old 应用本块）；
// reverse=true 构造用于 git apply -R / --cached -R 的反向目标补丁（从 New 中仅撤销本块作为补丁前身，确保行号与上下文精确对齐）。
func buildSingleHunkPatch(path string, oldBuf, newBuf *editor.Buffer, hunk editor.DiffHunk, reverse bool) string {
	if strings.TrimSpace(path) == "" || oldBuf == nil || newBuf == nil {
		return ""
	}
	oldText := bufferTextWithLineEndings(oldBuf)
	newText := bufferTextWithLineEndings(newBuf)
	oldLines := splitPreserveEOL(oldText)
	newLines := splitPreserveEOL(newText)

	oldStart := max(0, min(hunk.OldStart, len(oldLines)))
	oldEnd := max(oldStart, min(hunk.OldEnd, len(oldLines)))
	newStart := max(0, min(hunk.NewStart, len(newLines)))
	newEnd := max(newStart, min(hunk.NewEnd, len(newLines)))
	if oldStart == oldEnd && newStart == newEnd {
		return ""
	}

	eol := newBuf.LineEnding()
	if eol == "" {
		eol = "\n"
	}
	var fp editor.FilePatch
	if !reverse {
		target := joinSplicedLines(oldLines[:oldStart], newLines[newStart:newEnd], oldLines[oldEnd:], eol)
		fp = editor.DiffPatch(path, path, oldText, target)
	} else {
		reverted := joinSplicedLines(newLines[:newStart], oldLines[oldStart:oldEnd], newLines[newEnd:], eol)
		fp = editor.DiffPatch(path, path, reverted, newText)
	}
	return fp.Format()
}

func (a *view) wireGitDiffHunkActions(tabID int, st *TabState, diffKey, path string, status byte, entry *DiffEntry, ds *editor.DiffState, commentable bool) {
	if ds == nil {
		return
	}
	// 仅在改动视图的已跟踪修改文件（M）启用单 Hunk 动作；冲突/未跟踪/新增/删除/重命名与只读历史/对比视图关闭。
	if !commentable || status != 'M' || entry == nil || entry.DiffDoc == nil || (!strings.HasPrefix(diffKey, "s:") && !strings.HasPrefix(diffKey, "u:")) {
		ds.HunkActions = false
		ds.RenderHunkActions = nil
		return
	}
	staged := strings.HasPrefix(diffKey, "s:")
	ds.HunkActions = true
	ds.RenderHunkActions = func(bar ui.Element, ha *editor.DiffHunkActions) {
		a.renderGitHunkActions(tabID, st, diffKey, path, staged, entry, bar, ha)
	}
}

func (a *view) renderGitHunkActions(
	tabID int,
	st *TabState,
	diffKey, path string,
	staged bool,
	entry *DiffEntry,
	bar ui.Element,
	ha *editor.DiffHunkActions,
) {
	if ha == nil || entry == nil || entry.DiffDoc == nil {
		return
	}
	pal := theme.Reader()
	busyFn := a.gitBusyReader(st)
	hunk := ha.Hunk
	keyPrefix := fmt.Sprintf("git-hk-%d-%s-%d", tabID, diffKey, ha.Index)

	bar.Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.Padding(2, 4), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RSM), s.Background(cur.Float), s.BorderColor(cur.Line))
		}),
	)

	renderChip := func(suffix string, icon *ui.SVG, label func() string, danger bool, onClick func()) {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        keyPrefix + suffix,
			Label:      label,
			Tooltip:    label,
			Tone:       primitive.ToneGhost,
			Radius:     primitive.RadiusSM,
			Height:     20,
			Padding:    s.Padding(0, 6),
			ShrinkZero: true,
			Align:      s.Center,
			Justify:    s.Center,
			Disabled:   busyFn,
			OnClick:    onClick,
			Children: func(primitive.InteractiveState) {
				fg := theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					if danger {
						return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Danger)))
					}
					return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Ink)))
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
					ui.Icon(icon).Style(s.Width(11), s.Height(11), s.NoShrink(true), fg)
					ui.Text(label).Style(s.FontSize(11), s.FontWeight(500), s.SingleLine(true), fg)
				})
			},
		})
	}

	if staged {
		renderChip("-unstage", icons.Minus, locales.GitHunkUnstage, false, func() {
			a.applyGitHunkPatch(st, path, entry, hunk, true, true, locales.GitHunkUnstage())
		})
		return
	}
	renderChip("-discard", icons.RotateCcw, locales.GitHunkDiscard, true, func() {
		a.applyGitHunkPatch(st, path, entry, hunk, false, true, locales.GitHunkDiscard())
	})
	renderChip("-stage", icons.Plus, locales.GitHunkStage, false, func() {
		a.applyGitHunkPatch(st, path, entry, hunk, true, false, locales.GitHunkStage())
	})
}

func (a *view) applyGitHunkPatch(
	st *TabState,
	path string,
	entry *DiffEntry,
	hunk editor.DiffHunk,
	cached, reverse bool,
	opLabel string,
) {
	if st == nil || entry == nil || entry.DiffDoc == nil {
		return
	}
	patch := buildSingleHunkPatch(path, entry.DiffDoc.Old, entry.DiffDoc.New, hunk, reverse)
	if patch == "" {
		return
	}
	a.runGitMutation(st, opLabel, func(ctx context.Context, root string) error {
		return gitutil.ApplyPatch(ctx, root, patch, cached, reverse)
	}, nil)
}
