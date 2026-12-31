// panel_terminal_leaf.go 定义终端面板按 tabID 自治的私有运行态表、statewf.LeafPanel 四方法生命周期及目录内空闲复用/新建终端入口。
package terminal

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
)

// TerminalFactory 创建终端实例，默认使用 terminal.New，测试可替换为自定义 shell 或故障替身。
type TerminalFactory func(opts terminal.Options) (*terminal.Terminal, error)

// TabState 持有单个终端面板标签的完整私有运行态（主线程独占，零互斥锁）。
type TabState struct {
	ID                  int
	Owner               statewf.PanelOwnerKey
	Number              int
	Gen                 int
	Dir                 string
	DirIsFallbackHome   bool
	Dialect             bgjobs.TerminalShellDialect
	Term                *terminal.Terminal
	Title               string
	ShellStatus         terminal.ShellStatus
	CustomTitle         string
	Exited              bool
	ExitCode            int
	InitErr             string
	SearchOpen          bool
	SearchBar           *form.FindBarElement
	SearchStatus        terminal.SearchStatus
	searchQuerySig      *ui.Signal[string]
	TermDarkMix         float32
	TermDarkMixSet      bool
	TermThemeBg         s.Color
	TermThemeFg         s.Color
	TermFontFamily      string
	TermFontSize        float32
	TermCopyOnSelect    terminal.CopyOnSelect
	TermCopyOnSelectSet bool
	Handle              ui.Element
	uiCtx               *ui.Context
	Visible             bool
	linkSearchGen       uint64
	linkSearchCancel    context.CancelFunc
}

// SearchQuerySignal 返回终端查找查询词的单一响应式信号源（零值安全惰性初始化）。
func (st *TabState) SearchQuerySignal() *ui.Signal[string] {
	if st == nil {
		return nil
	}
	if st.searchQuerySig == nil {
		st.searchQuerySig = ui.NewSignal("")
	}
	return st.searchQuerySig
}

func (st *TabState) setSearchQuery(q string) {
	if st == nil {
		return
	}
	if q == "" && st.searchQuerySig == nil {
		return
	}
	st.SearchQuerySignal().Set(q)
}

func cancelLinkSearch(st *TabState) {
	if st == nil {
		return
	}
	st.linkSearchGen++
	if st.linkSearchCancel != nil {
		st.linkSearchCancel()
		st.linkSearchCancel = nil
	}
}

type terminalRestoreBlobV1 struct {
	Dir         string `json:"dir,omitempty"`
	CustomTitle string `json:"customTitle,omitempty"`
}

var _ statewf.LeafPanel = (*Leaf)(nil)

// Leaf 实现终端面板的 statewf.LeafPanel 四方法生命周期契约（主线程独占）。
type Leaf struct {
	v *view
	h *Host
}

// NewLeaf 创建终端叶子面板生命周期控制器；所有运行态由 h 私有表托管。
func NewLeaf(a *state.App, h *Host) *Leaf {
	host := h.orEmpty()
	return &Leaf{
		v: newView(a, host),
		h: host,
	}
}

// Restore 校验身份引用与恢复版本，解码 v1 RestoreBlob 并在私有运行态表中建立或重建终端 PTY。
func (l *Leaf) Restore(ref statewf.PanelTabRef, version int, blob json.RawMessage) error {
	if !ref.Valid() {
		return fmt.Errorf("terminal: invalid panel tab ref (id=%d kind=%q)", ref.ID, ref.Kind)
	}
	if version != 0 && version != statewf.PanelRestoreVersionV1 {
		return fmt.Errorf("terminal: unsupported restore version %d", version)
	}
	var payload terminalRestoreBlobV1
	if err := stateprefs.DecodePanelRestoreBlob(blob, &payload); err != nil {
		return fmt.Errorf("terminal: decode restore blob: %w", err)
	}

	st := l.h.ensureTab(ref)
	if st.Term != nil {
		// 因为同一 tabID 重复 Restore 必须保持幂等且不泄漏旧 PTY，所以重启前先停止旧终端。
		l.v.stopTerminal(st)
	}
	st.Owner = ref.Owner.Normalized()
	st.Dir = strings.TrimSpace(payload.Dir)
	st.DirIsFallbackHome = false
	st.CustomTitle = strings.TrimSpace(payload.CustomTitle)
	st.SearchOpen = false
	st.SearchBar = nil
	st.setSearchQuery("")
	st.SearchStatus = terminal.SearchStatus{}
	st.Visible = true
	l.v.startTerminal(st)
	return nil
}

// Snapshot 在持久化边界导出指定终端标签的纯值 v1 快照；未找到该标签时返回 false。
func (l *Leaf) Snapshot(tabID int) (statewf.PanelLeafSnapshot, bool) {
	st := l.h.tab(tabID)
	if st == nil {
		return statewf.PanelLeafSnapshot{}, false
	}
	dir := strings.TrimSpace(st.Dir)
	if st.DirIsFallbackHome {
		dir = ""
	}
	customTitle := strings.TrimSpace(st.CustomTitle)
	snap := statewf.PanelLeafSnapshot{
		Title:          customTitle,
		RestoreVersion: statewf.PanelRestoreVersionV1,
	}
	if dir != "" || customTitle != "" {
		raw, err := json.Marshal(terminalRestoreBlobV1{
			Dir:         dir,
			CustomTitle: customTitle,
		})
		if err == nil {
			snap.RestoreBlob = raw
		}
	}
	return snap, true
}

// SetVisible 更新终端标签的显隐态，保持活 PTY 零中断运行。
func (l *Leaf) SetVisible(tabID int, visible bool) {
	st := l.h.tab(tabID)
	if st == nil {
		return
	}
	st.Visible = visible
}

// Dispose 彻底停止并释放指定终端标签的 PTY 进程、取消后台链接检索、移除私有运行态表项并清理关联托管元数据（幂等）。
func (l *Leaf) Dispose(tabID int) {
	if tabID <= 0 {
		return
	}
	if st := l.h.tab(tabID); st != nil {
		cancelLinkSearch(st)
		l.v.stopTerminal(st)
		st.SearchOpen = false
		st.SearchBar = nil
		st.setSearchQuery("")
		st.Visible = false
		delete(l.h.tabs, tabID)
		l.v.notifyTerminalMetaAndFrame()
	}
	l.h.notifyDisposed(tabID)
}

func (h *Host) ensureTabs() {
	if h.tabs == nil {
		h.tabs = map[int]*TabState{}
	}
}

func (h *Host) tab(tabID int) *TabState {
	if h == nil || tabID <= 0 || h.tabs == nil {
		return nil
	}
	return h.tabs[tabID]
}

func (h *Host) allocNumber() int {
	h.nextNum++
	return h.nextNum
}

func (h *Host) ensureTab(ref statewf.PanelTabRef) *TabState {
	h.ensureTabs()
	if st := h.tabs[ref.ID]; st != nil {
		if st.Number <= 0 {
			st.Number = h.allocNumber()
		}
		return st
	}
	st := &TabState{
		ID:      ref.ID,
		Owner:   ref.Owner.Normalized(),
		Number:  h.allocNumber(),
		Visible: true,
	}
	h.tabs[ref.ID] = st
	return st
}

func (h *Host) registerDisposeHook(fn func(tabID int)) {
	if h == nil || fn == nil {
		return
	}
	h.disposeHooks = append(h.disposeHooks, fn)
}

func (h *Host) notifyDisposed(tabID int) {
	if h == nil || tabID <= 0 {
		return
	}
	for _, fn := range h.disposeHooks {
		if fn != nil {
			fn(tabID)
		}
	}
}

// sessionTabIDs 返回目标会话的终端标签 ID 列表；优先经宿主回调查询，未配置时按私有表归属会话排序回退。
func (h *Host) sessionTabIDs(sessionID, currentSessionID string) []int {
	if h == nil {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	if h.SessionTerminalTabIDs != nil {
		return h.SessionTerminalTabIDs(sid)
	}
	cur := strings.TrimSpace(currentSessionID)
	ids := make([]int, 0, len(h.tabs))
	for id, st := range h.tabs {
		if st == nil {
			continue
		}
		ownerSID := strings.TrimSpace(st.Owner.SessionID)
		if sid == "" || ownerSID == sid || (ownerSID == "" && sid == cur) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func isLiveTab(st *TabState) bool {
	return st != nil && !st.Exited && st.Term != nil
}

func isElementFocused(el ui.Element) bool {
	if !el.Valid() {
		return false
	}
	return ui.Untrack(el.Focused)
}

func isPopoutOwner(owner statewf.PanelOwnerKey) bool {
	winID := strings.TrimSpace(owner.WindowID)
	return winID != "" && winID != state.MainWindowID
}

var sendTerminalCD = func(st *TabState, cmdline string) bool {
	if st == nil || st.Term == nil || cmdline == "" {
		return false
	}
	st.Term.Send([]byte(cmdline + "\r"))
	return true
}

func (a *view) tabDialect(st *TabState) bgjobs.TerminalShellDialect {
	if st != nil && st.Dialect != "" {
		return st.Dialect
	}
	prefShell := ""
	if a != nil && a.app != nil {
		prefShell = ui.Untrack(a.app.Prefs.TerminalShell)
	}
	return resolveTerminalShell(prefShell, runtime.GOOS, nil).Dialect
}

// findReusableLiveTab 查找当前会话主窗内可安全复用且空闲的存活终端，
// 严格排除已弹出独立副窗与正在执行前景程序/处于备用屏的忙碌终端，避免向忙碌前台或副窗误灌 stdin。
func (a *view) findReusableLiveTab(sessionID string) *TabState {
	isCandidate := func(st *TabState) bool {
		return isLiveTab(st) && !isPopoutOwner(st.Owner) && isTermIdle(st.Term, st.Title, st.Dir)
	}
	if a.host.ActiveTerminalTabID != nil {
		if active := a.host.tab(a.host.ActiveTerminalTabID()); isCandidate(active) {
			return active
		}
	}
	for _, id := range a.host.sessionTabIDs(sessionID, a.app.PanelSessionID()) {
		if st := a.host.tab(id); isCandidate(st) {
			return st
		}
	}
	return nil
}

func (a *view) openInDir(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	cleanDir := filepath.Clean(dir)
	a.closePanelAddMenu()
	sid := a.app.PanelSessionID()
	if existing := a.findReusableLiveTab(sid); existing != nil {
		if cdCmd, err := bgjobs.FormatTerminalCDCommand(a.tabDialect(existing), cleanDir); err == nil {
			if a.host.RevealTab != nil {
				a.host.RevealTab(sid, existing.ID)
			}
			existing.Dir = cleanDir
			existing.DirIsFallbackHome = false
			sendTerminalCD(existing, cdCmd)
			a.notifyPersist(existing.ID)
			a.notifyTerminalMetaAndFrame()
			a.focusElementDeferred(existing, &existing.Handle)
			return
		}
		// 若 cmd.exe 对该目录触发 fail-closed 拒接，则不灌入危险 cd，改为直接按 OS Dir 新建终端。
	}

	if a.host.OpenTerminalTab == nil {
		return
	}
	var st *TabState
	if _, ok := a.host.OpenTerminalTab(sid, true, func(ref statewf.PanelTabRef) error {
		a.startTab(ref, cleanDir)
		st = a.host.tab(ref.ID)
		return nil
	}); !ok {
		a.notifyPanel()
		return
	}
	a.notifyPanel()
	if st != nil && st.Term != nil {
		a.focusElementDeferred(st, &st.Handle)
	}
}

func (a *view) startTab(ref statewf.PanelTabRef, dir string) {
	if !ref.Valid() {
		return
	}
	st := a.host.ensureTab(ref)
	if st.Term != nil {
		a.stopTerminal(st)
	}
	if owner := ref.Owner.Normalized(); owner != (statewf.PanelOwnerKey{}) {
		st.Owner = owner
	}
	if trimmed := strings.TrimSpace(dir); trimmed != "" {
		st.Dir = trimmed
		st.DirIsFallbackHome = false
	}
	a.startTerminal(st)
}

func tabDisplayLabelForState(st *TabState, m locales.Messages) string {
	if st == nil {
		return m.PanelTerminalTabTitle(1)
	}
	base := strings.TrimSpace(st.CustomTitle)
	if base == "" {
		num := st.Number
		if num <= 0 {
			num = 1
		}
		base = m.PanelTerminalTabTitle(num)
	}
	if st.Exited {
		return base
	}
	// 当 Shell Integration 已明确回报空闲提示符时，不从自定义 prompt 标题猜测前台程序名。
	if tabShellStatus(st).Phase == terminal.ShellIdle {
		return base
	}
	if proc := extractTerminalProcessNameForDir(st.Title, st.Dir); proc != "" {
		return base + " · " + proc
	}
	return base
}

func tabShellStatus(st *TabState) terminal.ShellStatus {
	if st == nil {
		return terminal.ShellStatus{}
	}
	if st.Term != nil {
		if live := st.Term.ShellStatus(); live.Phase != terminal.ShellUnknown {
			return live
		}
	}
	return st.ShellStatus
}

func (a *view) closePanelAddMenu() {
	if a != nil && a.app != nil && a.app.Host.ClosePanelAddMenu != nil {
		a.app.Host.ClosePanelAddMenu()
	}
}

func (a *view) notifyPopoutWindows() {
	a.app.NotifyPopoutWindows()
}

func (a *view) notifyPersist(tabID int) {
	if a.host.OnPersistNeeded != nil && tabID > 0 {
		a.host.OnPersistNeeded(tabID)
	}
}

func (a *view) notifyPanel() {
	if a != nil && a.app != nil {
		a.app.PanelSignals().BumpTerminal()
	}
}

func (a *view) notifyTerminalMetaAndFrame() {
	if a != nil && a.app != nil {
		ps := a.app.PanelSignals()
		ps.BumpTerminal()
		ps.BumpTabMeta()
		ps.BumpFrame()
	}
}
