// entry.go 定义 annotate 原子业务包的最小 Host 契约（含主线程独占标注会话）与状态查询/关闭入口。
package annotate

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Deps 定义看图器标注模态浮层所需的最小跨大域回调契约。
type Deps struct {
	ApplyComposerDraft func(sessionID, text string, appendMode bool, attachPaths []string)
	AttachFallbackPNG  func(sessionID, outName string, raw []byte) error
	PushToast          func(ui.Toast)
	// CloseLightbox 关闭当前打开的看图器灯箱；若关闭前灯箱确实处于打开态则返回 true，供标注浮层启用无缝暗房交接。
	CloseLightbox  func() bool
	MediaDir       func() string
	SaveFileDialog func(mygo.SaveDialogOptions) (string, error)
	PostUI         func(func())
}

// Host 组合看图器标注浮层的外部依赖 Deps 与主线程独占的当前标注会话（零锁、零全局 map）。
type Host struct {
	Deps

	session    *Session
	sessionSig *ui.Signal[*Session]
}

func (h *Host) ensureSignal() *ui.Signal[*Session] {
	if h.sessionSig == nil {
		h.sessionSig = ui.NewSignal(h.session)
	}
	return h.sessionSig
}

func (h *Host) setSession(sess *Session) {
	if h == nil {
		return
	}
	h.session = sess
	if h.sessionSig != nil {
		h.sessionSig.Set(sess)
	}
}

func (h *Host) pushToast(toast ui.Toast) {
	if h != nil && h.PushToast != nil {
		h.PushToast(toast)
	}
}

func (h *Host) postUI(fn func()) {
	if fn == nil {
		return
	}
	if h != nil && h.PostUI != nil {
		h.PostUI(fn)
		return
	}
	fn()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// Active 返回当前打开的标注会话（未打开或宿主为空时返回 nil，非追踪读取）。
func Active(h *Host) *Session {
	if h == nil {
		return nil
	}
	return h.session
}

// WatchActive 响应式订阅并返回当前打开的标注会话（未打开或宿主为空时返回 nil）。
func WatchActive(h *Host) *Session {
	if h == nil {
		return nil
	}
	return h.ensureSignal().Get()
}

// HasOpen 报告当前是否存在打开的看图器标注模态层。
func HasOpen(h *Host) bool {
	return Active(h) != nil
}

// Close 关闭当前看图器标注模态层并释放位图引用。
func Close(h *Host) {
	if h == nil {
		return
	}
	h.setSession(nil)
}
