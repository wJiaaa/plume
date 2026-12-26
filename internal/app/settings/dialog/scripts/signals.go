// signals.go 为外部包 *statediag.ScriptsSettingsState 提供按生命周期自动回收的 MyGo 1.0 信号桥接与 Notify 同步入口。
package scripts

import (
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
)

type stateSignals struct {
	refs          int
	pageRev       *ui.Signal[uint64]
	scopeMenuSig  *ui.Signal[bool]
	editorOpenSig *ui.Signal[bool]
	editorRev     *ui.Signal[uint64]
	resetOpenSig  *ui.Signal[bool]
	deleteOpenSig *ui.Signal[bool]
	deleteRev     *ui.Signal[uint64]
	editorGen     uint64
	syncEditor    func()
}

var signalsMap sync.Map // map[*statediag.ScriptsSettingsState]*stateSignals（主线程按状态指针共享信号，零互斥锁）

func ensureSignals(st *statediag.ScriptsSettingsState) *stateSignals {
	if raw, ok := signalsMap.Load(st); ok {
		return raw.(*stateSignals)
	}
	cand := &stateSignals{
		pageRev:       ui.NewSignal(uint64(0)),
		scopeMenuSig:  ui.NewSignal(st.ScopeMenuOpen),
		editorOpenSig: ui.NewSignal(st.Editor.Open),
		editorRev:     ui.NewSignal(uint64(0)),
		resetOpenSig:  ui.NewSignal(st.ConfirmReset),
		deleteOpenSig: ui.NewSignal(st.DeleteTarget != nil),
		deleteRev:     ui.NewSignal(uint64(0)),
	}
	actual, _ := signalsMap.LoadOrStore(st, cand)
	return actual.(*stateSignals)
}

func bindSignals(st *statediag.ScriptsSettingsState) *stateSignals {
	sig := ensureSignals(st)
	sig.refs++

	ui.OnCleanup(func() {
		sig.refs--
		if sig.refs <= 0 {
			sig.refs = 0
			// 因为外层模态聚合会在脚本页卸载重挂间持续订阅子浮层开关信号，这里保留 signalsMap 项仅清理编辑回调防脱钩。
			sig.syncEditor = nil
		}
	})
	return sig
}

// WatchHasChildOverlay 响应式订阅并返回项目脚本设置页当前是否打开了作用域下拉、编辑弹窗或二次确认弹窗。
func WatchHasChildOverlay(st *statediag.ScriptsSettingsState) bool {
	if st == nil {
		return false
	}
	sig := ensureSignals(st)
	scopeOpen := sig.scopeMenuSig.Get()
	editorOpen := sig.editorOpenSig.Get()
	resetOpen := sig.resetOpenSig.Get()
	deleteOpen := sig.deleteOpenSig.Get()
	return scopeOpen || editorOpen || resetOpen || deleteOpen || st.HasChildOverlay()
}

func lookupSignals(st *statediag.ScriptsSettingsState) *stateSignals {
	if st == nil {
		return nil
	}
	if raw, ok := signalsMap.Load(st); ok {
		return raw.(*stateSignals)
	}
	return nil
}

// Notify 将外部对 *statediag.ScriptsSettingsState 的字段变更同步到当前挂载的 MyGo 1.0 信号，
// 触发设置页主体、浮层与打开中的脚本编辑弹窗增量刷新。
func Notify(st *statediag.ScriptsSettingsState) {
	sig := lookupSignals(st)
	if sig == nil {
		return
	}
	sig.scopeMenuSig.Set(st.ScopeMenuOpen)
	wasEditorOpen := sig.editorOpenSig.Peek()
	if st.Editor.Open {
		if !wasEditorOpen {
			sig.editorRev.Set(sig.editorRev.Peek() + 1)
			sig.editorOpenSig.Set(true)
		} else if sig.syncEditor != nil {
			sig.syncEditor()
		}
	} else if wasEditorOpen {
		sig.editorOpenSig.Set(false)
	}
	sig.resetOpenSig.Set(st.ConfirmReset)
	if st.DeleteTarget != nil {
		sig.deleteRev.Set(sig.deleteRev.Peek() + 1)
		sig.deleteOpenSig.Set(true)
	} else {
		sig.deleteOpenSig.Set(false)
	}
	sig.pageRev.Set(sig.pageRev.Peek() + 1)
}

func openEditorCreate(st *statediag.ScriptsSettingsState) {
	if st == nil {
		return
	}
	st.Editor.OpenCreate()
	if sig := lookupSignals(st); sig != nil {
		sig.editorRev.Set(sig.editorRev.Peek() + 1)
		sig.editorOpenSig.Set(true)
	}
}

func openEditorEdit(st *statediag.ScriptsSettingsState, sig *stateSignals) {
	if sig != nil {
		sig.editorRev.Set(sig.editorRev.Peek() + 1)
		sig.editorOpenSig.Set(true)
	}
}

func closeEditor(st *statediag.ScriptsSettingsState) {
	if st == nil {
		return
	}
	st.Editor.Close()
	if sig := lookupSignals(st); sig != nil {
		sig.editorOpenSig.Set(false)
	}
}

func setConfirmReset(st *statediag.ScriptsSettingsState, open bool) {
	if st == nil {
		return
	}
	st.ConfirmReset = open
	if sig := lookupSignals(st); sig != nil {
		sig.resetOpenSig.Set(open)
	}
}

func setDeleteTarget(st *statediag.ScriptsSettingsState, open bool) {
	if sig := lookupSignals(st); sig != nil {
		sig.deleteOpenSig.Set(open)
		if open {
			sig.deleteRev.Set(sig.deleteRev.Peek() + 1)
		}
	}
}

type editorSignals struct {
	name        *ui.Signal[string]
	cmd         *ui.Signal[string]
	preview     *ui.Signal[string]
	icon        *ui.Signal[corescripts.ScriptIcon]
	autoOpen    *ui.Signal[bool]
	runWT       *ui.Signal[bool]
	waitSetup   *ui.Signal[bool]
	stopArchive *ui.Signal[bool]
	focus       *ui.Signal[string]
	errText     *ui.Signal[string]
	saving      *ui.Signal[bool]
}

func newEditorSignals(ed *statediag.ScriptEditorForm) *editorSignals {
	return &editorSignals{
		name:        ui.NewSignal(ed.Name),
		cmd:         ui.NewSignal(ed.Command),
		preview:     ui.NewSignal(ed.PreviewURL),
		icon:        ui.NewSignal(ed.Icon),
		autoOpen:    ui.NewSignal(strings.TrimSpace(ed.PreviewURL) != "" && ed.AutoOpenPreview),
		runWT:       ui.NewSignal(ed.RunOnWorktreeCreate),
		waitSetup:   ui.NewSignal(ed.RunOnWorktreeCreate && ed.WaitForSetup),
		stopArchive: ui.NewSignal(ed.StopOnArchive),
		focus:       ui.NewSignal(ed.FocusField),
		errText:     ui.NewSignal(ed.Error),
		saving:      ui.NewSignal(ed.Saving),
	}
}

func (es *editorSignals) syncFrom(ed *statediag.ScriptEditorForm) {
	if es.name.Peek() != ed.Name {
		es.name.Set(ed.Name)
	}
	if es.cmd.Peek() != ed.Command {
		es.cmd.Set(ed.Command)
	}
	if es.preview.Peek() != ed.PreviewURL {
		es.preview.Set(ed.PreviewURL)
	}
	if es.icon.Peek() != ed.Icon {
		es.icon.Set(ed.Icon)
	}
	wantAuto := strings.TrimSpace(ed.PreviewURL) != "" && ed.AutoOpenPreview
	if es.autoOpen.Peek() != wantAuto {
		es.autoOpen.Set(wantAuto)
	}
	if es.runWT.Peek() != ed.RunOnWorktreeCreate {
		es.runWT.Set(ed.RunOnWorktreeCreate)
	}
	wantWait := ed.RunOnWorktreeCreate && ed.WaitForSetup
	if es.waitSetup.Peek() != wantWait {
		es.waitSetup.Set(wantWait)
	}
	if es.stopArchive.Peek() != ed.StopOnArchive {
		es.stopArchive.Set(ed.StopOnArchive)
	}
	if es.focus.Peek() != ed.FocusField {
		es.focus.Set(ed.FocusField)
	}
	if es.errText.Peek() != ed.Error {
		es.errText.Set(ed.Error)
	}
	if es.saving.Peek() != ed.Saving {
		es.saving.Set(ed.Saving)
	}
}
