// panel_signals.go 定义右侧多标签面板域的 8 个细粒度主线程响应式信号（零兄弟 state/* 导入、零锁）。
package workflow

import "github.com/egoist/mygo/ui"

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

func (p *PanelReactiveSignals) WatchFrame() uint64      { return watchU64(p.FrameRev) }
func (p *PanelReactiveSignals) BumpFrame()              { bumpU64(p.FrameRev) }
func (p *PanelReactiveSignals) WatchTabMeta() uint64    { return watchU64(p.TabMetaRev) }
func (p *PanelReactiveSignals) BumpTabMeta()            { bumpU64(p.TabMetaRev) }
func (p *PanelReactiveSignals) WatchFiles() uint64      { return watchU64(p.FilesRev) }
func (p *PanelReactiveSignals) BumpFiles()              { bumpU64(p.FilesRev) }
func (p *PanelReactiveSignals) WatchGit() uint64        { return watchU64(p.GitRev) }
func (p *PanelReactiveSignals) BumpGit()                { bumpU64(p.GitRev) }
func (p *PanelReactiveSignals) WatchTerminal() uint64   { return watchU64(p.TerminalRev) }
func (p *PanelReactiveSignals) BumpTerminal()           { bumpU64(p.TerminalRev) }
func (p *PanelReactiveSignals) WatchPreview() uint64    { return watchU64(p.PreviewRev) }
func (p *PanelReactiveSignals) BumpPreview()            { bumpU64(p.PreviewRev) }
func (p *PanelReactiveSignals) WatchPlan() uint64       { return watchU64(p.PlanRev) }
func (p *PanelReactiveSignals) BumpPlan()               { bumpU64(p.PlanRev) }
func (p *PanelReactiveSignals) WatchPanelModal() uint64 { return watchU64(p.PanelModalRev) }
func (p *PanelReactiveSignals) BumpPanelModal()         { bumpU64(p.PanelModalRev) }
