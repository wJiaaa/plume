// dispatch_v2_slots.go 提供 Plugin v2 扩展槽（code_block、document_viewer、request_card、conversation_card、
// composer_item/hint、turn_footer/reply_action、rail_meter 与 terminal_opener/runner）在 Registry 上的统一聚合与派发方法。
package plugins

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// CodeBlockContributors 返回全部已启用的围栏代码块贡献者（含内置与外部）。
func (r *Registry) CodeBlockContributors() []CodeBlockContributor {
	return collectMergedContributors[CodeBlockContributor](r, false)
}

// FindCodeBlockContributor 返回首个声明接管目标围栏代码块的贡献者。
func (r *Registry) FindCodeBlockContributor(req CodeBlockReq) CodeBlockContributor {
	for _, cb := range r.CodeBlockContributors() {
		if cb.MatchCodeBlock(req) {
			return cb
		}
	}
	return nil
}

// DocumentViewerContributors 返回全部已启用的文档查看器贡献者（含内置与外部）。
func (r *Registry) DocumentViewerContributors() []DocumentViewerContributor {
	return collectMergedContributors[DocumentViewerContributor](r, false)
}

// FindDocumentViewerContributor 返回首个声明接管目标文件只读预览的贡献者。
func (r *Registry) FindDocumentViewerContributor(req DocumentViewerReq) DocumentViewerContributor {
	for _, dv := range r.DocumentViewerContributors() {
		if dv.MatchDocumentViewer(req) {
			return dv
		}
	}
	return nil
}

// CleanupDocumentViewer 通知全部文档查看器贡献者（含已热停用外部适配器）主动卸载指定 viewerID 关联的视图资源。
func (r *Registry) CleanupDocumentViewer(viewerID string) {
	if r == nil || viewerID == "" {
		return
	}
	r.mu.RLock()
	var builtins []DocumentViewerCleanupContributor
	for _, e := range r.sorted {
		if dc, ok := e.plugin.(DocumentViewerCleanupContributor); ok {
			builtins = append(builtins, dc)
		}
	}
	r.mu.RUnlock()
	for _, dc := range builtins {
		dc.CleanupDocumentViewer(viewerID)
	}
	for _, entry := range snapshotExternalEntries(r) {
		if dc, ok := entry.contributor.(DocumentViewerCleanupContributor); ok {
			dc.CleanupDocumentViewer(viewerID)
		}
	}
}

// RequestCardContributors 返回全部已启用的人工审批/提问卡片贡献者（含内置与外部）。
func (r *Registry) RequestCardContributors() []RequestCardContributor {
	return collectMergedContributors[RequestCardContributor](r, false)
}

// FindRequestCardContributor 返回首个声明接管目标审批/提问请求的贡献者。
func (r *Registry) FindRequestCardContributor(req RequestCardReq) RequestCardContributor {
	for _, rc := range r.RequestCardContributors() {
		if rc.MatchRequestCard(req) {
			return rc
		}
	}
	return nil
}

// CleanupRequestCard 通知全部请求卡片贡献者（含已热停用外部适配器）在审批/提问结算或取消时立即卸载对应视图。
func (r *Registry) CleanupRequestCard(requestID string) {
	if r == nil || requestID == "" {
		return
	}
	r.mu.RLock()
	var builtins []RequestCardCleanupContributor
	for _, e := range r.sorted {
		if rc, ok := e.plugin.(RequestCardCleanupContributor); ok {
			builtins = append(builtins, rc)
		}
	}
	r.mu.RUnlock()
	for _, rc := range builtins {
		rc.CleanupRequestCard(requestID)
	}
	for _, entry := range snapshotExternalEntries(r) {
		if rc, ok := entry.contributor.(RequestCardCleanupContributor); ok {
			rc.CleanupRequestCard(requestID)
		}
	}
}

// ConversationCardContributors 返回全部已启用的对话流富卡片贡献者（含内置与外部）。
func (r *Registry) ConversationCardContributors() []ConversationCardContributor {
	return collectMergedContributors[ConversationCardContributor](r, false)
}

// HasConversationCards 报告当前是否存在至少一个面向目标会话的对话流富卡片。
func (r *Registry) HasConversationCards(sessionID string) bool {
	for _, cc := range r.ConversationCardContributors() {
		if cc.HasConversationCards(sessionID) {
			return true
		}
	}
	return false
}

// BuildConversationCards 依次渲染全部已启用贡献者提供的对话流富卡片，任一渲染成功返回 true。
func (r *Registry) BuildConversationCards(c *ui.Context, p theme.Palette, req ConversationCardReq) bool {
	rendered := false
	for _, cc := range r.ConversationCardContributors() {
		if cc.BuildConversationCards(c, p, req) {
			rendered = true
		}
	}
	return rendered
}

// ComposerSlotContributors 返回全部已启用的输入框工具项与提示条贡献者（含内置与外部）。
func (r *Registry) ComposerSlotContributors() []ComposerSlotContributor {
	return collectMergedContributors[ComposerSlotContributor](r, false)
}

// BuildComposerItems 依次渲染输入框工具区中的扩展项，任一有内容输出返回 true。
func (r *Registry) BuildComposerItems(c *ui.Context, p theme.Palette, sessionID string) bool {
	rendered := false
	for _, cs := range r.ComposerSlotContributors() {
		if cs.BuildComposerItems(c, p, sessionID) {
			rendered = true
		}
	}
	return rendered
}

// HasComposerHint 报告当前是否存在至少一个面向输入框提示区的原生轻槽位贡献。
func (r *Registry) HasComposerHint(sessionID string) bool {
	for _, cs := range r.ComposerSlotContributors() {
		if cs.HasComposerHint(sessionID) {
			return true
		}
	}
	return false
}

// BuildComposerHint 依次渲染输入框提示区中的扩展提示，任一有内容输出返回 true。
func (r *Registry) BuildComposerHint(c *ui.Context, p theme.Palette, sessionID string) bool {
	rendered := false
	for _, cs := range r.ComposerSlotContributors() {
		if cs.BuildComposerHint(c, p, sessionID) {
			rendered = true
		}
	}
	return rendered
}

// TurnSlotContributors 返回全部已启用的助手回复页脚与操作条贡献者（含内置与外部）。
func (r *Registry) TurnSlotContributors() []TurnSlotContributor {
	return collectMergedContributors[TurnSlotContributor](r, false)
}

// HasTurnFooter 报告当前是否存在至少一个面向助手回复页脚的原生轻槽位贡献。
func (r *Registry) HasTurnFooter(sessionID string) bool {
	for _, ts := range r.TurnSlotContributors() {
		if ts.HasTurnFooter(sessionID) {
			return true
		}
	}
	return false
}

// BuildTurnFooter 依次渲染助手回复页脚扩展槽，任一有内容输出返回 true。
func (r *Registry) BuildTurnFooter(c *ui.Context, p theme.Palette, sessionID string) bool {
	rendered := false
	for _, ts := range r.TurnSlotContributors() {
		if ts.BuildTurnFooter(c, p, sessionID) {
			rendered = true
		}
	}
	return rendered
}

// BuildReplyActions 依次渲染助手回复操作条扩展槽，任一有内容输出返回 true。
func (r *Registry) BuildReplyActions(c *ui.Context, p theme.Palette, sessionID string) bool {
	rendered := false
	for _, ts := range r.TurnSlotContributors() {
		if ts.BuildReplyActions(c, p, sessionID) {
			rendered = true
		}
	}
	return rendered
}

// TerminalOpeners 返回全部已启用的终端打开接管贡献者（含内置与外部）；同优先级下外部优先且后注册者优先。
func (r *Registry) TerminalOpeners() []TerminalOpenerContributor {
	return collectMergedContributors[TerminalOpenerContributor](r, true)
}

// OpenTerminal 依次询问已启用的 terminal_opener 贡献者接管新建终端动作；首个返回 handled=true 即短路。
func (r *Registry) OpenTerminal(req TerminalOpenReq) (bool, error) {
	for _, opener := range r.TerminalOpeners() {
		if handled, err := opener.OpenTerminal(req); handled {
			return true, err
		}
	}
	return false, nil
}

// TerminalRunners 返回全部已启用的终端运行接管贡献者（含内置与外部）；同优先级下外部优先且后注册者优先。
func (r *Registry) TerminalRunners() []TerminalRunnerContributor {
	return collectMergedContributors[TerminalRunnerContributor](r, true)
}

// RunInTerminal 依次询问已启用的 terminal_runner 贡献者接管在终端运行命令；首个返回 handled=true 即短路。
func (r *Registry) RunInTerminal(req TerminalRunReq) (bool, error) {
	for _, runner := range r.TerminalRunners() {
		if handled, err := runner.RunInTerminal(req); handled {
			return true, err
		}
	}
	return false, nil
}

// RailMeterContributors 返回全部已启用的左侧栏环形指标贡献者（含内置与外部）。
func (r *Registry) RailMeterContributors() []RailMeterContributor {
	return collectMergedContributors[RailMeterContributor](r, false)
}

// RailMeters 汇总全部已启用贡献者发布的左侧栏环形指标，按 Order 升序稳定排列。
func (r *Registry) RailMeters() []RailMeterItem {
	contribs := r.RailMeterContributors()
	if len(contribs) == 0 {
		return nil
	}
	var out []RailMeterItem
	for _, c := range contribs {
		out = append(out, c.RailMeters()...)
	}
	slices.SortStableFunc(out, func(a, b RailMeterItem) int {
		if c := cmp.Compare(a.Order, b.Order); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// RailPageSidebarContributors 返回全部已启用的自定义页面左侧栏贡献者（含内置与外部）。
func (r *Registry) RailPageSidebarContributors() []RailPageSidebarContributor {
	return collectMergedContributors[RailPageSidebarContributor](r, false)
}

// RailPageSidebarContributorFor 返回为目标独立页 pageID 提供自定义左侧主侧边栏的已启用贡献者；
// 优先复用声明该 pageID 的 RailPageContributor，未命中时再按确定性顺序回落查找。
func (r *Registry) RailPageSidebarContributorFor(pageID string, m locales.Messages) RailPageSidebarContributor {
	if r == nil || pageID == "" {
		return nil
	}
	if rc := r.RailPageContributorFor(pageID, m); rc != nil {
		if sc, ok := rc.(RailPageSidebarContributor); ok && sc.HasRailPageSidebar(pageID) {
			return sc
		}
	}
	for _, sc := range r.RailPageSidebarContributors() {
		if sc.HasRailPageSidebar(pageID) {
			return sc
		}
	}
	return nil
}

// SidebarRowStyleContributors 返回全部已启用的侧栏会话行样式贡献者（含内置与外部）。
func (r *Registry) SidebarRowStyleContributors() []SidebarRowStyleContributor {
	return collectMergedContributors[SidebarRowStyleContributor](r, false)
}

// DecorateSidebarRow 按确定性顺序询问已启用的侧栏行样式贡献者，返回首个 Active=true 的装饰方案。
func (r *Registry) DecorateSidebarRow(req SidebarRowStyleReq, p theme.Palette, m locales.Messages) SidebarRowDecoration {
	for _, sc := range r.SidebarRowStyleContributors() {
		if dec := sc.DecorateSidebarRow(req, p, m); dec.Active {
			return dec
		}
	}
	return SidebarRowDecoration{}
}
