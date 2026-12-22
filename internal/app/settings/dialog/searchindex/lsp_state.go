// lsp_state.go 定义「设置 › 语言服务（LSP）」页面的状态树、强类型构造、单一版本信号桥接与异步取消控制。
package searchindex

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/lsp"
)

// LSPState 维护语言服务页的工作区选择、LSP 探测缓存、展开抽屉与复制反馈状态。
type LSPState struct {
	SelectedWorkspace string
	ProjectMenuOpen   bool

	LSPLoaded      bool
	LSPProbing     bool
	LSPStatuses    []LSPProbeStatus
	ExpandedLSP    map[lsp.Language]bool
	LastCopiedText string
	LastCopiedAt   time.Time

	lspGen    uint64
	lspCancel context.CancelFunc

	rev             *ui.Signal[uint64]
	projectMenuSig  *ui.Signal[bool]
	lspExpandedSigs map[lsp.Language]*ui.Signal[bool]
	copiedTextSig   *ui.Signal[string]
	copiedCancel    func()
}

// NewLSPState 创建「设置 › 语言服务（LSP）」页的强类型状态实例。
func NewLSPState() *LSPState {
	return &LSPState{}
}

func (s *LSPState) ensureSignals() {
	if s == nil || s.rev != nil {
		return
	}
	s.rev = ui.NewSignal(uint64(0))
	s.projectMenuSig = ui.NewSignal(s.ProjectMenuOpen)
	s.copiedTextSig = ui.NewSignal(s.LastCopiedText)
	s.lspExpandedSigs = make(map[lsp.Language]*ui.Signal[bool], len(AllLSPLanguages))
	for _, lang := range AllLSPLanguages {
		s.lspExpandedSigs[lang] = ui.NewSignal(s.ExpandedLSP != nil && s.ExpandedLSP[lang])
	}
}

func (s *LSPState) lspExpandedSignal(lang lsp.Language) *ui.Signal[bool] {
	s.ensureSignals()
	sig, ok := s.lspExpandedSigs[lang]
	if !ok {
		sig = ui.NewSignal(s.ExpandedLSP != nil && s.ExpandedLSP[lang])
		s.lspExpandedSigs[lang] = sig
	}
	return sig
}

// Notify 将外部直接修改的普通字段同步到 MyGo 1.0 响应式信号并刷新视图。
func (s *LSPState) Notify() {
	if s == nil {
		return
	}
	s.ensureSignals()
	s.projectMenuSig.Set(s.ProjectMenuOpen)
	s.copiedTextSig.Set(s.LastCopiedText)
	for lang, sig := range s.lspExpandedSigs {
		sig.Set(s.ExpandedLSP != nil && s.ExpandedLSP[lang])
	}
	s.rev.Set(s.rev.Peek() + 1)
}

func (s *LSPState) notify() {
	if s == nil || s.rev == nil {
		return
	}
	s.rev.Set(s.rev.Peek() + 1)
}

func (s *LSPState) markCopied(c *ui.Context, text string) {
	s.ensureSignals()
	s.cancelCopiedTimer()
	s.LastCopiedText = text
	if c != nil {
		s.LastCopiedAt = c.Now()
		s.copiedCancel = c.After(copyFeedbackDuration, func() {
			if s.LastCopiedText == text {
				s.LastCopiedText = ""
				s.LastCopiedAt = time.Time{}
				s.copiedTextSig.Set("")
			}
			s.copiedCancel = nil
		})
	} else {
		s.LastCopiedAt = time.Now()
	}
	s.copiedTextSig.Set(text)
}

func (s *LSPState) cancelCopiedTimer() {
	if s == nil || s.copiedCancel == nil {
		return
	}
	s.copiedCancel()
	s.copiedCancel = nil
}

// SelectWorkspace 切换语言服务概览绑定的工作区，并重置旧工作区的探测缓存。
func (s *LSPState) SelectWorkspace(rootPath string) {
	if s == nil {
		return
	}
	clean := strings.TrimSpace(rootPath)
	s.ProjectMenuOpen = false
	if s.projectMenuSig != nil {
		s.projectMenuSig.Set(false)
	}
	if s.SelectedWorkspace == clean {
		return
	}
	s.SelectedWorkspace = clean
	s.cancelAsyncOps()
	s.cancelCopiedTimer()
	s.LSPLoaded = false
	s.LSPStatuses = nil
	s.ExpandedLSP = nil
	s.LastCopiedText = ""
	s.LastCopiedAt = time.Time{}
	if s.rev != nil {
		s.Notify()
	}
}

// Invalidate 失效 LSP 探测缓存并取消在途旧探测。
func (s *LSPState) Invalidate() {
	if s == nil {
		return
	}
	s.LSPLoaded = false
	s.LSPProbing = false
	s.lspGen++
	if s.lspCancel != nil {
		s.lspCancel()
		s.lspCancel = nil
	}
	if s.rev != nil {
		s.notify()
	}
}

func (s *LSPState) cancelAsyncOps() {
	s.lspGen++
	if s.lspCancel != nil {
		s.lspCancel()
		s.lspCancel = nil
	}
	s.LSPProbing = false
}

// HasChildOverlay 报告当前是否打开了工作区下拉菜单。
func (s *LSPState) HasChildOverlay() bool {
	return s != nil && s.ProjectMenuOpen
}

// ResetOverlays 关闭工作区下拉并收起 LSP 安装指引抽屉。
func (s *LSPState) ResetOverlays() {
	if s == nil {
		return
	}
	s.cancelCopiedTimer()
	s.ProjectMenuOpen = false
	s.ExpandedLSP = nil
	if s.rev != nil {
		s.projectMenuSig.Set(false)
		for _, sig := range s.lspExpandedSigs {
			sig.Set(false)
		}
	}
}

// ToggleLSPExpanded 切换指定语言未安装指引抽屉的展开状态。
func (s *LSPState) ToggleLSPExpanded(lang lsp.Language) {
	if s == nil {
		return
	}
	if s.ExpandedLSP == nil {
		s.ExpandedLSP = make(map[lsp.Language]bool)
	}
	next := !s.ExpandedLSP[lang]
	s.ExpandedLSP[lang] = next
	if s.rev != nil {
		s.lspExpandedSignal(lang).Set(next)
	}
}
