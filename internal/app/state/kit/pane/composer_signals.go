// composer_signals.go 定义窗格级输入框细粒度主线程响应式信号与单调草稿同步指令（严禁反向导入 state）。
package pane

import "github.com/egoist/mygo/ui"

// DraftSyncCommand 描述向编辑器推送草稿文本的单调原子指令（跨窗同步、切会话恢复或清空输入共用）。
type DraftSyncCommand struct {
	Seq        uint64
	Text       string
	FromMain   bool
	FromPopout bool
	FocusEnd   bool
}

// PaneComposerSignals 作为非拷贝字段内嵌在 ComposerUIState 上，
// 在 CopyInteractiveStateFrom / SwapInteractiveState 期间保持底层信号指针稳定并原位递增修订号。
type PaneComposerSignals struct {
	draftRev        *ui.Signal[uint64]
	autocompleteRev *ui.Signal[uint64]
	draftSyncCmd    *ui.Signal[DraftSyncCommand]
	nextSyncSeq     uint64
}

func (s *PaneComposerSignals) ensureDraftRev() *ui.Signal[uint64] {
	if s.draftRev == nil {
		s.draftRev = ui.NewSignal(uint64(0))
	}
	return s.draftRev
}

func (s *PaneComposerSignals) ensureAutocompleteRev() *ui.Signal[uint64] {
	if s.autocompleteRev == nil {
		s.autocompleteRev = ui.NewSignal(uint64(0))
	}
	return s.autocompleteRev
}

func (s *PaneComposerSignals) ensureDraftSyncCmd() *ui.Signal[DraftSyncCommand] {
	if s.draftSyncCmd == nil {
		s.draftSyncCmd = ui.NewSignal(DraftSyncCommand{})
	}
	return s.draftSyncCmd
}

// WatchDraftRev 响应式订阅本窗格输入草稿、附件、引文、模型/思考/队列等瞬态草稿修订号。
func (s *PaneComposerSignals) WatchDraftRev() uint64 {
	if s == nil {
		return 0
	}
	return s.ensureDraftRev().Get()
}

// PeekDraftRev 非追踪读取本窗格输入草稿修订号（未初始化时零分配返回 0）。
func (s *PaneComposerSignals) PeekDraftRev() uint64 {
	if s == nil || s.draftRev == nil {
		return 0
	}
	return s.draftRev.Peek()
}

// BumpDraft 递增本窗格输入草稿修订号。
func (s *PaneComposerSignals) BumpDraft() {
	if s == nil {
		return
	}
	sig := s.ensureDraftRev()
	sig.Set(sig.Peek() + 1)
}

// WatchAutocompleteRev 响应式订阅本窗格自动补全（斜杠命令/@文件/技能/会话）修订号。
func (s *PaneComposerSignals) WatchAutocompleteRev() uint64 {
	if s == nil {
		return 0
	}
	return s.ensureAutocompleteRev().Get()
}

// BumpAutocomplete 递增本窗格自动补全修订号。
func (s *PaneComposerSignals) BumpAutocomplete() {
	if s == nil {
		return
	}
	sig := s.ensureAutocompleteRev()
	sig.Set(sig.Peek() + 1)
}

// WatchDraftSyncCmd 响应式订阅本窗格最新草稿同步指令。
func (s *PaneComposerSignals) WatchDraftSyncCmd() DraftSyncCommand {
	if s == nil {
		return DraftSyncCommand{}
	}
	return s.ensureDraftSyncCmd().Get()
}

// PeekDraftSyncCmd 非追踪读取本窗格最新草稿同步指令。
func (s *PaneComposerSignals) PeekDraftSyncCmd() DraftSyncCommand {
	if s == nil || s.draftSyncCmd == nil {
		return DraftSyncCommand{}
	}
	return s.draftSyncCmd.Peek()
}

// DraftSyncSeq 非追踪返回本窗格最近一次草稿同步指令的单调序号（供异步展开提交守卫防过期覆盖）。
func (s *PaneComposerSignals) DraftSyncSeq() uint64 {
	if s == nil {
		return 0
	}
	return s.nextSyncSeq
}

// PushDraftSync 发布一条新的单调草稿同步指令并返回其序号，确保编辑器单次原子消费清空或覆盖操作。
func (s *PaneComposerSignals) PushDraftSync(text string, fromMain, fromPopout, focusEnd bool) uint64 {
	if s == nil {
		return 0
	}
	s.nextSyncSeq++
	cmd := DraftSyncCommand{
		Seq:        s.nextSyncSeq,
		Text:       text,
		FromMain:   fromMain,
		FromPopout: fromPopout,
		FocusEnd:   focusEnd,
	}
	s.ensureDraftSyncCmd().Set(cmd)
	return cmd.Seq
}
