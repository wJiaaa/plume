// panel_signals.go 定义右侧面板域的 8 个细粒度主线程响应式信号集合（PanelReactiveSignals），核心入口为 NewPanelReactiveSignals。
package workflow

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// PanelReactiveSignals 封装右侧面板框架、标签元数据、五大内置子面板与面板内浮层的 8 个细粒度主线程响应式信号。
type PanelReactiveSignals struct {
	FrameRev      *ui.Signal[uint64]
	TabMetaRev    *ui.Signal[uint64]
	FilesRev      *ui.Signal[uint64]
	GitRev        *ui.Signal[uint64]
	TerminalRev   *ui.Signal[uint64]
	PreviewRev    *ui.Signal[uint64]
	PlanRev       *ui.Signal[uint64]
	PanelModalRev *ui.Signal[uint64]
}

// NewPanelReactiveSignals 创建全部面板域细粒度响应式信号。
func NewPanelReactiveSignals() *PanelReactiveSignals {
	return &PanelReactiveSignals{
		FrameRev:      ui.NewSignal(uint64(0)),
		TabMetaRev:    ui.NewSignal(uint64(0)),
		FilesRev:      ui.NewSignal(uint64(0)),
		GitRev:        ui.NewSignal(uint64(0)),
		TerminalRev:   ui.NewSignal(uint64(0)),
		PreviewRev:    ui.NewSignal(uint64(0)),
		PlanRev:       ui.NewSignal(uint64(0)),
		PanelModalRev: ui.NewSignal(uint64(0)),
	}
}

// WatchFrame 响应式订阅右侧面板外壳与标签页布局修订号。
func (p *PanelReactiveSignals) WatchFrame() uint64 { return kit.WatchExistingRev(p.FrameRev) }

// BumpFrame 在主线程递增右侧面板外壳修订号。
func (p *PanelReactiveSignals) BumpFrame() { kit.BumpExistingRev(p.FrameRev) }

// WatchTabMeta 响应式订阅右侧面板标签标题与角标元数据修订号。
func (p *PanelReactiveSignals) WatchTabMeta() uint64 { return kit.WatchExistingRev(p.TabMetaRev) }

// BumpTabMeta 在主线程递增右侧面板标签元数据修订号。
func (p *PanelReactiveSignals) BumpTabMeta() { kit.BumpExistingRev(p.TabMetaRev) }

// WatchFiles 响应式订阅文件树面板修订号。
func (p *PanelReactiveSignals) WatchFiles() uint64 { return kit.WatchExistingRev(p.FilesRev) }

// BumpFiles 在主线程递增文件树面板修订号。
func (p *PanelReactiveSignals) BumpFiles() { kit.BumpExistingRev(p.FilesRev) }

// WatchGit 响应式订阅 Git 面板修订号。
func (p *PanelReactiveSignals) WatchGit() uint64 { return kit.WatchExistingRev(p.GitRev) }

// BumpGit 在主线程递增 Git 面板修订号。
func (p *PanelReactiveSignals) BumpGit() { kit.BumpExistingRev(p.GitRev) }

// WatchTerminal 响应式订阅终端面板修订号。
func (p *PanelReactiveSignals) WatchTerminal() uint64 { return kit.WatchExistingRev(p.TerminalRev) }

// BumpTerminal 在主线程递增终端面板修订号。
func (p *PanelReactiveSignals) BumpTerminal() { kit.BumpExistingRev(p.TerminalRev) }

// WatchPreview 响应式订阅预览面板修订号。
func (p *PanelReactiveSignals) WatchPreview() uint64 { return kit.WatchExistingRev(p.PreviewRev) }

// BumpPreview 在主线程递增预览面板修订号。
func (p *PanelReactiveSignals) BumpPreview() { kit.BumpExistingRev(p.PreviewRev) }

// BumpPlan 在主线程递增计划面板修订号。
func (p *PanelReactiveSignals) BumpPlan() { kit.BumpExistingRev(p.PlanRev) }

// WatchPanelModal 响应式订阅面板内弹窗与浮层菜单修订号。
func (p *PanelReactiveSignals) WatchPanelModal() uint64 {
	return kit.WatchExistingRev(p.PanelModalRev)
}

// BumpPanelModal 在主线程递增面板内弹窗修订号。
func (p *PanelReactiveSignals) BumpPanelModal() { kit.BumpExistingRev(p.PanelModalRev) }
