// controller.go 实现线程安全的双会话分屏领域控制器，封装开启/切焦/关闭/开关与删除归档状态流转。
package splitview

import "sync"

// Controller 维护双会话分屏的线程安全领域状态机，所有导出方法均在内部加锁保护。
type Controller struct {
	mu    sync.RWMutex
	state State
}

// NewController 构造初始为单屏态的双会话分屏控制器，并以归一化后的 initialShare 初始化左右比例。
func NewController(initialShare float32) *Controller {
	return &Controller{
		state: State{
			Active:      false,
			OtherSide:   SideRight,
			FocusedSide: SideLeft,
			Share:       NormalizeShare(initialShare),
		},
	}
}

// State 返回当前分屏状态的只读值快照。
func (c *Controller) State() State {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// Active 报告分屏内存态当前是否开启（含窄屏临时退化期）。
func (c *Controller) Active() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state.Active
}

// Share 返回当前归一化后的左屏占比。
func (c *Controller) Share() float32 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return NormalizeShare(c.state.Share)
}

// SetShare 更新并归一化左屏占比，返回实际生效比例。
func (c *Controller) SetShare(share float32) float32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.Share = NormalizeShare(share)
	return c.state.Share
}

// Reset 清空运行期分屏会话状态与内存比例，供插件热停用时收拢回单屏。
func (c *Controller) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.collapseLocked(SideLeft)
}

func (c *Controller) collapseLocked(surviving Side) {
	c.state.Active = false
	c.state.OtherSessionID = ""
	c.state.OtherSide = surviving.Opposite()
	c.state.FocusedSide = surviving
	c.state.Share = DefaultShare
}

func (c *Controller) swapFocusLocked(currentID string) {
	c.state.OtherSessionID = currentID
	c.state.OtherSide = c.state.OtherSide.Opposite()
	c.state.FocusedSide = c.state.OtherSide.Opposite()
}

// VisibleSessionIDs 按从左到右顺序返回当前所有非空会话 ID（单屏最多 1 个，双屏最多 2 个且绝不重复）。
func (c *Controller) VisibleSessionIDs(currentID string) []string {
	c.mu.RLock()
	st := c.state
	c.mu.RUnlock()

	if !st.Active {
		if currentID == "" {
			return nil
		}
		return []string{currentID}
	}
	var leftID, rightID string
	if st.OtherSide == SideLeft {
		leftID = st.OtherSessionID
		rightID = currentID
	} else {
		leftID = currentID
		rightID = st.OtherSessionID
	}
	out := make([]string, 0, 2)
	if leftID != "" {
		out = append(out, leftID)
	}
	if rightID != "" && rightID != leftID {
		out = append(out, rightID)
	}
	return out
}

// OpenSplit 在另一侧打开目标会话并维持同会话禁双开不变量：
// - 窗口宽 < 760px 返回 ErrTooNarrow；
// - 目标已是当前焦点或另一屏会话时返回聚焦或原子对调指令；
// - currentID 非空时新会话落在另一侧并成为焦点，原会话留原侧成为非焦点；
// - currentID 为空（焦点屏为空白页）时将目标置于另一侧且保留空白页焦点。
func (c *Controller) OpenSplit(currentID, targetID string, windowW float32) OpenResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	if targetID == "" {
		return OpenResult{Action: ActionNone, NextCurrentID: currentID, SplitActive: c.state.Active, State: c.state, Err: ErrEmptyTarget}
	}
	if targetID == currentID {
		return OpenResult{Action: ActionFocus, NextCurrentID: currentID, SplitActive: c.state.Active, State: c.state}
	}
	if c.state.Active && targetID == c.state.OtherSessionID {
		// 目标已在另一屏：若焦点屏为空白页则按 Electron select() 规则收起分屏，否则原子互换焦点与 OtherSide。
		if currentID == "" {
			c.collapseLocked(c.state.OtherSide)
			return OpenResult{Action: ActionCollapse, NextCurrentID: targetID, SplitActive: false, State: c.state}
		}
		c.swapFocusLocked(currentID)
		return OpenResult{Action: ActionSwapFocus, NextCurrentID: targetID, SplitActive: true, State: c.state}
	}
	if windowW < CompactMaxWidth {
		return OpenResult{Action: ActionNone, NextCurrentID: currentID, SplitActive: c.state.Active, State: c.state, Err: ErrTooNarrow}
	}

	targetSide := SideRight
	if c.state.Active {
		targetSide = c.state.OtherSide
	}
	c.state.Share = NormalizeShare(c.state.Share)
	c.state.Active = true

	if currentID == "" {
		// 焦点屏为空白页：保留空白页焦点，将 targetID 置于另一侧并提示宿主清除其未读标记。
		c.state.OtherSessionID = targetID
		c.state.OtherSide = targetSide
		c.state.FocusedSide = targetSide.Opposite()
		return OpenResult{Action: ActionOpen, NextCurrentID: "", ReadSessionID: targetID, SplitActive: true, State: c.state}
	}

	// currentID 非空：原会话留在原侧（targetSide.Opposite()）成为非焦点，新会话落在 targetSide 并成为焦点。
	c.state.OtherSessionID = currentID
	c.state.OtherSide = targetSide.Opposite()
	c.state.FocusedSide = targetSide
	return OpenResult{Action: ActionOpen, NextCurrentID: targetID, SplitActive: true, State: c.state}
}

// SelectSession 处理打开/切换目标会话：
// - 若目标已在另一屏，原子互换焦点与 OtherSide（两会话原地不动，绝不双开同会话）；
// - 若焦点屏为空白页且切离，自动收起分屏；
// - 其余情况保持分屏仅替换焦点屏会话。
func (c *Controller) SelectSession(currentID, targetID string) SelectResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.state.Active {
		if targetID == currentID {
			return SelectResult{Action: ActionNone, NextCurrentID: currentID, SplitActive: false, State: c.state}
		}
		return SelectResult{Action: ActionSwitch, NextCurrentID: targetID, SplitActive: false, State: c.state}
	}
	if targetID == currentID {
		return SelectResult{Action: ActionFocus, NextCurrentID: currentID, SplitActive: true, State: c.state}
	}
	if currentID == "" {
		// 焦点屏为空白页且切离：自动收起分屏。
		surviving := c.state.FocusedSide
		if targetID == c.state.OtherSessionID {
			surviving = c.state.OtherSide
		}
		c.collapseLocked(surviving)
		return SelectResult{Action: ActionCollapse, NextCurrentID: targetID, SplitActive: false, State: c.state}
	}
	if targetID != "" && targetID == c.state.OtherSessionID {
		// 原子互换焦点与 OtherSide，两会话保持各自物理左右侧不动。
		c.swapFocusLocked(currentID)
		return SelectResult{Action: ActionSwapFocus, NextCurrentID: targetID, SplitActive: true, State: c.state}
	}
	return SelectResult{Action: ActionSwitch, NextCurrentID: targetID, SplitActive: true, State: c.state}
}

// CloseScreen 关闭指定分屏并退回单屏：关非焦点屏保留焦点屏，关焦点屏将另一屏扶正为单屏焦点。
func (c *Controller) CloseScreen(currentID, closeSessionID string) CloseResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.state.Active {
		return CloseResult{
			Action:          ActionNone,
			NextCurrentID:   currentID,
			SurvivingPaneID: c.state.FocusedSide.PaneID(),
			SplitActive:     false,
			State:           c.state,
		}
	}

	switch closeSessionID {
	case c.state.OtherSessionID:
		surviving := c.state.FocusedSide
		c.collapseLocked(surviving)
		return CloseResult{
			Action: ActionClose, NextCurrentID: currentID, ClosedFocused: false,
			SurvivingPaneID: surviving.PaneID(), SplitActive: false, State: c.state,
		}
	case currentID:
		promoted := c.state.OtherSessionID
		surviving := c.state.OtherSide
		c.collapseLocked(surviving)
		return CloseResult{
			Action: ActionClose, NextCurrentID: promoted, ClosedFocused: true,
			SurvivingPaneID: surviving.PaneID(), SplitActive: false, State: c.state,
		}
	default:
		return CloseResult{
			Action: ActionNone, NextCurrentID: currentID,
			SurvivingPaneID: c.state.FocusedSide.PaneID(), SplitActive: true, State: c.state,
		}
	}
}

// ToggleSplit 切换分屏：已分屏时关闭非焦点屏保留焦点屏；未分屏时在另一侧打开 fallbackOtherID。
func (c *Controller) ToggleSplit(currentID, fallbackOtherID string, windowW float32) ToggleResult {
	c.mu.RLock()
	active := c.state.Active
	otherID := c.state.OtherSessionID
	c.mu.RUnlock()

	if active {
		res := c.CloseScreen(currentID, otherID)
		return ToggleResult{
			Action:        res.Action,
			NextCurrentID: res.NextCurrentID,
			SplitActive:   res.SplitActive,
			State:         res.State,
		}
	}
	if windowW < CompactMaxWidth {
		return ToggleResult{
			Action:        ActionNone,
			NextCurrentID: currentID,
			SplitActive:   false,
			State:         c.State(),
			Err:           ErrTooNarrow,
		}
	}
	if fallbackOtherID == "" || fallbackOtherID == currentID {
		return ToggleResult{
			Action:        ActionNone,
			NextCurrentID: currentID,
			SplitActive:   false,
			State:         c.State(),
			Err:           ErrNoOtherSession,
		}
	}
	openRes := c.OpenSplit(currentID, fallbackOtherID, windowW)
	return ToggleResult{
		Action:        openRes.Action,
		NextCurrentID: openRes.NextCurrentID,
		ReadSessionID: openRes.ReadSessionID,
		SplitActive:   openRes.SplitActive,
		State:         openRes.State,
		Err:           openRes.Err,
	}
}

// FocusOther 在左右两屏之间互切焦点（若当前焦点为空白页则按切离规则自动收起分屏并扶正另一屏）。
func (c *Controller) FocusOther(currentID string) FocusResult {
	c.mu.RLock()
	active := c.state.Active
	otherID := c.state.OtherSessionID
	st := c.state
	c.mu.RUnlock()

	if !active || otherID == "" {
		return FocusResult{
			Action:        ActionNone,
			NextCurrentID: currentID,
			SplitActive:   active,
			State:         st,
		}
	}
	sel := c.SelectSession(currentID, otherID)
	return FocusResult{
		Action:        sel.Action,
		NextCurrentID: sel.NextCurrentID,
		SplitActive:   sel.SplitActive,
		State:         sel.State,
	}
}

// OnSessionRemoved 响应会话删除或归档事件：
// - 查看原本已归档会话（archived && viewingArchived）不触发赶出；
// - 删除或新归档非焦点屏自动收起分屏；
// - 删除或新归档焦点屏将焦点屏置为空白页并保留另一屏。
func (c *Controller) OnSessionRemoved(currentID, removedID string, archived bool, viewingArchived bool) RemoveResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	if removedID == "" || !c.state.Active {
		return RemoveResult{
			Action:        ActionNone,
			NextCurrentID: currentID,
			SplitActive:   c.state.Active,
			State:         c.state,
		}
	}
	if archived && viewingArchived {
		return RemoveResult{
			Action:        ActionNone,
			NextCurrentID: currentID,
			SplitActive:   true,
			State:         c.state,
		}
	}

	if removedID == c.state.OtherSessionID {
		c.collapseLocked(c.state.FocusedSide)
		return RemoveResult{Action: ActionCollapse, NextCurrentID: currentID, SplitActive: false, State: c.state}
	}
	if removedID == currentID {
		return RemoveResult{Action: ActionClearFocused, NextCurrentID: "", SplitActive: true, State: c.state}
	}
	return RemoveResult{Action: ActionNone, NextCurrentID: currentID, SplitActive: true, State: c.state}
}
