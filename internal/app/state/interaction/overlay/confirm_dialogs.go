// confirm_dialogs.go 承载窗口级二次确认与重命名弹窗（ConfirmDialogsUIState）的数据结构与单源响应式读写入口。
package overlay

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// StoragePurgeConfirmState 保存存储按时间清理确认弹窗的冻结范围与异步数量预览状态。
type StoragePurgeConfirmState struct {
	Days         int
	Start, End   string
	CutoffMs     int64
	StartMs      int64
	EndMs        int64
	Loading      bool
	PreviewReady bool
	RootCount    int
	ChildCount   int
	PreviewErr   string
}

// FileDeleteConfirmState 保存文件永久删除二次确认弹窗的纯值路径集合。
type FileDeleteConfirmState struct {
	Paths []string
}

// FileConflictConfirmState 保存文件移动/复制同名冲突替换确认弹窗的纯值目标信息。
type FileConflictConfirmState struct {
	Srcs   []string
	DstDir string
	Cut    bool
	Name   string
}

// TerminalCloseConfirmState 保存运行中终端关闭二次确认弹窗的纯身份目标。
type TerminalCloseConfirmState struct {
	TabID int
	Title string
}

// TerminalRenameState 保存终端标签重命名弹窗的草稿与输入框引用。
type TerminalRenameState struct {
	TabID       int
	Draft       string
	InputHandle ui.Element
}

// ModelSwitchConfirmState 保存活跃回合中切换模型触发的二次确认目标信息。
type ModelSwitchConfirmState struct {
	SessionID string
	ModelIdx  int
	ModelID   string
	ModelName string
}

// BypassConfirmState 描述「开启完全访问？」二次确认弹窗的不可变作用域目标（nil 表示关闭）。
// 显式区分单对话覆盖（IsGlobal=false，绑定窗口/窗格/目标会话与单调代际防串台）与全局默认切换（IsGlobal=true）。
type BypassConfirmState struct {
	IsGlobal        bool
	WindowID        string
	PaneID          string
	TargetSessionID string
	Generation      uint64
}

// RevertConfirmState 保存消息撤回二次确认弹窗的目标会话、消息序号与回填草稿预览。
type RevertConfirmState struct {
	SessionID string
	Seq       int
	Preview   string
	Restore   string
}

// RetryConfirmState 是重试确认请求的不可变目标，nil 请求表示关闭。
type RetryConfirmState struct {
	PaneID    string
	SessionID string
}

// ConfirmDialogsUIState 聚合单个窗口的全部二次确认弹窗、重命名弹窗及目标窗格归属（主线程独占）。
type ConfirmDialogsUIState struct {
	revert                 *RevertConfirmState
	retry                  *RetryConfirmState
	bypass                 *BypassConfirmState
	bypassConfirmGen       uint64
	terminalClose          *TerminalCloseConfirmState
	terminalRename         *TerminalRenameState
	storagePurge           *StoragePurgeConfirmState
	ArchivedBatchDeleteIDs []string
	fileDelete             *FileDeleteConfirmState
	fileConflict           *FileConflictConfirmState
	modelSwitch            *ModelSwitchConfirmState
	quit                   bool
	TargetPaneID           string
	TargetSessionID        string
	ForkingSession         bool

	storagePurgeSig        *ui.Signal[*StoragePurgeConfirmState]
	storagePurgeRev        *ui.Signal[uint64]
	archivedBatchDeleteRev *ui.Signal[uint64]
	terminalCloseSig       *ui.Signal[*TerminalCloseConfirmState]
	terminalRenameSig      *ui.Signal[*TerminalRenameState]
	fileDeleteSig          *ui.Signal[*FileDeleteConfirmState]
	fileConflictSig        *ui.Signal[*FileConflictConfirmState]
	modelSwitchSig         *ui.Signal[*ModelSwitchConfirmState]
	bypassSig              *ui.Signal[*BypassConfirmState]
	revertSig              *ui.Signal[*RevertConfirmState]
	retrySig               *ui.Signal[*RetryConfirmState]
	quitSig                *ui.Signal[bool]
}

// NextBypassConfirmGen 递增并返回本窗口完全访问确认弹窗的单调代际号，用于防止过期或重复确认串台。
func (c *ConfirmDialogsUIState) NextBypassConfirmGen() uint64 {
	if c == nil {
		return 0
	}
	c.bypassConfirmGen++
	return c.bypassConfirmGen
}

// BypassConfirmGen 非追踪返回本窗口当前已分配的完全访问确认弹窗代际号。
func (c *ConfirmDialogsUIState) BypassConfirmGen() uint64 {
	if c == nil {
		return 0
	}
	return c.bypassConfirmGen
}

// PeekStoragePurge 非追踪读取存储清理确认弹窗状态指针。
func (c *ConfirmDialogsUIState) PeekStoragePurge() *StoragePurgeConfirmState {
	if c == nil {
		return nil
	}
	return c.storagePurge
}

// HasStorageConfirmOpen 非追踪报告本窗口是否存在存储清理或已归档批量删除确认弹窗（零信号订阅）。
func (c *ConfirmDialogsUIState) HasStorageConfirmOpen() bool {
	return c != nil && (c.storagePurge != nil || len(c.ArchivedBatchDeleteIDs) > 0)
}

// WatchStorageConfirmOpen 响应式订阅存储清理与已归档批量删除确认弹窗信号并报告是否打开。
func (c *ConfirmDialogsUIState) WatchStorageConfirmOpen() bool {
	if c == nil {
		return false
	}
	if kit.WatchLazySignal(&c.storagePurgeSig, c.storagePurge) != nil {
		return true
	}
	_ = kit.EnsureRevSignal(&c.archivedBatchDeleteRev).Get()
	return len(c.ArchivedBatchDeleteIDs) > 0
}

// WatchStoragePurge 响应式订阅并返回当前存储清理确认状态（含异步预览进度/计数更新）。
func (c *ConfirmDialogsUIState) WatchStoragePurge() *StoragePurgeConfirmState {
	if c == nil {
		return nil
	}
	cur := kit.WatchLazySignal(&c.storagePurgeSig, c.storagePurge)
	_ = kit.EnsureRevSignal(&c.storagePurgeRev).Get()
	return cur
}

// SetStoragePurge 在主线程打开、替换或关闭存储清理确认弹窗，并同步原生信号。
func (c *ConfirmDialogsUIState) SetStoragePurge(req *StoragePurgeConfirmState) {
	if c == nil {
		return
	}
	if kit.SetLazySignal(&c.storagePurge, &c.storagePurgeSig, req) {
		kit.BumpExistingRev(c.storagePurgeRev)
	}
}

// NotifyStoragePurgeUpdated 在异步预览结果回写至当前 StoragePurge 后递增修订号唤醒弹窗内容刷新。
func (c *ConfirmDialogsUIState) NotifyStoragePurgeUpdated() {
	if c != nil {
		kit.BumpExistingRev(c.storagePurgeRev)
	}
}

// WatchArchivedBatchDeleteCount 响应式订阅并返回当前待确认批量删除的已归档会话数量。
func (c *ConfirmDialogsUIState) WatchArchivedBatchDeleteCount() int {
	if c == nil {
		return 0
	}
	_ = kit.EnsureRevSignal(&c.archivedBatchDeleteRev).Get()
	return len(c.ArchivedBatchDeleteIDs)
}

// SetArchivedBatchDeleteIDs 在主线程更新待批量删除的已归档会话 ID 列表并递增原生修订信号。
func (c *ConfirmDialogsUIState) SetArchivedBatchDeleteIDs(ids []string) {
	if c == nil {
		return
	}
	wasEmpty := len(c.ArchivedBatchDeleteIDs) == 0
	c.ArchivedBatchDeleteIDs = ids
	if !wasEmpty || len(ids) > 0 {
		kit.BumpExistingRev(c.archivedBatchDeleteRev)
	}
}

// PeekTerminalClose 非追踪读取本窗口运行中终端关闭二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) PeekTerminalClose() *TerminalCloseConfirmState {
	if c == nil {
		return nil
	}
	return c.terminalClose
}

// WatchTerminalClose 响应式订阅本窗口运行中终端关闭二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchTerminalClose() *TerminalCloseConfirmState {
	if c == nil {
		return nil
	}
	return kit.WatchLazySignal(&c.terminalCloseSig, c.terminalClose)
}

// SetTerminalClose 在主线程更新本窗口运行中终端关闭二次确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetTerminalClose(st *TerminalCloseConfirmState) {
	if c != nil {
		kit.SetLazySignal(&c.terminalClose, &c.terminalCloseSig, st)
	}
}

// PeekTerminalRename 非追踪读取本窗口终端标签重命名弹窗状态指针（零信号订阅）。
func (c *ConfirmDialogsUIState) PeekTerminalRename() *TerminalRenameState {
	if c == nil {
		return nil
	}
	return c.terminalRename
}

// WatchTerminalRename 响应式订阅本窗口终端标签重命名弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchTerminalRename() *TerminalRenameState {
	if c == nil {
		return nil
	}
	return kit.WatchLazySignal(&c.terminalRenameSig, c.terminalRename)
}

// SetTerminalRename 在主线程更新本窗口终端标签重命名弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetTerminalRename(st *TerminalRenameState) {
	if c != nil {
		kit.SetLazySignal(&c.terminalRename, &c.terminalRenameSig, st)
	}
}

// PeekFileDelete 非追踪读取本窗口文件永久删除确认弹窗状态指针。
func (c *ConfirmDialogsUIState) PeekFileDelete() *FileDeleteConfirmState {
	if c == nil {
		return nil
	}
	return c.fileDelete
}

// WatchFileDelete 响应式订阅本窗口文件永久删除确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchFileDelete() *FileDeleteConfirmState {
	if c == nil {
		return nil
	}
	return kit.WatchLazySignal(&c.fileDeleteSig, c.fileDelete)
}

// SetFileDelete 在主线程更新本窗口文件永久删除确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetFileDelete(st *FileDeleteConfirmState) {
	if c != nil {
		kit.SetLazySignal(&c.fileDelete, &c.fileDeleteSig, st)
	}
}

// PeekFileConflict 非追踪读取本窗口文件同名冲突替换确认弹窗状态指针。
func (c *ConfirmDialogsUIState) PeekFileConflict() *FileConflictConfirmState {
	if c == nil {
		return nil
	}
	return c.fileConflict
}

// WatchFileConflict 响应式订阅本窗口文件同名冲突替换确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchFileConflict() *FileConflictConfirmState {
	if c == nil {
		return nil
	}
	return kit.WatchLazySignal(&c.fileConflictSig, c.fileConflict)
}

// SetFileConflict 在主线程更新本窗口文件同名冲突替换确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetFileConflict(st *FileConflictConfirmState) {
	if c != nil {
		kit.SetLazySignal(&c.fileConflict, &c.fileConflictSig, st)
	}
}

// WatchFilesConfirmOpen 响应式订阅文件永久删除与同名冲突替换信号并报告是否打开。
func (c *ConfirmDialogsUIState) WatchFilesConfirmOpen() bool {
	if c == nil {
		return false
	}
	if dc := c.WatchFileDelete(); dc != nil && len(dc.Paths) > 0 {
		return true
	}
	return c.WatchFileConflict() != nil
}

// PeekModelSwitch 非追踪读取本窗口模型切换确认弹窗状态指针。
func (c *ConfirmDialogsUIState) PeekModelSwitch() *ModelSwitchConfirmState {
	if c == nil {
		return nil
	}
	return c.modelSwitch
}

// WatchModelSwitch 响应式订阅本窗口模型切换确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchModelSwitch() *ModelSwitchConfirmState {
	if c == nil {
		return nil
	}
	return kit.WatchLazySignal(&c.modelSwitchSig, c.modelSwitch)
}

// SetModelSwitch 在主线程更新本窗口模型切换确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetModelSwitch(st *ModelSwitchConfirmState) {
	if c != nil {
		kit.SetLazySignal(&c.modelSwitch, &c.modelSwitchSig, st)
	}
}

// PeekBypass 非追踪读取本窗口「开启完全访问？」二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) PeekBypass() *BypassConfirmState {
	if c == nil {
		return nil
	}
	return c.bypass
}

// WatchBypass 响应式订阅本窗口「开启完全访问？」二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchBypass() *BypassConfirmState {
	if c == nil {
		return nil
	}
	return kit.WatchLazySignal(&c.bypassSig, c.bypass)
}

// SetBypass 在主线程更新本窗口「开启完全访问？」确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetBypass(st *BypassConfirmState) {
	if c != nil {
		kit.SetLazySignal(&c.bypass, &c.bypassSig, st)
	}
}

// PeekRevert 非追踪读取本窗口消息撤回二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) PeekRevert() *RevertConfirmState {
	if c == nil {
		return nil
	}
	return c.revert
}

// WatchRevert 响应式订阅本窗口消息撤回二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchRevert() *RevertConfirmState {
	if c == nil {
		return nil
	}
	return kit.WatchLazySignal(&c.revertSig, c.revert)
}

// SetRevert 在主线程更新本窗口消息撤回确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetRevert(st *RevertConfirmState) {
	if c != nil {
		kit.SetLazySignal(&c.revert, &c.revertSig, st)
	}
}

// PeekRetry 非追踪读取本窗口重试回复二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) PeekRetry() *RetryConfirmState {
	if c == nil {
		return nil
	}
	return c.retry
}

// WatchRetry 响应式订阅本窗口重试回复二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchRetry() *RetryConfirmState {
	if c == nil {
		return nil
	}
	return kit.WatchLazySignal(&c.retrySig, c.retry)
}

// SetRetry 在主线程更新本窗口重试回复确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetRetry(st *RetryConfirmState) {
	if c != nil {
		kit.SetLazySignal(&c.retry, &c.retrySig, st)
	}
}

// WatchQuit 响应式订阅「还有任务在运行，仍然退出？」确认弹窗是否打开。
func (c *ConfirmDialogsUIState) WatchQuit() bool {
	if c == nil {
		return false
	}
	return kit.WatchLazySignal(&c.quitSig, c.quit)
}

// SetQuit 在主线程开关退出确认弹窗并同步原生信号。
func (c *ConfirmDialogsUIState) SetQuit(open bool) {
	if c != nil {
		kit.SetLazySignal(&c.quit, &c.quitSig, open)
	}
}

// WatchSessionConfirmOpen 响应式判断完全访问、撤回消息或退出应用的确认弹窗是否有一个打开。
func (c *ConfirmDialogsUIState) WatchSessionConfirmOpen() bool {
	return c.WatchBypass() != nil || c.WatchRevert() != nil || c.WatchQuit()
}

// Reset 原地清空本窗口全部确认弹窗状态，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (c *ConfirmDialogsUIState) Reset() {
	if c == nil {
		return
	}
	// 因为已挂载浮层持有底层信号指针引用，所以通过各 Set* 原地推零值而不覆写结构体。
	c.SetRevert(nil)
	c.SetRetry(nil)
	c.SetBypass(nil)
	c.bypassConfirmGen = 0
	c.SetTerminalClose(nil)
	c.SetTerminalRename(nil)
	c.SetStoragePurge(nil)
	c.SetArchivedBatchDeleteIDs(nil)
	c.SetFileDelete(nil)
	c.SetFileConflict(nil)
	c.SetModelSwitch(nil)
	c.SetQuit(false)
	c.TargetPaneID = ""
	c.TargetSessionID = ""
	c.ForkingSession = false
}
