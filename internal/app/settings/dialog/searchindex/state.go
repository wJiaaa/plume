// state.go 定义「设置 › 网页搜索」与「设置 › 索引库与语言服务」两页的独立状态树、槽位取回与焦点管理。
package searchindex

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/lsp"
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/core/commands/symbols"
)

// WebSearchState 维护网页搜索页的脱敏视图缓存、单开密钥编辑抽屉、草稿、FocusBind 焦点与确认弹窗状态。
type WebSearchState struct {
	Loaded       bool
	LoadedPath   string
	View         websearch.SettingsView
	LoadError    string
	ActionError  string
	StatusNotice string

	ExpandedKey     websearch.KeyID
	FocusField      string
	DraftKeys       map[websearch.KeyID]string
	KeyHandles      map[websearch.KeyID]*ui.Handle
	ShowPlain       map[websearch.KeyID]bool
	ConfirmClearKey websearch.KeyID
	LastSavedKey    websearch.KeyID
	LastSavedAt     time.Time
}

// WebSearchStateFor 从 *any 槽位惰性初始化并取回 *WebSearchState。
func WebSearchStateFor(slot *any) *WebSearchState {
	if slot == nil {
		st := &WebSearchState{}
		st.EnsureInit()
		return st
	}
	if existing, ok := (*slot).(*WebSearchState); ok && existing != nil {
		existing.EnsureInit()
		return existing
	}
	st := &WebSearchState{}
	st.EnsureInit()
	*slot = st
	return st
}

// EnsureInit 初始化密钥草稿与 Handle 字典，避免零值指针空引用。
func (s *WebSearchState) EnsureInit() {
	if s == nil {
		return
	}
	if s.DraftKeys == nil {
		s.DraftKeys = make(map[websearch.KeyID]string, len(websearch.KeyIDs))
	}
	if s.KeyHandles == nil {
		s.KeyHandles = make(map[websearch.KeyID]*ui.Handle, len(websearch.KeyIDs))
	}
	for _, id := range websearch.KeyIDs {
		if s.KeyHandles[id] == nil {
			s.KeyHandles[id] = &ui.Handle{}
		}
	}
	if s.ShowPlain == nil {
		s.ShowPlain = make(map[websearch.KeyID]bool, len(websearch.KeyIDs))
	}
}

// Invalidate 失效脱敏视图缓存，下次渲染重新从 SettingsStore 读取。
func (s *WebSearchState) Invalidate() {
	if s != nil {
		s.Loaded = false
	}
}

// HasChildOverlay 报告当前是否打开了密钥清除确认弹窗。
func (s *WebSearchState) HasChildOverlay() bool {
	return s != nil && s.ConfirmClearKey != ""
}

// ResetOverlays 清理弹窗与输入框焦点状态。
func (s *WebSearchState) ResetOverlays() {
	if s == nil {
		return
	}
	s.ConfirmClearKey = ""
	s.FocusField = ""
	s.ExpandedKey = ""
}

// IndexState 维护符号索引统计快照、试搜输入/结果、FocusBind 焦点与 LSP 探测缓存。
type IndexState struct {
	SelectedWorkspace string
	ProjectMenuOpen   bool
	ProjectAnchor     ui.Handle

	LoadedWorkspace string
	Stats           symbols.IndexStats
	HasStats        bool
	StatsError      string
	Rebuilding      bool

	FocusField   string
	Query        string
	SearchHandle ui.Handle
	LastQuery    string
	QueryHint    string
	SearchError  string
	Searching    bool
	Result       symbols.SearchResult
	HasResult    bool

	LSPLoaded      bool
	LSPProbing     bool
	LSPStatuses    []LSPProbeStatus
	ExpandedLSP    map[lsp.Language]bool
	LastCopiedText string
	LastCopiedAt   time.Time

	rebuildGen    uint64
	rebuildCancel context.CancelFunc
	searchGen     uint64
	searchCancel  context.CancelFunc
	lspGen        uint64
	lspCancel     context.CancelFunc
}

// IndexStateFor 从 *any 槽位惰性初始化并取回 *IndexState。
func IndexStateFor(slot *any) *IndexState {
	if slot == nil {
		return &IndexState{}
	}
	if existing, ok := (*slot).(*IndexState); ok && existing != nil {
		return existing
	}
	st := &IndexState{}
	*slot = st
	return st
}

// SelectWorkspace 切换索引库与 LSP 概览绑定的工作区，并重置旧工作区缓存与试搜结果。
func (s *IndexState) SelectWorkspace(rootPath string) {
	if s == nil {
		return
	}
	clean := strings.TrimSpace(rootPath)
	s.ProjectMenuOpen = false
	if s.SelectedWorkspace == clean {
		return
	}
	s.SelectedWorkspace = clean
	s.cancelAsyncOps()
	s.LoadedWorkspace = ""
	s.HasStats = false
	s.Stats = symbols.IndexStats{}
	s.StatsError = ""
	s.HasResult = false
	s.Result = symbols.SearchResult{}
	s.LastQuery = ""
	s.QueryHint = ""
	s.SearchError = ""
	s.LSPLoaded = false
	s.LSPStatuses = nil
	s.ExpandedLSP = nil
	s.LastCopiedText = ""
	s.LastCopiedAt = time.Time{}
}

// Invalidate 失效统计与 LSP 探测缓存，并取消在途旧探测。
func (s *IndexState) Invalidate() {
	if s == nil {
		return
	}
	s.LoadedWorkspace = ""
	s.LSPLoaded = false
	s.LSPProbing = false
	s.lspGen++
	if s.lspCancel != nil {
		s.lspCancel()
		s.lspCancel = nil
	}
}

func (s *IndexState) cancelAsyncOps() {
	s.rebuildGen++
	if s.rebuildCancel != nil {
		s.rebuildCancel()
		s.rebuildCancel = nil
	}
	s.Rebuilding = false

	s.searchGen++
	if s.searchCancel != nil {
		s.searchCancel()
		s.searchCancel = nil
	}
	s.Searching = false

	s.lspGen++
	if s.lspCancel != nil {
		s.lspCancel()
		s.lspCancel = nil
	}
	s.LSPProbing = false
}

// HasChildOverlay 报告当前是否打开了工作区下拉菜单。
func (s *IndexState) HasChildOverlay() bool {
	return s != nil && s.ProjectMenuOpen
}

// ResetOverlays 关闭工作区下拉、收起 LSP 安装抽屉并取消试搜框聚焦。
func (s *IndexState) ResetOverlays() {
	if s == nil {
		return
	}
	s.ProjectMenuOpen = false
	s.FocusField = ""
	s.ExpandedLSP = nil
}

// ToggleLSPExpanded 切换指定语言未安装指引抽屉的展开状态。
func (s *IndexState) ToggleLSPExpanded(lang lsp.Language) {
	if s == nil {
		return
	}
	if s.ExpandedLSP == nil {
		s.ExpandedLSP = make(map[lsp.Language]bool)
	}
	s.ExpandedLSP[lang] = !s.ExpandedLSP[lang]
}
