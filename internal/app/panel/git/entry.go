// entry.go 定义 git 原子业务包的控制器视图壳、对外公开入口、图片解码辅助与 Diff 行/段级评论内存桥接。
package git

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

// BuildEnvCommitDialogOverlay 渲染环境卡片触发的 Git 提交说明弹窗浮层。
func BuildEnvCommitDialogOverlay(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildEnvCommitDialogOverlay(c, p)
}

func BuildGitPane(a *state.App, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a}).buildGitPane(c, tab, p)
}

func GitSmallPillButton(a *state.App, c *ui.Context, key, label string, p theme.Palette, disabled bool, onClick func()) {
	(&view{App: a}).gitSmallPillButton(c, key, label, p, disabled, onClick)
}

func HasMainGitDialog(a *state.App) bool {
	return (&view{App: a}).hasMainGitDialog()
}

func OpenGitPanel(a *state.App, c *ui.Context) {
	(&view{App: a}).openGitPanel(c)
}

func OpenGitPanelFor(a *state.App, c *ui.Context, cwd string) {
	(&view{App: a}).openGitPanelFor(c, cwd)
}

// OpenEnvCommitDialog 为指定工作区打开环境卡片的 Git 提交弹窗。
func OpenEnvCommitDialog(a *state.App, cwd string) {
	(&view{App: a}).openEnvCommitDialog(cwd)
}

// PopulateEnvironmentGitHost 填充环境卡片 Git 区域的仓库状态、分支与快捷操作宿主回调。
func PopulateEnvironmentGitHost(a *state.App, host *envview.Host, cwd string) {
	(&view{App: a}).populateEnvironmentGitHost(host, cwd)
}

// RunEnvGitQuickAction 执行环境卡片中的单步 Git 快捷动作（提交/拉取/推送等）。
func RunEnvGitQuickAction(a *state.App, cwd string, action envview.GitActionKind) {
	(&view{App: a}).runEnvGitQuickAction(cwd, action)
}

// SyncAfterEnvOrPanelGitMutation 在环境卡片或 Git 面板完成写操作后同步双端仓库状态。
func SyncAfterEnvOrPanelGitMutation(a *state.App, cwd string) {
	(&view{App: a}).syncAfterEnvOrPanelGitMutation(cwd)
}

func RefreshGitPanel(a *state.App, st *state.GitPanelState) {
	(&view{App: a}).refreshGitPanel(st)
}

func ToggleGitChangeFile(a *state.App, st *state.GitPanelState, ch gitutil.FileChange, staged bool) {
	(&view{App: a}).toggleGitChangeFile(st, ch, staged)
}

// --- 图片 Diff 后台安全解码与行级 Diff 评论状态 ---

const (
	gitDiffImageMaxSide      = 1024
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

func listScopedDiffComments(repoRoot, itemKey, rawPath string) []diffstream.DiffComment {
	scoped := scopedDiffCommentPath(itemKey, rawPath)
	out := gitDiffComments.ListForFile(repoRoot, scoped)
	if strings.HasPrefix(itemKey, "u:") && scoped != filepath.ToSlash(strings.TrimSpace(rawPath)) {
		out = append(out, gitDiffComments.ListForFile(repoRoot, rawPath)...)
	}
	return out
}

var gitDiffComments = diffstream.NewCommentStore()

// DiffCommentStore 返回按仓库 root 隔离的内存 Diff 评论仓库（供回归单测与内部联动使用）。
func DiffCommentStore() *diffstream.CommentStore {
	return gitDiffComments
}

type diffCommentDraft struct {
	repoRoot   string
	itemKey    string
	path       string
	side       diffstream.CommentSide
	startLine  int // 1-based
	endLine    int // 1-based
	editingID  string
	text       string
	input      ui.Handle
	needsFocus bool
}

var (
	diffDraftsMu sync.Mutex
	diffDrafts   = map[*state.GitPanelState]*diffCommentDraft{}
)

func getDiffDraft(st *state.GitPanelState) *diffCommentDraft {
	diffDraftsMu.Lock()
	defer diffDraftsMu.Unlock()
	return diffDrafts[st]
}

func setDiffDraft(st *state.GitPanelState, d *diffCommentDraft) {
	diffDraftsMu.Lock()
	if d == nil {
		delete(diffDrafts, st)
	} else {
		diffDrafts[st] = d
	}
	diffDraftsMu.Unlock()
}

func decodeGitDiffBitmap(raw []byte) (bmp *ui.Bitmap, w, h int) {
	if len(raw) == 0 || !kit.IsImageDimensionsSafe(raw) {
		return nil, 0, 0
	}
	b, err := ui.DecodeBitmapScaled(raw, gitDiffImageMaxSide)
	if err != nil || b == nil {
		return nil, 0, 0
	}
	iw, ih := ui.ImageSize(b)
	return b, int(iw), int(ih)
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

func buildDiffCommentExcerpt(entry *state.GitDiffEntry, side diffstream.CommentSide, start1, end1 int) (anchorText string, excerpt []string) {
	if entry == nil {
		return "", nil
	}
	src := entry.NewText
	if side == diffstream.CommentSideOld {
		src = entry.OldText
	}
	lines := splitDiffTextLines(src)
	if len(lines) == 0 {
		return "", nil
	}
	s := max(1, min(start1, len(lines)))
	e := max(s, min(end1, len(lines)))
	prefix := side.Prefix()
	excerpt = make([]string, 0, e-s+1)
	for ln := s; ln <= e; ln++ {
		excerpt = append(excerpt, prefix+lines[ln-1])
	}
	return lines[e-1], excerpt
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

func (a *view) wireGitDiffComments(c *ui.Context, tabID int, st *state.GitPanelState, item gitutil.DiffItem, entry *state.GitDiffEntry, ds *editor.DiffState, p theme.Palette, m locales.Messages) {
	root := filepath.Clean(strings.TrimSpace(st.Status.Root))
	if root == "" {
		return
	}
	openDraft := func(r editor.DiffLineRange) {
		lo, hi := r.Start, r.End
		if hi < lo {
			lo, hi = hi, lo
		}
		setDiffDraft(st, &diffCommentDraft{
			repoRoot:   root,
			itemKey:    item.Key,
			path:       item.Path,
			side:       toCommentSide(r.Side),
			startLine:  lo + 1,
			endLine:    hi + 1,
			needsFocus: true,
		})
		if c != nil {
			c.Invalidate()
		}
	}
	ds.LineSelection = true
	ds.OnLineSelection = func(r editor.DiffLineRange) { openDraft(r) }
	ds.OnGutterButton = func(r editor.DiffLineRange) {
		if sel, ok := ds.SelectedLines(); ok && sel.Side == r.Side && r.Start >= sel.Start && r.Start <= sel.End {
			openDraft(sel)
			return
		}
		openDraft(r)
	}

	comments := listScopedDiffComments(root, item.Key, item.Path)
	draft := getDiffDraft(st)
	hasDraft := draft != nil && draft.itemKey == item.Key && draft.repoRoot == root
	if len(comments) == 0 && !hasDraft {
		ds.Annotations = nil
		ds.RenderAnnotation = nil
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
		h := float32(46 + lines*19)
		anns = append(anns, editor.DiffAnnotation{
			Side:   toEditorSide(cm.Side),
			Line:   max(0, cm.EndLine-1),
			Height: h,
			Key:    "cm:" + cm.ID,
		})
	}
	if hasDraft {
		anns = append(anns, editor.DiffAnnotation{
			Side:   toEditorSide(draft.side),
			Line:   max(0, draft.endLine-1),
			Height: 126,
			Key:    "draft:" + item.Key,
		})
	}
	ds.Annotations = anns
	ds.RenderAnnotation = func(ac *ui.Context, ann editor.DiffAnnotation) {
		keyStr, _ := ann.Key.(string)
		if strings.HasPrefix(keyStr, "draft:") && hasDraft {
			if draft.needsFocus {
				draft.needsFocus = false
				draft.input.Focus(ac)
			}
			rng := diffstream.DiffComment{StartLine: draft.startLine, EndLine: draft.endLine}.LineRangeLabel()
			diffstream.CommentComposer(ac, p, diffstream.CommentComposerSpec{
				Key:         fmt.Sprintf("git-dc-ed-%d-%s", tabID, item.Key),
				RangeLabel:  rng,
				Draft:       &draft.text,
				InputHandle: &draft.input,
				Placeholder: m.GitP8CommentPlaceholder(),
				CancelLabel: m.GitP8CommentCancel(),
				SaveLabel:   m.GitP8CommentSave(),
				OnCancel: func() {
					setDiffDraft(st, nil)
					ds.SetSelectedLines(editor.DiffLineRange{}, false)
					ac.Invalidate()
				},
				OnSave: func() {
					body := strings.TrimSpace(draft.text)
					if body == "" {
						return
					}
					if draft.editingID != "" {
						gitDiffComments.Update(root, draft.editingID, body)
					} else {
						anchor, excerpt := buildDiffCommentExcerpt(entry, draft.side, draft.startLine, draft.endLine)
						storedPath := scopedDiffCommentPath(item.Key, item.Path)
						gitDiffComments.Add(root, diffstream.DiffComment{
							Path:       storedPath,
							Side:       draft.side,
							StartLine:  draft.startLine,
							EndLine:    draft.endLine,
							AnchorKey:  diffstream.BuildRowKey(storedPath, draft.side, draft.endLine, anchor),
							AnchorText: anchor,
							Excerpt:    excerpt,
							Body:       body,
						})
					}
					setDiffDraft(st, nil)
					ds.SetSelectedLines(editor.DiffLineRange{}, false)
					ac.Invalidate()
				},
			})
			return
		}
		if strings.HasPrefix(keyStr, "cm:") {
			id := strings.TrimPrefix(keyStr, "cm:")
			cm, ok := commentByID[id]
			if !ok {
				return
			}
			diffstream.CommentCard(ac, p, diffstream.CommentCardSpec{
				Key:        fmt.Sprintf("git-dc-card-%d-%s", tabID, cm.ID),
				RangeLabel: cm.LineRangeLabel(),
				Body:       cm.Body,
				Stale:      cm.Stale,
				StaleLabel: m.GitP8CommentStale(),
				EditTip:    m.GitP8CommentEdit(),
				DeleteTip:  m.GitP8CommentDelete(),
				OnEdit: func() {
					setDiffDraft(st, &diffCommentDraft{
						repoRoot:   root,
						itemKey:    item.Key,
						path:       cleanDiffCommentPath(cm.Path),
						side:       cm.Side,
						startLine:  cm.StartLine,
						endLine:    cm.EndLine,
						editingID:  cm.ID,
						text:       cm.Body,
						needsFocus: true,
					})
					ac.Invalidate()
				},
				OnDelete: func() {
					gitDiffComments.Delete(root, cm.ID)
					ac.Invalidate()
				},
			})
		}
	}
}

// resolveGitTabOwnerSessionID 优先返回独立弹出窗的 OwnerSessionID 或所属会话面板 ID，避免跨会话串发 Diff 评论。
func (a *view) resolveGitTabOwnerSessionID(tab *state.PanelTab) (sessionID string, popout bool) {
	if tab != nil {
		for _, pw := range a.PanelWindows {
			if pw != nil && pw.Tab == tab {
				if sid := strings.TrimSpace(pw.OwnerSessionID); sid != "" {
					return sid, true
				}
				return a.CurrentID, true
			}
		}
		for sid, sp := range a.SessionPanels {
			if sp == nil || strings.TrimSpace(sid) == "" {
				continue
			}
			for _, t := range sp.Tabs {
				if t == tab {
					return strings.TrimSpace(sid), false
				}
			}
		}
	}
	return a.CurrentID, false
}
