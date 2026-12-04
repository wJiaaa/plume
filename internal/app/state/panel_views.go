// panel_views.go 定义右侧 Git 面板与多格式文件预览器的共享状态模型与生命周期清理方法。
package state

import (
	"context"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/engines/markdown"
)

type GitPanelView uint8

const (
	GitViewChanges GitPanelView = iota
	GitViewHistory
	GitViewBranches
)

type GitDiffEntry struct {
	Loading   bool
	ErrText   string
	Binary    bool
	SizeBytes int64
	IsDir     bool
	OldEmpty  bool
	NewEmpty  bool
	DiffState *editor.DiffState
	Fit       bool
	Gen       int
}

type GitPanelState struct {
	Cwd        string
	View       GitPanelView
	Loading    bool
	Busy       bool
	ErrText    string
	BrokenRepo bool
	Status     gitutil.Status
	Gen        int

	Worktrees      []gitutil.WorktreeRef
	SubRepos       []string
	RepoMenuOpen   bool
	RepoMenuAnchor ui.Handle

	SyncKind   string // "", "pull", "push", "fetch"
	SyncCancel context.CancelFunc

	// 改动视图手风琴展开集、目录树折叠集与单文件 Diff 缓存。
	OpenStaged    map[string]bool
	OpenUnstaged  map[string]bool
	CollapsedDirs map[string]bool
	DiffCache     map[string]*GitDiffEntry
	ChangesScroll ui.ScrollState

	// 改动视图派生缓存（仅在 status 实际写入时递增 statusRev，避免异步刷新期间用新 gen 锁死旧缓存）。
	StatusRev             int
	CachedChangesRev      int
	CachedChangesCount    int
	CachedStagedItems     []gitutil.DiffItem
	CachedStagedAdded     int
	CachedStagedRemoved   int
	CachedUnstagedItems   []gitutil.DiffItem
	CachedUnstagedAdded   int
	CachedUnstagedRemoved int
	CachedStagedTree      *gitutil.TreeNode
	CachedUnstagedTree    *gitutil.TreeNode

	// 提交与推送弹窗状态（对齐 Electron CommitPushDialog）。
	CommitDialogOpen      bool
	CommitMsg             string
	CommitInput           ui.Handle
	CommitIncludeUnstaged bool
	CommitTargetNew       bool
	CommitNewBranch       string
	CommitNewBranchInput  ui.Handle
	CommitBranchMenuOpen  bool
	CommitBranchAnchor    ui.Handle
	CommitAction          string // "", "commit", "commitAndPush", "push"

	// 危险操作确认弹窗状态。
	DiscardConfirm      *gitutil.FileChange
	DeleteBranchConfirm string

	// 历史视图状态。
	HistoryLoaded      bool
	HistoryLoading     bool
	HistoryGen         int
	Commits            []gitutil.CommitEntry
	CommitsRev         int
	CachedGraphRev     int
	CachedGraphCount   int
	CachedGraphHeadSHA string
	CachedGraphRows    []gitutil.GraphRow
	CachedGraphWidths  []float32
	HistoryScroll      ui.ScrollState
	ExpandedCommit     string
	CommitFilesLoading bool
	CommitFilesGen     int
	CommitFiles        []gitutil.RefFileChange
	CommitOpenFiles    map[string]bool

	// 分支视图状态。
	BranchesLoaded   bool
	BranchesLoading  bool
	BranchesGen      int
	Branches         gitutil.BranchList
	BranchesScroll   ui.ScrollState
	CreatingBranch   bool
	NewBranchName    string
	NewBranchInput   ui.Handle
	CompareBase      string
	CompareHead      string
	CompareLoading   bool
	CompareGen       int
	CompareFiles     []gitutil.RefFileChange
	CompareOpenFiles map[string]bool
}

func (st *GitPanelState) EnsureMaps() {
	if st.OpenStaged == nil {
		st.OpenStaged = map[string]bool{}
	}
	if st.OpenUnstaged == nil {
		st.OpenUnstaged = map[string]bool{}
	}
	if st.CollapsedDirs == nil {
		st.CollapsedDirs = map[string]bool{}
	}
	if st.DiffCache == nil {
		st.DiffCache = map[string]*GitDiffEntry{}
	}
	if st.CommitOpenFiles == nil {
		st.CommitOpenFiles = map[string]bool{}
	}
	if st.CompareOpenFiles == nil {
		st.CompareOpenFiles = map[string]bool{}
	}
}

type PreviewMode int

const (
	PreviewLoading PreviewMode = iota
	PreviewCode
	PreviewMarkdown
	PreviewImage
	PreviewVideo
	PreviewAudio
	PreviewPDF
	PreviewBinary
	PreviewError
)

// PreviewFallbackReason 细分 PreviewBinary 兜底卡的具体原因，避免图片超限或损坏误报文本提示。
type PreviewFallbackReason int

const (
	PreviewFallbackBinary PreviewFallbackReason = iota
	PreviewFallbackImageTooLarge
	PreviewFallbackImageDecodeFailed
)

// PreviewTextSlice 表示大文本流式预览当前展示的文件片段位置。
type PreviewTextSlice int

const (
	PreviewSliceFull PreviewTextSlice = iota
	PreviewSliceHead
	PreviewSliceTail
)

type PreviewPanelState struct {
	Path             string
	RelPath          string
	Mode             PreviewMode
	ShowSource       bool // Markdown 预览模式下切换渲染/源码
	Wrap             bool
	SizeBytes        int64
	Text             string
	Ed               *editor.State
	Bitmap           *ui.Bitmap
	ImgW, ImgH       int
	ImgScaled        bool                  // 图片位图是否已按预览上限降采样
	FallbackReason   PreviewFallbackReason // PreviewBinary 模式下的细分原因
	TextTruncated    bool                  // 大文本是否仅加载部分窗口
	TextSlice        PreviewTextSlice      // 大文本当前展示片段（开头/末尾/完整）
	TextShownBytes   int64                 // 大文本当前窗口实际载入的字节数
	TextForceFull    bool                  // 用户是否显式请求全量加载（仅 ≤ MaxPreviewForceFullTextBytes 生效）
	VideoPlayer      *ui.VideoPlayer
	AudioPlayer      *audio.Player
	AudioFile        *os.File
	PdfWebView       *mygo.WebView
	PdfWebViewFailed bool
	PdfFallbackTried bool
	NewWebView       func(mygo.WebViewOptions) (*mygo.WebView, error)
	ErrText          string
	LoadGen          int
	LoadCtx          context.Context
	LoadCancel       context.CancelFunc
	TargetLine       int
	PendingScrollY   float32
	ScrollState      ui.ScrollState
	// md 按预览标签页持久保留 Markdown 选项与图片缓存，避免每帧新建触发重复读盘重绘死循环。
	Md markdown.Options
}

func (st *PreviewPanelState) StopLoad() {
	if st == nil {
		return
	}
	st.LoadGen++
	if st.LoadCancel != nil {
		st.LoadCancel()
		st.LoadCancel = nil
	}
}

func (st *PreviewPanelState) CleanupMedia() {
	if st == nil {
		return
	}
	if st.VideoPlayer != nil {
		st.VideoPlayer.Close()
		st.VideoPlayer = nil
	}
	if st.AudioPlayer != nil {
		st.AudioPlayer.Close()
		st.AudioPlayer = nil
	}
	if st.AudioFile != nil {
		_ = st.AudioFile.Close()
		st.AudioFile = nil
	}
	if st.PdfWebView != nil {
		if !st.PdfWebView.IsDestroyed() {
			st.PdfWebView.Destroy()
		}
		st.PdfWebView = nil
	}
}

// panelHeaderState 聚合右侧面板顶栏的瞬态交互状态：全屏开关、自动滚入视野、横滚渐隐同步、普通滚轮平滑与中键关闭。
