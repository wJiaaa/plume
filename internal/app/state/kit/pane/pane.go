// pane.go 定义聊天窗格模式 PaneMode、单窗格状态容器 ChatPane 与双分屏互斥窗格管理器 Manager。
package pane

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// PaneMode 区分主舞台完整聊天窗格、子会话精简窗格与独立会话弹出窗口。
type PaneMode uint8

const (
	// ModeFull 表示主舞台完整聊天窗格（支持双分屏、会话历史导航与工作区切换）。
	ModeFull PaneMode = iota
	// ModeChild 表示子会话精简聊天窗格（侧边聊天/子智能体面板复用，精简顶栏与工作区控件）。
	ModeChild
	// ModePopout 表示独立会话弹出窗口窗格（复用完整输入框与工具栏，但保持独立窗口上下文与浮层路由）。
	ModePopout
)

const (
	// PrimaryID 是主窗口主聊天窗格（单屏或双分屏左侧）的稳定标识。
	PrimaryID = "primary"
	// SecondaryID 是主窗口副聊天窗格（双分屏右侧）的稳定标识。
	SecondaryID = "secondary"
	// PopoutPrefix 是独立会话弹出窗口窗格 ID 的统一前缀。
	PopoutPrefix = "popout:"
)

// ChatPane 封装单个聊天窗格的会话绑定、导航历史、输入框状态与全部窗格级 UI 锚点元素引用。
type ChatPane struct {
	ID                   string
	Mode                 PaneMode
	SessionID            string
	History              []string
	HistoryIdx           int
	StageW               float32
	StageH               float32
	PaneHandle           ui.Element
	PaneRect             ui.Rect
	TitleMenuHandle      ui.Element
	Composer             ComposerUIState
	Child                ChildHooks
	CollapsedApprovalID  string
	ModelBtnHandle       ui.Element
	ThinkingBtnHandle    ui.Element
	PermBtnHandle        ui.Element
	ContextBtnHandle     ui.Element
	ProjectPickerHandle  ui.Element
	BranchChipHandle     ui.Element
	MainColWidthSig      *ui.Signal[float32]
	ComposerDockHSig     *ui.Signal[float32]
	FloatingApprovalHost bool
}

// EnsureMainColWidth 返回主对话列的响应式宽度信号（供消息流与输入框共用的单一列宽事实源）。
func (p *ChatPane) EnsureMainColWidth() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.MainColWidthSig == nil {
		initW := p.StageW
		if initW <= 0 {
			initW = p.PaneRect.W
		}
		p.MainColWidthSig = ui.NewSignal(initW)
	}
	return p.MainColWidthSig
}

// SetMainColWidth 更新主对话列实时宽度（阈值 0.5px 防抖，仅在 Watch 回调中调用）。
func (p *ChatPane) SetMainColWidth(w float32) {
	if p == nil || w <= 0 {
		return
	}
	sig := p.EnsureMainColWidth()
	if cur := sig.Peek(); cur-w > 0.5 || w-cur > 0.5 {
		sig.Set(w)
	}
}

// MainColWidthReader 返回响应式主对话列宽读取器，未测量首帧时自动回退 fallback。
func (p *ChatPane) MainColWidthReader(fallback func() float32) func() float32 {
	sig := p.EnsureMainColWidth()
	return func() float32 {
		if sig != nil {
			if w := sig.Get(); w > 0 {
				return w
			}
		}
		if fallback != nil {
			if w := fallback(); w > 0 {
				return w
			}
		}
		if p != nil && p.StageW > 0 {
			return p.StageW
		}
		return 0
	}
}

// EnsureComposerDockH 返回底部输入区总高度的响应式信号（供审批浮动覆盖层精准锚定在输入区正上方）。
func (p *ChatPane) EnsureComposerDockH() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.ComposerDockHSig == nil {
		p.ComposerDockHSig = ui.NewSignal(float32(0))
	}
	return p.ComposerDockHSig
}

// SetComposerDockH 更新底部输入区实时高度（忽略未测量零值，阈值 0.5px 防抖）。
func (p *ChatPane) SetComposerDockH(h float32) {
	if p == nil || h <= 0 {
		return
	}
	sig := p.EnsureComposerDockH()
	if cur := sig.Peek(); cur-h > 0.5 || h-cur > 0.5 {
		sig.Set(h)
	}
}

// NewChatPane 创建带有稳定标识与默认输入框游标的聊天窗格。
func NewChatPane(id string, mode PaneMode) *ChatPane {
	if id == "" {
		id = PrimaryID
	}
	p := &ChatPane{
		ID:         id,
		Mode:       mode,
		HistoryIdx: -1,
	}
	p.Composer.InitDefaults()
	return p
}

// IsChild 报告当前窗格是否处于子会话精简模式。
func (p *ChatPane) IsChild() bool {
	return p != nil && p.Mode == ModeChild
}

// IsPopout 报告当前窗格是否属于独立会话弹出窗口。
func (p *ChatPane) IsPopout() bool {
	return p != nil && p.Mode == ModePopout
}

// IsPopoutID 判断给定窗格 ID 是否属于独立会话弹出窗口。
func IsPopoutID(id string) bool {
	return strings.HasPrefix(id, PopoutPrefix)
}

// ScopedKey 生成带窗格 ID 前缀的稳定标识字符串，确保双分屏与子窗格的控件/浮层键互不碰撞。
func (p *ChatPane) ScopedKey(name string) string {
	id := PrimaryID
	if p != nil && p.ID != "" {
		id = p.ID
	}
	return "pane:" + id + ":" + name
}

// Manager 管理同一主窗口内的 Primary/Secondary 聊天窗格、激活焦点与同窗口会话互斥规则。
type Manager struct {
	Primary   *ChatPane
	Secondary *ChatPane
	ActiveID  string
}

// EnsureInit 保证 Primary 窗格已就绪且 ActiveID 指向一个真实存在的窗格。
func (m *Manager) EnsureInit() {
	if m == nil {
		return
	}
	if m.Primary == nil {
		m.Primary = NewChatPane(PrimaryID, ModeFull)
	}
	if m.Primary.ID == "" {
		m.Primary.ID = PrimaryID
	}
	if m.Secondary != nil && m.Secondary.ID == "" {
		m.Secondary.ID = SecondaryID
	}
	if m.PaneByID(m.ActiveID) == nil {
		m.ActiveID = m.Primary.ID
	}
}

// IsSplit 报告当前窗口是否处于双会话分屏状态。
func (m *Manager) IsSplit() bool {
	return m != nil && m.Secondary != nil
}

// PaneByID 按窗格标识查找对应的 ChatPane。
func (m *Manager) PaneByID(id string) *ChatPane {
	if m == nil || id == "" {
		return nil
	}
	if m.Primary != nil && m.Primary.ID == id {
		return m.Primary
	}
	if m.Secondary != nil && m.Secondary.ID == id {
		return m.Secondary
	}
	return nil
}

// Active 返回当前获得焦点的 ChatPane；若未初始化或 ActiveID 失效则回落 Primary。
func (m *Manager) Active() *ChatPane {
	if m == nil {
		return nil
	}
	if p := m.PaneByID(m.ActiveID); p != nil {
		return p
	}
	return m.Primary
}

// OtherPaneID 在双分屏状态下返回与 id 相对的另一窗格标识；单屏或未知 id 返回空串。
func (m *Manager) OtherPaneID(id string) string {
	if m == nil || m.Primary == nil || m.Secondary == nil {
		return ""
	}
	switch id {
	case m.Primary.ID:
		return m.Secondary.ID
	case m.Secondary.ID:
		return m.Primary.ID
	default:
		return ""
	}
}

// OtherPane 在双分屏状态下返回与 id 相对的另一 ChatPane。
func (m *Manager) OtherPane(id string) *ChatPane {
	return m.PaneByID(m.OtherPaneID(id))
}

// PaneForSession 返回正在展示指定非空会话 ID 的窗格；未打开或 sid 为空时返回 nil。
func (m *Manager) PaneForSession(sid string) *ChatPane {
	if m == nil || sid == "" {
		return nil
	}
	if m.Primary != nil && m.Primary.SessionID == sid {
		return m.Primary
	}
	if m.Secondary != nil && m.Secondary.SessionID == sid {
		return m.Secondary
	}
	return nil
}

// HasSession 判断指定非空会话 ID 是否已在当前窗口任意窗格中打开。
func (m *Manager) HasSession(sid string) bool {
	return m.PaneForSession(sid) != nil
}

// CanAssignSession 校验将 sid 分配给 paneID 是否满足同窗口会话互斥约束（空草稿 ID 允许共存）。
func (m *Manager) CanAssignSession(paneID, sid string) bool {
	if m == nil || m.PaneByID(paneID) == nil {
		return false
	}
	if sid == "" {
		return true
	}
	existing := m.PaneForSession(sid)
	return existing == nil || existing.ID == paneID
}

// AssignSession 在满足同窗口会话互斥约束时将指定窗格绑定到 sid，冲突或窗格不存在时返回 false。
func (m *Manager) AssignSession(paneID, sid string) bool {
	if !m.CanAssignSession(paneID, sid) {
		return false
	}
	p := m.PaneByID(paneID)
	p.SessionID = sid
	return true
}

// SetActive 将焦点切换到已存在的指定窗格，成功返回 true。
func (m *Manager) SetActive(id string) bool {
	if m == nil {
		return false
	}
	m.EnsureInit()
	p := m.PaneByID(id)
	if p == nil {
		return false
	}
	m.ActiveID = p.ID
	return true
}

// OpenSecondary 在当前窗口打开副分屏并绑定 sid；若 sid 已在主窗格打开则拒绝双开并返回主窗格与 false。
func (m *Manager) OpenSecondary(sid string) (*ChatPane, bool) {
	if m == nil {
		return nil, false
	}
	m.EnsureInit()
	if sid != "" && m.Primary != nil && m.Primary.SessionID == sid {
		m.ActiveID = m.Primary.ID
		return m.Primary, false
	}
	if m.Secondary == nil {
		m.Secondary = NewChatPane(SecondaryID, ModeFull)
	}
	m.Secondary.SessionID = sid
	m.ActiveID = m.Secondary.ID
	return m.Secondary, true
}

// OpenOrFocusSession 在目标窗格打开 sid；若 sid 已在另一窗格打开则改为聚焦该已有窗格并返回 focusedExisting=true。
func (m *Manager) OpenOrFocusSession(paneID, sid string) (target *ChatPane, focusedExisting bool) {
	if m == nil {
		return nil, false
	}
	m.EnsureInit()
	if sid != "" {
		if existing := m.PaneForSession(sid); existing != nil && existing.ID != paneID {
			m.ActiveID = existing.ID
			return existing, true
		}
	}
	p := m.PaneByID(paneID)
	if p == nil {
		p = m.Active()
	}
	if p == nil {
		return nil, false
	}
	p.SessionID = sid
	m.ActiveID = p.ID
	return p, false
}

// ClosePane 在双分屏状态下关闭指定窗格并回退到单屏：关闭 Primary 时将 Secondary 晋升为 Primary。
func (m *Manager) ClosePane(id string) bool {
	if m == nil || m.Primary == nil || m.Secondary == nil {
		return false
	}
	switch id {
	case m.Secondary.ID:
		m.Secondary = nil
		m.ActiveID = m.Primary.ID
		return true
	case m.Primary.ID:
		promoted := m.Secondary
		promoted.ID = PrimaryID
		m.Primary = promoted
		m.Secondary = nil
		m.ActiveID = PrimaryID
		return true
	default:
		return false
	}
}

// Swap 互换双分屏左右窗格的内容与会话归属，并保持焦点跟随原先激活的会话。
func (m *Manager) Swap() bool {
	if m == nil || m.Primary == nil || m.Secondary == nil {
		return false
	}
	wasPrimaryActive := m.ActiveID == m.Primary.ID
	m.Primary, m.Secondary = m.Secondary, m.Primary
	m.Primary.ID = PrimaryID
	m.Secondary.ID = SecondaryID
	if wasPrimaryActive {
		m.ActiveID = SecondaryID
	} else {
		m.ActiveID = PrimaryID
	}
	return true
}

// VisibleSessionIDs 返回当前窗口全部可见窗格中的非空会话 ID 列表。
func (m *Manager) VisibleSessionIDs() []string {
	if m == nil {
		return nil
	}
	var ids []string
	if m.Primary != nil && m.Primary.SessionID != "" {
		ids = append(ids, m.Primary.SessionID)
	}
	if m.Secondary != nil && m.Secondary.SessionID != "" {
		ids = append(ids, m.Secondary.SessionID)
	}
	return ids
}
