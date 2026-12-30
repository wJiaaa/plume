// find_state.go 定义单聊天窗格隔离的会话内容查找状态与细粒度主线程修订信号（严禁反向导入 state）。
package pane

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// ChatFindMatch 描述单次会话内查找命中的位置：回合索引、消息 ID、列表项键与 Markdown 块内命中定位。
type ChatFindMatch struct {
	RoundIdx   int
	MsgID      int
	ItemKey    string
	BlockIdx   int
	OccInBlock int
	IsUser     bool
}

// ChatFindState 持有单个聊天窗格的会话内容查找状态，确保单屏、双分屏与独立弹出窗的查找互不串台。
type ChatFindState struct {
	Open             bool
	Matches          []ChatFindMatch
	ActiveIdx        int
	ScrollGen        uint64
	SelectHostHandle ui.Element
	querySig         *ui.Signal[string]
	rev              *ui.Signal[uint64]
	focusBar         func()
	focusTok         uint64
}

// NewChatFindState 创建默认关闭态的窗格查找状态容器。
func NewChatFindState() *ChatFindState {
	return &ChatFindState{}
}

func (s *ChatFindState) ensureQuery() *ui.Signal[string] {
	if s.querySig == nil {
		s.querySig = ui.NewSignal("")
	}
	return s.querySig
}

// QuerySignal 返回查找查询词的单一响应式信号源（零值安全惰性初始化），可直接绑定给 FindBar。
func (s *ChatFindState) QuerySignal() *ui.Signal[string] {
	if s == nil {
		return nil
	}
	return s.ensureQuery()
}

// Query 非追踪读取当前查找查询词（未初始化时零分配返回空串）。
func (s *ChatFindState) Query() string {
	if s == nil || s.querySig == nil {
		return ""
	}
	return s.querySig.Peek()
}

// BindFocus 注册当前挂载查找条的重聚焦回调并返回按代次校验的解绑清理函数。
func (s *ChatFindState) BindFocus(fn func()) func() {
	if s == nil {
		return func() {}
	}
	s.focusTok++
	tok := s.focusTok
	s.focusBar = fn
	return func() {
		if s.focusTok == tok {
			s.focusBar = nil
		}
	}
}

func (s *ChatFindState) ensureRev() *ui.Signal[uint64] {
	if s.rev == nil {
		s.rev = ui.NewSignal(uint64(0))
	}
	return s.rev
}

// WatchRev 响应式订阅本窗格查找条开关、命中集与当前激活项修订号。
func (s *ChatFindState) WatchRev() uint64 {
	if s == nil {
		return 0
	}
	return s.ensureRev().Get()
}

// PeekRev 非追踪读取本窗格查找修订号（未初始化时零分配返回 0）。
func (s *ChatFindState) PeekRev() uint64 {
	if s == nil || s.rev == nil {
		return 0
	}
	return s.rev.Peek()
}

// Bump 递增本窗格查找修订号以通知查找条与 Markdown 高亮订阅方刷新。
func (s *ChatFindState) Bump() {
	if s == nil {
		return
	}
	sig := s.ensureRev()
	sig.Set(sig.Peek() + 1)
}

// IsOpen 报告本窗格会话内容查找条当前是否处于打开状态。
func (s *ChatFindState) IsOpen() bool {
	return s != nil && s.Open
}

const maxChatFindSeedRunes = 200

// OpenFromSelection 打开或重新聚焦本窗格查找条，并在存在单行短划选时自动带入查询词。
func (s *ChatFindState) OpenFromSelection() {
	if s == nil {
		return
	}
	s.OpenWithSeed(s.extractSelectionSeed())
}

func (s *ChatFindState) extractSelectionSeed() string {
	if s == nil || !s.SelectHostHandle.Valid() {
		return ""
	}
	parts := s.SelectHostHandle.SelectedTexts()
	if len(parts) != 1 {
		return ""
	}
	part := parts[0]
	runes := []rune(part.Text)
	start := min(max(part.Start, 0), len(runes))
	end := min(max(part.End, start), len(runes))
	if end <= start {
		return ""
	}
	var b strings.Builder
	for _, r := range runes[start:end] {
		if r == '\uFFFC' || r == '\u2060' {
			continue
		}
		b.WriteRune(r)
	}
	sel := strings.TrimSpace(b.String())
	if sel == "" || strings.ContainsAny(sel, "\r\n") || utf8.RuneCountInString(sel) > maxChatFindSeedRunes {
		return ""
	}
	return sel
}

// OpenWithSeed 打开或重新聚焦本窗格查找条；seed 非空时用其覆盖当前查询词并重置命中下标。
func (s *ChatFindState) OpenWithSeed(seed string) {
	if s == nil {
		return
	}
	wasOpen := s.Open
	s.Open = true
	if seed != "" && seed != s.Query() {
		s.ensureQuery().Set(seed)
		s.ActiveIdx = 0
	}
	s.Bump()
	if wasOpen && s.focusBar != nil {
		s.focusBar()
	}
}

// Close 关闭查找条并清空查询词与命中列表；若本已关闭且无残留则返回 false。
func (s *ChatFindState) Close() bool {
	if s == nil {
		return false
	}
	if !s.Open && s.Query() == "" && len(s.Matches) == 0 {
		return false
	}
	s.Open = false
	if s.querySig != nil && s.querySig.Peek() != "" {
		s.querySig.Set("")
	}
	s.Matches = nil
	s.ActiveIdx = 0
	s.Bump()
	return true
}

// SetQuery 更新查找查询词并在词条实际变化时重置激活命中下标，返回是否发生变更。
func (s *ChatFindState) SetQuery(query string) bool {
	if s == nil || query == s.Query() {
		return false
	}
	s.ensureQuery().Set(query)
	s.ActiveIdx = 0
	if query == "" {
		s.Matches = nil
	}
	s.Bump()
	return true
}

// SetMatches 同步最新计算出的命中列表；scrollToActive 为真且存在命中时递增 ScrollGen 触发定位滚动。
func (s *ChatFindState) SetMatches(matches []ChatFindMatch, scrollToActive bool) bool {
	if s == nil {
		return false
	}
	prevMatch, hadPrev := s.ActiveMatch()
	nextActive := 0
	if len(matches) > 0 {
		if !scrollToActive && hadPrev {
			if idx := findSameMatchIndex(matches, prevMatch); idx >= 0 {
				nextActive = idx
			} else {
				nextActive = min(s.ActiveIdx, len(matches)-1)
			}
		} else if !scrollToActive {
			nextActive = min(max(0, s.ActiveIdx), len(matches)-1)
		}
	}
	sameList := slices.Equal(s.Matches, matches)
	sameActive := s.ActiveIdx == nextActive
	bumpScroll := scrollToActive && len(matches) > 0
	if sameList && sameActive && !bumpScroll {
		return false
	}
	s.Matches = slices.Clone(matches)
	s.ActiveIdx = nextActive
	if bumpScroll {
		s.ScrollGen++
	}
	s.Bump()
	return true
}

func findSameMatchIndex(matches []ChatFindMatch, target ChatFindMatch) int {
	for i, m := range matches {
		if m.MsgID == target.MsgID && m.BlockIdx == target.BlockIdx && m.OccInBlock == target.OccInBlock {
			return i
		}
	}
	return -1
}

// Step 按给定步长（+1 下一处 / -1 上一处）循环切换当前激活命中并递增滚动代次。
func (s *ChatFindState) Step(delta int) (ChatFindMatch, bool) {
	if s == nil || len(s.Matches) == 0 {
		return ChatFindMatch{}, false
	}
	n := len(s.Matches)
	next := (s.ActiveIdx + delta) % n
	if next < 0 {
		next += n
	}
	s.ActiveIdx = next
	s.ScrollGen++
	s.Bump()
	return s.Matches[next], true
}

// ActiveMatch 返回当前打开且处于有效范围内的激活命中项。
func (s *ChatFindState) ActiveMatch() (ChatFindMatch, bool) {
	if s == nil || !s.Open || s.Query() == "" || s.ActiveIdx < 0 || s.ActiveIdx >= len(s.Matches) {
		return ChatFindMatch{}, false
	}
	return s.Matches[s.ActiveIdx], true
}

// CopyFrom 复制另一个查找状态的数据字段并保留接收者既有信号对象身份，用于双分屏收拢晋升。
func (s *ChatFindState) CopyFrom(src *ChatFindState) {
	if s == nil {
		return
	}
	if src == nil {
		s.Close()
		return
	}
	s.Open = src.Open
	if q := src.Query(); q != "" || s.querySig != nil {
		s.ensureQuery().Set(q)
	}
	s.Matches = slices.Clone(src.Matches)
	s.ActiveIdx = src.ActiveIdx
	s.ScrollGen = src.ScrollGen
	s.SelectHostHandle = src.SelectHostHandle
	s.Bump()
}

// SwapChatFindState 原位互换两个窗格查找状态的数据字段，同时保留各自底层信号指针与焦点绑定身份。
func SwapChatFindState(a, b *ChatFindState) {
	if a == nil || b == nil || a == b {
		return
	}
	aq, bq := a.Query(), b.Query()
	a.Open, b.Open = b.Open, a.Open
	if bq != "" || a.querySig != nil {
		a.ensureQuery().Set(bq)
	}
	if aq != "" || b.querySig != nil {
		b.ensureQuery().Set(aq)
	}
	a.Matches, b.Matches = b.Matches, a.Matches
	a.ActiveIdx, b.ActiveIdx = b.ActiveIdx, a.ActiveIdx
	a.ScrollGen, b.ScrollGen = b.ScrollGen, a.ScrollGen
	a.SelectHostHandle, b.SelectHostHandle = b.SelectHostHandle, a.SelectHostHandle
	a.Bump()
	b.Bump()
}
