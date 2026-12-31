// panel_git_diff_comments.go 承载 Git 面板行/段级 Diff 评论的 Host 级隔离存储桥接、选区摘录构造与变更联动同步。
package git

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/diffstream"
)

const (
	diffCommentScopeStaged   = "staged::"
	diffCommentScopeUnstaged = "unstaged::"
)

func scopedDiffCommentPath(itemKey, rawPath string) string {
	clean := filepath.ToSlash(strings.TrimSpace(rawPath))
	if clean == "" || strings.HasPrefix(clean, diffCommentScopeStaged) || strings.HasPrefix(clean, diffCommentScopeUnstaged) {
		return clean
	}
	if strings.HasPrefix(itemKey, "s:") {
		return diffCommentScopeStaged + clean
	}
	if strings.HasPrefix(itemKey, "u:") {
		return diffCommentScopeUnstaged + clean
	}
	return clean
}

func cleanDiffCommentPath(storedPath string) string {
	if p, ok := strings.CutPrefix(storedPath, diffCommentScopeStaged); ok {
		return p
	}
	if p, ok := strings.CutPrefix(storedPath, diffCommentScopeUnstaged); ok {
		return p
	}
	return storedPath
}

func (a *view) diffComments() *diffstream.CommentStore {
	if a == nil || a.host == nil {
		return diffstream.NewCommentStore()
	}
	return a.host.DiffCommentStore()
}

func (a *view) listScopedDiffComments(repoRoot, itemKey, rawPath string) []diffstream.DiffComment {
	store := a.diffComments()
	scoped := scopedDiffCommentPath(itemKey, rawPath)
	out := store.ListForFile(repoRoot, scoped)
	if strings.HasPrefix(itemKey, "u:") && scoped != filepath.ToSlash(strings.TrimSpace(rawPath)) {
		out = append(out, store.ListForFile(repoRoot, rawPath)...)
	}
	return out
}

// CountDiffCommentsInPrompt 统计格式化 Diff 评论提示词中形如 (N) `path:line` 的评论条数。
// 空白提示词返回 0；非空但未包含编号评论行时返回 1，供宿主直投回调展示条数提示复用。
func CountDiffCommentsInPrompt(prompt string) int {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return 0
	}
	count := 0
	for _, line := range strings.Split(trimmed, "\n") {
		if isDiffCommentPromptHeader(strings.TrimSuffix(line, "\r")) {
			count++
		}
	}
	if count == 0 {
		return 1
	}
	return count
}

func isDiffCommentPromptHeader(line string) bool {
	if !strings.HasPrefix(line, "(") {
		return false
	}
	i := 1
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i == 1 || !strings.HasPrefix(line[i:], ") `") {
		return false
	}
	rest := line[i+len(") `"):]
	end := strings.IndexByte(rest, '`')
	if end <= 0 {
		return false
	}
	loc := rest[:end]
	colon := strings.LastIndexByte(loc, ':')
	return colon > 0 && colon < len(loc)-1
}

type diffCommentDraft struct {
	repoRoot   string
	itemKey    string
	path       string
	side       diffstream.CommentSide
	startLine  int // 1-based
	endLine    int // 1-based
	editingID  string
	textSig    *ui.Signal[string]
	input      ui.Element
	needsFocus bool
}

func (d *diffCommentDraft) ensureTextSig(initial string) *ui.Signal[string] {
	if d.textSig == nil {
		d.textSig = ui.NewSignal(initial)
	}
	return d.textSig
}

func (a *view) diffDraftFor(repoRoot string) *diffCommentDraft {
	if a.host == nil || a.host.diffDrafts == nil || repoRoot == "" {
		return nil
	}
	return a.host.diffDrafts[repoRoot]
}

func (a *view) setDiffDraftFor(repoRoot string, d *diffCommentDraft) {
	if a.host == nil || repoRoot == "" {
		return
	}
	if d == nil {
		delete(a.host.diffDrafts, repoRoot)
		return
	}
	if a.host.diffDrafts == nil {
		a.host.diffDrafts = map[string]*diffCommentDraft{}
	}
	a.host.diffDrafts[repoRoot] = d
}

func (a *view) clearDiffDraftMatching(repoRoot string, match func(*diffCommentDraft) bool) {
	if repoRoot == "" {
		return
	}
	cleanRoot := filepath.Clean(strings.TrimSpace(repoRoot))
	draft := a.diffDraftFor(cleanRoot)
	if draft != nil && (match == nil || match(draft)) {
		a.setDiffDraftFor(cleanRoot, nil)
	}
}

func (a *view) clearDiffDraftIfUnused(st *TabState) {
	if st == nil || a.host == nil || len(a.host.diffDrafts) == 0 {
		return
	}
	deleteIfUnused := func(raw string) {
		key := filepath.Clean(strings.TrimSpace(raw))
		if key == "" || key == "." {
			return
		}
		if a.hasLiveTabUsingGitPath(key, st) {
			return
		}
		delete(a.host.diffDrafts, key)
	}
	deleteIfUnused(st.Status.Root)
	deleteIfUnused(st.Cwd)
}

func (a *view) hasLiveTabUsingGitPath(cleanPath string, exclude *TabState) bool {
	if a.host == nil || cleanPath == "" {
		return false
	}
	matches := func(other *TabState) bool {
		if other == nil || other == exclude || other.disposed {
			return false
		}
		if r := filepath.Clean(strings.TrimSpace(other.Status.Root)); r != "" && r != "." && r == cleanPath {
			return true
		}
		if c := filepath.Clean(strings.TrimSpace(other.Cwd)); c != "" && c != "." && c == cleanPath {
			return true
		}
		return false
	}
	for _, other := range a.host.tabs {
		if matches(other) {
			return true
		}
	}
	return matches(a.host.envCommit)
}

func (a *view) syncCommentsAfterStage(repoRoot, path string) {
	cleanRoot := filepath.Clean(strings.TrimSpace(repoRoot))
	if cleanRoot == "" || cleanRoot == "." {
		return
	}
	store := a.diffComments()
	if path == "" {
		store.MoveByPrefix(cleanRoot, diffCommentScopeUnstaged, diffCommentScopeStaged)
		store.MoveByPrefix(cleanRoot, "", diffCommentScopeStaged)
		a.clearDiffDraftMatching(cleanRoot, func(d *diffCommentDraft) bool {
			return strings.HasPrefix(d.itemKey, "u:")
		})
		return
	}
	cleanPath := filepath.ToSlash(strings.TrimSpace(path))
	store.MoveFile(cleanRoot, diffCommentScopeUnstaged+cleanPath, diffCommentScopeStaged+cleanPath)
	store.MoveFile(cleanRoot, cleanPath, diffCommentScopeStaged+cleanPath)
	a.clearDiffDraftMatching(cleanRoot, func(d *diffCommentDraft) bool {
		return d.itemKey == GitChangeDiffKey(cleanPath, false)
	})
}

func (a *view) syncCommentsAfterUnstage(repoRoot string, ch gitutil.FileChange) {
	cleanRoot := filepath.Clean(strings.TrimSpace(repoRoot))
	if cleanRoot == "" || cleanRoot == "." {
		return
	}
	store := a.diffComments()
	if ch.Path == "" {
		store.MoveByPrefix(cleanRoot, diffCommentScopeStaged, diffCommentScopeUnstaged)
		a.clearDiffDraftMatching(cleanRoot, func(d *diffCommentDraft) bool {
			return strings.HasPrefix(d.itemKey, "s:")
		})
		return
	}
	cleanPath := filepath.ToSlash(strings.TrimSpace(ch.Path))
	store.MoveFile(cleanRoot, diffCommentScopeStaged+cleanPath, diffCommentScopeUnstaged+cleanPath)
	a.clearDiffDraftMatching(cleanRoot, func(d *diffCommentDraft) bool {
		return d.itemKey == GitChangeDiffKey(cleanPath, true)
	})
}

func (a *view) syncCommentsAfterDiscard(repoRoot, path string) {
	cleanRoot := filepath.Clean(strings.TrimSpace(repoRoot))
	cleanPath := filepath.ToSlash(strings.TrimSpace(path))
	if cleanRoot == "" || cleanRoot == "." || cleanPath == "" {
		return
	}
	store := a.diffComments()
	store.DeleteForFile(cleanRoot, diffCommentScopeUnstaged+cleanPath)
	store.DeleteForFile(cleanRoot, cleanPath)
	a.clearDiffDraftMatching(cleanRoot, func(d *diffCommentDraft) bool {
		return d.itemKey == GitChangeDiffKey(cleanPath, false)
	})
}

func (a *view) syncCommentsAfterCommit(repoRoot string, includeUnstaged bool) {
	cleanRoot := filepath.Clean(strings.TrimSpace(repoRoot))
	if cleanRoot == "" || cleanRoot == "." {
		return
	}
	store := a.diffComments()
	if includeUnstaged {
		store.Clear(cleanRoot)
		a.clearDiffDraftMatching(cleanRoot, nil)
		return
	}
	store.DeleteByPrefix(cleanRoot, diffCommentScopeStaged)
	a.clearDiffDraftMatching(cleanRoot, func(d *diffCommentDraft) bool {
		return strings.HasPrefix(d.itemKey, "s:")
	})
}

func (a *view) pruneOrphanDiffComments(repoRoot string, stagedSet, unstagedSet map[string]gitutil.FileChange) {
	cleanRoot := filepath.Clean(strings.TrimSpace(repoRoot))
	if cleanRoot == "" || cleanRoot == "." {
		return
	}
	store := a.diffComments()
	all := store.List(cleanRoot)
	if len(all) == 0 {
		return
	}
	for _, cm := range all {
		if path, ok := strings.CutPrefix(cm.Path, diffCommentScopeStaged); ok {
			if _, exists := stagedSet[path]; !exists {
				store.DeleteForFile(cleanRoot, cm.Path)
			}
			continue
		}
		if path, ok := strings.CutPrefix(cm.Path, diffCommentScopeUnstaged); ok {
			if _, exists := unstagedSet[path]; !exists {
				store.DeleteForFile(cleanRoot, cm.Path)
			}
			continue
		}
		if _, exists := unstagedSet[cm.Path]; !exists {
			store.DeleteForFile(cleanRoot, cm.Path)
		}
	}
}

func splitDiffTextLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

func bufferEffectiveLineCount(buf *editor.Buffer) int {
	if buf == nil || buf.Len() == 0 {
		return 0
	}
	n := buf.LineCount()
	if n > 1 && buf.Line(n-1) == "" && buf.Slice(buf.Len()-1, buf.Len()) == "\n" {
		n--
	}
	return n
}

func buildDiffCommentExcerpt(entry *DiffEntry, side diffstream.CommentSide, start1, end1 int) (anchorText string, excerpt []string) {
	if entry == nil || entry.DiffDoc == nil {
		return "", nil
	}
	buf := entry.DiffDoc.New
	if side == diffstream.CommentSideOld {
		buf = entry.DiffDoc.Old
	}
	total := bufferEffectiveLineCount(buf)
	if total == 0 {
		return "", nil
	}
	sLine := max(1, min(start1, total))
	eLine := max(sLine, min(end1, total))
	prefix := side.Prefix()
	excerpt = make([]string, 0, eLine-sLine+1)
	for ln := sLine; ln <= eLine; ln++ {
		excerpt = append(excerpt, prefix+strings.TrimSuffix(buf.Line(ln-1), "\r"))
	}
	return strings.TrimSuffix(buf.Line(eLine-1), "\r"), excerpt
}

func toCommentSide(side editor.DiffSide) diffstream.CommentSide {
	if side == editor.DiffOld {
		return diffstream.CommentSideOld
	}
	return diffstream.CommentSideNew
}

func toEditorSide(side diffstream.CommentSide) editor.DiffSide {
	if side == diffstream.CommentSideOld {
		return editor.DiffOld
	}
	return editor.DiffNew
}

func clearMountedDiffSelection(entry *DiffEntry, ds *editor.DiffState) {
	clearedSelf := false
	if entry != nil {
		for _, mounted := range entry.mountedDiffs {
			if mounted == nil {
				continue
			}
			if mounted == ds {
				clearedSelf = true
			}
			mounted.SetSelectedLines(editor.DiffLineRange{}, false)
			mounted.Refresh()
		}
	}
	if !clearedSelf && ds != nil {
		ds.SetSelectedLines(editor.DiffLineRange{}, false)
		ds.Refresh()
	}
}

func (a *view) wireGitDiffComments(tabID int, st *TabState, item gitutil.DiffItem, entry *DiffEntry, ds *editor.DiffState) {
	if ds == nil {
		return
	}
	root := filepath.Clean(strings.TrimSpace(st.Status.Root))
	if root == "" {
		return
	}
	openDraft := func(r editor.DiffLineRange) {
		lo, hi := min(r.Start, r.End), max(r.Start, r.End)
		a.setDiffDraftFor(root, &diffCommentDraft{
			repoRoot: root, itemKey: item.Key, path: item.Path,
			side: toCommentSide(r.Side), startLine: lo + 1, endLine: hi + 1,
			textSig: ui.NewSignal(""), needsFocus: true,
		})
		a.app.PanelSignals().BumpGit()
	}
	ds.LineSelection, ds.OnLineSelection = true, openDraft
	ds.OnGutterButton = func(r editor.DiffLineRange) {
		if sel, ok := ds.SelectedLines(); ok && sel.Side == r.Side && r.Start >= sel.Start && r.Start <= sel.End {
			openDraft(sel)
			return
		}
		openDraft(r)
	}
	comments, draft := a.listScopedDiffComments(root, item.Key, item.Path), a.diffDraftFor(root)
	hasDraft := draft != nil && draft.itemKey == item.Key && draft.repoRoot == root
	if len(comments) == 0 && !hasDraft {
		ds.Annotations, ds.RenderAnnotation = nil, nil
		return
	}

	commentByID := make(map[string]diffstream.DiffComment, len(comments))
	anns := make([]editor.DiffAnnotation, 0, len(comments)+1)
	for _, cm := range comments {
		commentByID[cm.ID] = cm
		if hasDraft && draft.editingID == cm.ID {
			continue
		}
		lines := max(1, strings.Count(cm.Body, "\n")+1)
		anns = append(anns, editor.DiffAnnotation{
			Side: toEditorSide(cm.Side), Line: max(0, cm.EndLine-1),
			Height: float32(46 + lines*19), Key: "cm:" + cm.ID,
		})
	}
	if hasDraft {
		anns = append(anns, editor.DiffAnnotation{
			Side: toEditorSide(draft.side), Line: max(0, draft.endLine-1),
			Height: 126, Key: "draft:" + item.Key,
		})
	}
	ds.Annotations = anns
	ds.RenderAnnotation = func(ann editor.DiffAnnotation) {
		a.renderGitDiffAnnotation(tabID, root, item, entry, ds, draft, hasDraft, commentByID, ann)
	}
}

func (a *view) renderGitDiffAnnotation(
	tabID int,
	root string,
	item gitutil.DiffItem,
	entry *DiffEntry,
	ds *editor.DiffState,
	draft *diffCommentDraft,
	hasDraft bool,
	commentByID map[string]diffstream.DiffComment,
	ann editor.DiffAnnotation,
) {
	keyStr, _ := ann.Key.(string)
	if strings.HasPrefix(keyStr, "draft:") && hasDraft {
		sig := draft.ensureTextSig("")
		rng := diffstream.DiffComment{StartLine: draft.startLine, EndLine: draft.endLine}.LineRangeLabel()
		diffstream.CommentComposer(diffstream.CommentComposerSpec{
			Key: fmt.Sprintf("git-dc-ed-%d-%s", tabID, item.Key), RangeLabel: rng,
			Draft: sig, InputRef: &draft.input,
			Placeholder: locales.GitP8CommentPlaceholder, CancelLabel: locales.GitP8CommentCancel, SaveLabel: locales.GitP8CommentSave,
			OnCancel: func() {
				a.setDiffDraftFor(root, nil)
				clearMountedDiffSelection(entry, ds)
				a.app.PanelSignals().BumpGit()
			},
			OnSave: func() {
				body := strings.TrimSpace(sig.Peek())
				if body == "" {
					return
				}
				if draft.editingID != "" {
					a.diffComments().Update(root, draft.editingID, body)
				} else {
					anchor, excerpt := buildDiffCommentExcerpt(entry, draft.side, draft.startLine, draft.endLine)
					storedPath := scopedDiffCommentPath(item.Key, item.Path)
					a.diffComments().Add(root, diffstream.DiffComment{
						Path: storedPath, Side: draft.side, StartLine: draft.startLine, EndLine: draft.endLine,
						AnchorKey:  diffstream.BuildRowKey(storedPath, draft.side, draft.endLine, anchor),
						AnchorText: anchor, Excerpt: excerpt, Body: body,
					})
				}
				a.setDiffDraftFor(root, nil)
				clearMountedDiffSelection(entry, ds)
				a.app.PanelSignals().BumpGit()
			},
		})
		if draft.needsFocus {
			draft.needsFocus = false
			ui.Current().Post(func() {
				if draft.input.Valid() {
					draft.input.Focus()
				}
			})
		}
		return
	}
	if id, ok := strings.CutPrefix(keyStr, "cm:"); ok {
		cm, found := commentByID[id]
		if !found {
			return
		}
		diffstream.CommentCard(diffstream.CommentCardSpec{
			Key: fmt.Sprintf("git-dc-card-%d-%s", tabID, cm.ID), RangeLabel: cm.LineRangeLabel(),
			Body: cm.Body, Stale: cm.Stale, StaleLabel: locales.GitP8CommentStale,
			EditTip: locales.GitP8CommentEdit, DeleteTip: locales.GitP8CommentDelete,
			OnEdit: func() {
				a.setDiffDraftFor(root, &diffCommentDraft{
					repoRoot: root, itemKey: item.Key, path: cleanDiffCommentPath(cm.Path),
					side: cm.Side, startLine: cm.StartLine, endLine: cm.EndLine,
					editingID: cm.ID, textSig: ui.NewSignal(cm.Body), needsFocus: true,
				})
				a.app.PanelSignals().BumpGit()
			},
			OnDelete: func() {
				a.diffComments().Delete(root, cm.ID)
				a.app.PanelSignals().BumpGit()
			},
		})
	}
}
