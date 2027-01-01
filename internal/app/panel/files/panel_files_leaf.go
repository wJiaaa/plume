// panel_files_leaf.go 定义文件树面板私有运行态模型与 statewf.LeafPanel 四方法生命周期实现。
package files

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace"
)

// FileTreeNode 表示文件树中的单个目录或文件节点结构与异步加载态（主线程独占）；目录展开态由 TabState 单源托管。
type FileTreeNode struct {
	Name       string
	Path       string
	IsDir      bool
	Ignored    bool
	Loaded     bool
	Loading    bool
	loadingGen int
	loadSeq    uint64
	LoadErr    string
	Children   []*FileTreeNode
}

// FileSearchMode 区分文件树搜索栏的文件名检索模式与全文内容检索模式。
type FileSearchMode uint8

const (
	// FileSearchModeName 按文件名与相对路径模糊/子串匹配检索。
	FileSearchModeName FileSearchMode = iota
	// FileSearchModeContent 按文件内容流式全文检索（rg --json 优先 + 纯 Go 兜底）。
	FileSearchModeContent
)

// FileSearchHit 表示文件树文件名搜索命中的单条文件路径与相对展示路径。
type FileSearchHit struct {
	Rel  string
	Path string
}

// FileContentMatch 表示文件树内容搜索命中的单行结果与高亮范围。
type FileContentMatch struct {
	Path    string
	Rel     string
	Line    int
	Text    string
	ColFrom int
	ColTo   int
}

// FileContentFileGroup 按文件聚合同一文件下的多条内容搜索命中。
type FileContentFileGroup struct {
	Path    string
	Rel     string
	Matches []FileContentMatch
}

// FileClipboard 保存文件树内的复制/剪切路径列表与剪贴模式。
type FileClipboard struct {
	Paths []string
	Cut   bool
}

// TabState 持有单个文件树面板标签或预览下拉树的完整私有运行态（主线程独占，零互斥锁）。
type TabState struct {
	ID                int
	Owner             statewf.PanelOwnerKey
	Visible           bool
	WatchPaused       bool
	WatchLimitHit     bool
	RootPath          string
	ExtraRoots        []string
	Roots             []*FileTreeNode
	nodeByPath        map[string]*FileTreeNode
	gitIgnoreMatchers map[string]*workspace.IgnoreMatcher
	expandedKeys      *ui.Set[string]
	selectedKeys      *ui.Set[string]
	cursorKey         *ui.Signal[string]
	dragHoverDir      *ui.Signal[string]
	previewOpenPath   *ui.Signal[string]
	searchActiveIdx   *ui.Signal[int]
	anchorPath        string

	Query             string
	PrevQuery         string
	SearchScope       string
	SearchMode        FileSearchMode
	SearchHits        []FileSearchHit
	ContentGroups     []FileContentFileGroup
	SearchTruncated   bool
	Searching         bool
	SearchGen         int
	SearchCancel      context.CancelFunc
	SearchTimer       *time.Timer
	SearchInputHandle ui.Element
	TreeGen           int
	TreeScroll        *ui.ScrollState
	SearchScroll      *ui.ScrollState

	CreatingFile  bool
	CreatingDir   bool
	CreateBaseDir string
	NewFileDraft  string
	NewFileInput  ui.Element

	RenamingPath string
	RenameDraft  string
	RenameInput  ui.Element

	Clipboard       FileClipboard
	DragActivePath  string
	DragDeltaX      float32
	DragDeltaY      float32
	DragSourcePaths []string
	DragHoverDir    string
	DragHoverSince  time.Time
	DragHoverCancel func()
	WatchCancel     context.CancelFunc
	WatchGen        int

	nextOpID      uint64
	opCancels     map[uint64]context.CancelFunc
	lifeCtx       context.Context
	lifeCancel    context.CancelFunc
	watchCtx      context.Context
	searchCtx     context.Context
	isPreviewTree bool
}

// StopWatchers 递增监听世代号并取消当前标签的文件系统监听及在途搜索任务。
func (st *TabState) StopWatchers() {
	if st == nil {
		return
	}
	st.WatchGen++
	if st.WatchCancel != nil {
		st.WatchCancel()
		st.WatchCancel = nil
	}
	st.watchCtx = nil
	st.StopSearch()
}

// StopSearch 递增搜索世代号、停止防抖定时器并取消在途检索协程，使迟到的主线程回调被自动丢弃。
func (st *TabState) StopSearch() {
	if st == nil {
		return
	}
	st.SearchGen++
	if st.SearchTimer != nil {
		st.SearchTimer.Stop()
		st.SearchTimer = nil
	}
	if st.SearchCancel != nil {
		st.SearchCancel()
		st.SearchCancel = nil
	}
	st.searchCtx = nil
	st.Searching = false
}

// CancelOps 取消当前标签下全部在途异步文件操作（由 Dispose 调用，幂等）。
func (st *TabState) CancelOps() {
	if st == nil || len(st.opCancels) == 0 {
		return
	}
	for id, cancel := range st.opCancels {
		if cancel != nil {
			cancel()
		}
		delete(st.opCancels, id)
	}
}

func (st *TabState) beginOp(parent context.Context) (uint64, context.Context) {
	if st == nil {
		return 0, context.Background()
	}
	if parent == nil {
		parent = context.Background()
	}
	st.nextOpID++
	id := st.nextOpID
	ctx, cancel := context.WithCancel(parent)
	if st.opCancels == nil {
		st.opCancels = map[uint64]context.CancelFunc{}
	}
	st.opCancels[id] = cancel
	return id, ctx
}

func (st *TabState) finishOp(id uint64) {
	if st == nil || id == 0 || st.opCancels == nil {
		return
	}
	if cancel, ok := st.opCancels[id]; ok {
		delete(st.opCancels, id)
		if cancel != nil {
			cancel()
		}
	}
}

// AllRoots 返回清洗并去重后的工作区主根目录与额外项目目录列表。
func (st *TabState) AllRoots() []string {
	if st == nil {
		return nil
	}
	var out []string
	if st.RootPath != "" {
		out = append(out, filepath.Clean(st.RootPath))
	}
	for _, r := range st.ExtraRoots {
		c := filepath.Clean(r)
		if c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

type filesRestoreBlobV1 struct {
	Dir string `json:"dir,omitempty"`
}

var _ statewf.LeafPanel = (*Leaf)(nil)

// Leaf 实现文件树面板的 statewf.LeafPanel 四方法生命周期契约（主线程独占）。
type Leaf struct {
	v *view
	h *Host
}

// NewLeaf 创建文件树叶子面板生命周期控制器；所有运行态由 h 私有表托管。
func NewLeaf(a *state.App, h *Host) *Leaf {
	host := h.orEmpty()
	return &Leaf{
		v: newView(a, host),
		h: host,
	}
}

// Restore 校验身份引用与恢复版本，解码 v1 RestoreBlob，建立私有运行态并绑定目录树与文件系统监听。
func (l *Leaf) Restore(ref statewf.PanelTabRef, version int, blob json.RawMessage) error {
	if !ref.Valid() {
		return fmt.Errorf("files: invalid panel tab ref (id=%d kind=%q)", ref.ID, ref.Kind)
	}
	if version != 0 && version != statewf.PanelRestoreVersionV1 {
		return fmt.Errorf("files: unsupported restore version %d", version)
	}
	var payload filesRestoreBlobV1
	if err := stateprefs.DecodePanelRestoreBlob(blob, &payload); err != nil {
		return fmt.Errorf("files: decode restore blob: %w", err)
	}

	owner := ref.Owner.Normalized()
	sid := owner.SessionID
	if sid == "" {
		sid = l.v.app.PanelSessionID()
	}
	dir := strings.TrimSpace(payload.Dir)
	if dir == "" {
		if sid != "" {
			dir = l.v.app.SessionCWD(sid)
		} else {
			dir = l.v.app.PanelSessionCWD()
		}
	}
	var extra []string
	if proj := l.v.app.ProjectForSession(sid); proj != nil {
		extra = proj.ExtraFolders()
	}

	st, _ := l.h.ensureTab(ref)
	st.Owner = owner
	st.Visible = true
	st.WatchPaused = false
	l.v.rebindFilesPanel(st, dir, extra, true)
	// 若同目录幂等重恢复前监听已暂停，此处补齐恢复监听。
	if st.WatchCancel == nil && len(st.AllRoots()) > 0 {
		l.v.startFilesWatchers(st)
	}
	return nil
}

// Snapshot 在持久化边界导出指定文件树标签的纯值 v1 快照；未找到该标签时返回 false。
func (l *Leaf) Snapshot(tabID int) (statewf.PanelLeafSnapshot, bool) {
	st := l.h.tab(tabID)
	if st == nil {
		return statewf.PanelLeafSnapshot{}, false
	}
	snap := statewf.PanelLeafSnapshot{
		RestoreVersion: statewf.PanelRestoreVersionV1,
	}
	if dir := strings.TrimSpace(st.RootPath); dir != "" {
		raw, err := json.Marshal(filesRestoreBlobV1{Dir: dir})
		if err == nil {
			snap.RestoreBlob = raw
		}
	}
	return snap, true
}

// SetVisible 更新文件树标签的显隐态；隐藏时清理拖拽态并暂停搜索与文件监听，重新显示时按需恢复监听。
func (l *Leaf) SetVisible(tabID int, visible bool) {
	st := l.h.tab(tabID)
	if st == nil {
		return
	}
	st.Visible = visible
	if !visible {
		ResetFilesDragState(st)
		st.StopWatchers()
		st.WatchPaused = true
		return
	}
	if st.WatchPaused {
		st.WatchPaused = false
		if len(st.AllRoots()) > 0 {
			l.v.startFilesWatchers(st)
		}
	}
}

// Dispose 彻底清理指定文件树标签的拖拽定时器、搜索、在途文件操作与文件监听并移除私有运行态表项（幂等）。
func (l *Leaf) Dispose(tabID int) {
	if tabID <= 0 {
		return
	}
	st := l.h.tab(tabID)
	if st == nil {
		return
	}
	// 因为后台目录读取可能在销毁后才投递回主线程，所以递增 TreeGen 使在途 loadFileTreeDir 回调失效。
	st.TreeGen++
	ResetFilesDragState(st)
	st.StopWatchers()
	st.CancelOps()
	if st.lifeCancel != nil {
		st.lifeCancel()
		st.lifeCancel = nil
	}
	st.lifeCtx = nil
	st.Visible = false
	st.WatchPaused = false
	delete(l.h.tabs, tabID)
}
