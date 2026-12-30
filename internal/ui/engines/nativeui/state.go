// state.go 实现原生界面块信号化交互状态（表单值、Tab、已发送指纹解锁）、窗格隔离瞬态、SQLite JSON 序列化与 <interface-values> 回发载荷。
package nativeui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/quiz"
)

const (
	interfaceValuesOpen  = "<interface-values>"
	interfaceValuesClose = "</interface-values>"
)

// PaneTransient 保存单个窗格内不落盘的信号化瞬态交互状态，避免多窗格共用 BlockState 时互相串扰。
type PaneTransient struct {
	openSelect *ui.Signal[string]
	mu         sync.Mutex
	seenPaths  map[string]bool
}

func newPaneTransient() *PaneTransient {
	return &PaneTransient{
		openSelect: ui.NewSignal(""),
		seenPaths:  map[string]bool{},
	}
}

// HasSeen 查询指定路径节点在当前窗格是否已播放过出现动效。
func (t *PaneTransient) HasSeen(path string) bool {
	if t == nil || path == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.seenPaths[path]
}

// MarkSeen 记录指定路径节点已在当前窗格出现，并返回调用前是否已存在（用于重挂不重播淡入与图表入场）。
func (t *PaneTransient) MarkSeen(path string) (alreadySeen bool) {
	if t == nil || path == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.seenPaths == nil {
		t.seenPaths = map[string]bool{}
	}
	alreadySeen = t.seenPaths[path]
	t.seenPaths[path] = true
	return alreadySeen
}

// OpenSelectKey 响应式读取当前窗格展开的下拉框标识，供 ui.Watch 订阅。
func (t *PaneTransient) OpenSelectKey() string {
	if t == nil || t.openSelect == nil {
		return ""
	}
	return t.openSelect.Get()
}

// PeekOpenSelect 无订阅地读取当前窗格展开的下拉框标识。
func (t *PaneTransient) PeekOpenSelect() string {
	if t == nil || t.openSelect == nil {
		return ""
	}
	return t.openSelect.Peek()
}

// SetOpenSelect 更新当前窗格展开的下拉框标识并通知同窗格内所有下拉框同步展开/收起。
func (t *PaneTransient) SetOpenSelect(key string) {
	if t == nil || t.openSelect == nil {
		return
	}
	t.openSelect.Set(key)
}

// BlockState 持久化单个 ```ui 块的用户写入表单值、激活 Tab 与按钮已发送状态快照（值指纹变化自动解锁）。
// 组件与 <State> 声明的默认值仅保存在内存 defaults 中，防止流式后续内容覆盖用户操作；
// 内部响应式版本号信号驱动 Retained 控件、Tab 面板、活节点树与按钮锁定状态增量更新。
type BlockState struct {
	Values         map[string]any               `json:"values,omitempty"`
	Tabs           map[string]string            `json:"tabs,omitempty"`
	Sent           map[string]string            `json:"sent,omitempty"`           // btnKey -> 发送时的 ValuesFingerprint
	SelectedPoints map[string]int               `json:"selectedPoints,omitempty"` // chartKey -> 选中点索引，不进发送内容和指纹
	Quiz           map[string]quiz.Progress     `json:"quiz,omitempty"`           // 测验名 -> 作答进度，不进发送内容和指纹
	Decks          map[string]quiz.DeckProgress `json:"decks,omitempty"`          // 卡片组名 -> 复习进度，不进发送内容和指纹
	Spots          map[string]string            `json:"spots,omitempty"`          // 架构图、天气 -> 停留的模块、步骤或时刻，不进发送内容和指纹
	Dirty          bool                         `json:"-"`                        // 是否已发生用户真实交互（区分默认值填充）
	choices        map[string][]string          // 当前源码的单选控件选项，供按钮动作判断字母答案
	defaults       map[string]any               // 仅驻留内存，不写入 SQLite；与 Values 合并后用于求值、指纹和发送
	held           bool                         // 用户正按住滑块或图中的点拖动，仅主线程访问
	mu             sync.Mutex
	figureTime     map[string]float64        // 图 -> 停留的时刻；对话与侧栏共用，不落盘
	panes          map[string]*PaneTransient // 按 RenderOptions.PaneKey 隔离的瞬态状态，不落盘
	rev            *ui.Signal[uint64]
}

// FigureTime 读取指定图上次停留的时刻，使滚动离开、在侧栏打开后仍是同一画面。
func (s *BlockState) FigureTime(path string) float64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.figureTime[path]
}

// SetFigureTime 记录指定图停留的时刻。
func (s *BlockState) SetFigureTime(path string, at float64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.figureTime == nil {
		s.figureTime = map[string]float64{}
	}
	s.figureTime[path] = at
}

// Held 报告用户是否正按住滑块或图中的点；为真时读数、进度条和图形直接跟手，不做过渡。
func (s *BlockState) Held() bool { return s != nil && s.held }

// SetHeld 记录用户按住或松开了滑块、图中的点。
func (s *BlockState) SetHeld(held bool) {
	if s != nil {
		s.held = held
	}
}

// Transient 返回指定窗格（paneKey）对应的隔离瞬态状态，避免主窗与分屏/独立窗互串。
func (s *BlockState) Transient(paneKey string) *PaneTransient {
	if s == nil {
		return newPaneTransient()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.panes == nil {
		s.panes = map[string]*PaneTransient{}
	}
	tr, ok := s.panes[paneKey]
	if !ok {
		tr = newPaneTransient()
		s.panes[paneKey] = tr
	}
	return tr
}

// NewBlockState 创建初始化完毕的块级状态。
func NewBlockState() *BlockState {
	return &BlockState{
		Values:         map[string]any{},
		Tabs:           map[string]string{},
		Sent:           map[string]string{},
		SelectedPoints: map[string]int{},
		defaults:       map[string]any{},
		rev:            ui.NewSignal(uint64(0)),
	}
}

func (s *BlockState) ensureMaps() {
	if s.Values == nil {
		s.Values = map[string]any{}
	}
	if s.Tabs == nil {
		s.Tabs = map[string]string{}
	}
	if s.Sent == nil {
		s.Sent = map[string]string{}
	}
	if s.SelectedPoints == nil {
		s.SelectedPoints = map[string]int{}
	}
	if s.defaults == nil {
		s.defaults = map[string]any{}
	}
	if s.rev == nil {
		s.rev = ui.NewSignal(uint64(0))
	}
}

// Rev 响应式读取当前块级状态版本号，在绑定、Memo 或 Watch 中读取时自动订阅值/Tab/已发送态更新。
func (s *BlockState) Rev() uint64 {
	if s == nil || s.rev == nil {
		return 0
	}
	return s.rev.Get()
}

// RevPeek 无订阅地读取当前块级状态版本号。
func (s *BlockState) RevPeek() uint64 {
	if s == nil || s.rev == nil {
		return 0
	}
	return s.rev.Peek()
}

func (s *BlockState) bumpRev() {
	if s != nil && s.rev != nil {
		s.rev.Set(s.rev.Peek() + 1)
	}
}

// SetValue 更新表单字段值，并返回是否产生真实变更（改值后 ValuesFingerprint 随之变化，自动解锁已发送按钮）。
func (s *BlockState) SetValue(name string, val any) bool {
	if s == nil || strings.TrimSpace(name) == "" {
		return false
	}
	s.ensureMaps()
	if prev, ok := s.Values[name]; ok && equalAny(prev, val) {
		return false
	}
	s.Values[name] = val
	s.Dirty = true
	s.bumpRev()
	return true
}

// SetTab 切换指定 Tabs 容器的激活标签页并通知响应式订阅；仅在 interactive 为 true 时标记 Dirty。
func (s *BlockState) SetTab(tabsID, tabID string, interactive bool) bool {
	if s == nil || tabsID == "" {
		return false
	}
	s.ensureMaps()
	if s.Tabs[tabsID] == tabID {
		return false
	}
	s.Tabs[tabsID] = tabID
	if interactive {
		s.Dirty = true
	}
	s.bumpRev()
	return true
}

// SetQuiz 记录指定测验的作答进度并通知订阅者。
func (s *BlockState) SetQuiz(name string, p quiz.Progress) {
	if s == nil || name == "" {
		return
	}
	if s.Quiz == nil {
		s.Quiz = map[string]quiz.Progress{}
	}
	s.Quiz[name] = p
	s.Dirty = true
	s.bumpRev()
}

// SetDeck 记录指定卡片组的复习进度并通知订阅者。
func (s *BlockState) SetDeck(name string, p quiz.DeckProgress) {
	if s == nil || name == "" {
		return
	}
	if s.Decks == nil {
		s.Decks = map[string]quiz.DeckProgress{}
	}
	s.Decks[name] = p
	s.Dirty = true
	s.bumpRev()
}

// SetSpot 记录架构图、天气等内容停留的位置并通知订阅者；空位置表示回到初始画面。
func (s *BlockState) SetSpot(name, spot string) {
	if s == nil || name == "" || s.Spots[name] == spot {
		return
	}
	if s.Spots == nil {
		s.Spots = map[string]string{}
	}
	if s.Spots[name] = spot; spot == "" {
		delete(s.Spots, name)
	}
	s.Dirty = true
	s.bumpRev()
}

// SelectedPoint 查询指定图表已确定的选中点索引，不参与表单指纹与发送载荷。
func (s *BlockState) SelectedPoint(chartKey string) (int, bool) {
	if s == nil || chartKey == "" || len(s.SelectedPoints) == 0 {
		return 0, false
	}
	idx, ok := s.SelectedPoints[chartKey]
	return idx, ok
}

// SetSelectedPoint 记录指定图表的选中点索引并通知订阅者；idx < 0 表示清除选中；仅在 interactive 为 true 时标记 Dirty。
func (s *BlockState) SetSelectedPoint(chartKey string, idx int, interactive bool) bool {
	if s == nil || chartKey == "" {
		return false
	}
	if idx < 0 {
		if _, ok := s.SelectedPoints[chartKey]; !ok {
			return false
		}
		delete(s.SelectedPoints, chartKey)
		if interactive {
			s.Dirty = true
		}
		s.bumpRev()
		return true
	}
	s.ensureMaps()
	if prev, ok := s.SelectedPoints[chartKey]; ok && prev == idx {
		return false
	}
	s.SelectedPoints[chartKey] = idx
	if interactive {
		s.Dirty = true
	}
	s.bumpRev()
	return true
}

// SetDefaults 将求值阶段收集到的内存默认值同步至状态（不写入 Values，也不触发持久化或版本号递增）。
func (s *BlockState) SetDefaults(defs map[string]any) {
	if s == nil {
		return
	}
	s.ensureMaps()
	next := make(map[string]any, len(defs))
	for k, v := range defs {
		if v != nil {
			next[k] = v
		}
	}
	s.defaults = next
}

// Value 按「用户写入 Values 优先、内存默认值 defaults 兜底」读取当前字段值。
func (s *BlockState) Value(name string) any {
	if s == nil || name == "" {
		return nil
	}
	if v, ok := s.Values[name]; ok {
		return v
	}
	return s.defaults[name]
}

// MergedValues 返回合并后的值副本（defaults 为底，用户写入 Values 覆盖），供求值、指纹与发送载荷共用。
func (s *BlockState) MergedValues() map[string]any {
	if s == nil {
		return nil
	}
	if len(s.defaults) == 0 && len(s.Values) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(s.defaults)+len(s.Values))
	for k, v := range s.defaults {
		out[k] = v
	}
	for k, v := range s.Values {
		out[k] = v
	}
	return out
}

// Touched 报告用户是否填写、作答或调整过内容，用来决定「重新开始」是否出现。
func (s *BlockState) Touched() bool {
	return s != nil && (len(s.Values) > 0 || len(s.Quiz) > 0 || len(s.Decks) > 0)
}

// ResetValues 清空用户写入的 Values 并保留内存 defaults，标记脏状态并触发一次版本号递增。
func (s *BlockState) ResetValues() bool {
	if s == nil {
		return false
	}
	s.ensureMaps()
	if !s.Touched() {
		return false
	}
	s.Values = map[string]any{}
	s.Quiz, s.Decks, s.Spots = nil, nil, nil
	s.Dirty = true
	s.bumpRev()
	return true
}

// EnsureDefault 在字段尚无用户写入值与默认值时写入内存 defaults，不写 Values、不触发脏标记与信号递增。
func (s *BlockState) EnsureDefault(name string, def any) any {
	if s == nil || strings.TrimSpace(name) == "" {
		return def
	}
	s.ensureMaps()
	if cur, ok := s.Values[name]; ok {
		return cur
	}
	if cur, ok := s.defaults[name]; ok {
		return cur
	}
	if def != nil {
		s.defaults[name] = def
	}
	return def
}

// ValuesFingerprint 计算当前合并值的稳定确定性指纹；用户修改任意字段后指纹立刻改变，使已发送按钮解锁。
func (s *BlockState) ValuesFingerprint() string {
	merged := s.MergedValues()
	if len(merged) == 0 {
		return "empty"
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		_, _ = h.Write([]byte(k))
		_, _ = h.Write([]byte{0})
		raw, _ := json.Marshal(merged[k])
		_, _ = h.Write(raw)
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// IsButtonSent 判断指定按钮在当前表单值下是否已发送（若用户修改了任意表单值，指纹不再匹配则自动解锁）。
func (s *BlockState) IsButtonSent(btnKey string) bool {
	if s == nil || len(s.Sent) == 0 {
		return false
	}
	fp, ok := s.Sent[btnKey]
	return ok && fp != "" && fp == s.ValuesFingerprint()
}

// MarkButtonSent 记录指定按钮在当前表单值下已完成发送，并通知按钮切换至锁定态。
func (s *BlockState) MarkButtonSent(btnKey string) {
	if s == nil || btnKey == "" {
		return
	}
	s.ensureMaps()
	s.Sent[btnKey] = s.ValuesFingerprint()
	s.Dirty = true
	s.bumpRev()
}

// MarshalState 将持久状态序列化为 JSON，供 session.Store.SaveNativeUIState 写入 SQLite。
func (s *BlockState) MarshalState() json.RawMessage {
	if s == nil {
		return nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil
	}
	return json.RawMessage(b)
}

// UnmarshalState 从持久化 JSON 恢复块级状态；坏 JSON 安全返回空白状态。
func UnmarshalState(raw json.RawMessage) *BlockState {
	st := NewBlockState()
	if len(raw) == 0 {
		return st
	}
	_ = json.Unmarshal(raw, st)
	st.ensureMaps()
	return st
}

// Restore 将持久化 JSON 原地恢复到当前 BlockState（不更换指针，保留 defaults、panes 与 rev 订阅）。
// 因为失败时不得破坏已有内存状态，所以先反序列化到临时结构体成功后再整体替换字段。
func (s *BlockState) Restore(raw json.RawMessage) error {
	if s == nil {
		return nil
	}
	s.ensureMaps()
	if len(raw) == 0 {
		return nil
	}
	var snap struct {
		Values         map[string]any               `json:"values,omitempty"`
		Tabs           map[string]string            `json:"tabs,omitempty"`
		Sent           map[string]string            `json:"sent,omitempty"`
		SelectedPoints map[string]int               `json:"selectedPoints,omitempty"`
		Quiz           map[string]quiz.Progress     `json:"quiz,omitempty"`
		Decks          map[string]quiz.DeckProgress `json:"decks,omitempty"`
		Spots          map[string]string            `json:"spots,omitempty"`
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	if snap.Values == nil {
		snap.Values = map[string]any{}
	}
	if snap.Tabs == nil {
		snap.Tabs = map[string]string{}
	}
	if snap.Sent == nil {
		snap.Sent = map[string]string{}
	}
	if snap.SelectedPoints == nil {
		snap.SelectedPoints = map[string]int{}
	}
	s.Values = snap.Values
	s.Tabs = snap.Tabs
	s.Sent = snap.Sent
	s.SelectedPoints = snap.SelectedPoints
	s.Quiz = snap.Quiz
	s.Decks = snap.Decks
	s.Spots = snap.Spots
	s.bumpRev()
	return nil
}

// BuildSendPayload 构造 Button send 点击后的双载荷：
// - displayText：仅用于聊天流用户气泡显示的干净文本（插值后的可读发送语）；
// - modelText：实际发给模型的文本，在 displayText 后附带结构化 <interface-values>…</interface-values>。
func BuildSendPayload(sendTemplate, buttonLabel string, values map[string]any) (displayText, modelText string) {
	return buildSendPayloadWithScope(sendTemplate, buttonLabel, values, values)
}

func buildSendPayloadWithScope(sendTemplate, buttonLabel string, interpScope, formValues map[string]any) (displayText, modelText string) {
	displayText = strings.TrimSpace(Interpolate(sendTemplate, interpScope))
	if displayText == "" {
		displayText = strings.TrimSpace(buttonLabel)
	}
	if displayText == "" {
		return "", ""
	}
	if len(formValues) == 0 {
		return displayText, displayText
	}
	rawJSON, err := json.Marshal(formValues)
	if err != nil || string(rawJSON) == "{}" {
		return displayText, displayText
	}
	modelText = displayText + "\n\n" + interfaceValuesOpen + "\n" + string(rawJSON) + "\n" + interfaceValuesClose
	return displayText, modelText
}

// StripInterfaceValues 剥离用户消息末尾供模型消费的 <interface-values>…</interface-values> 块，
// 返回面向用户气泡与复制展示的干净正文。
func StripInterfaceValues(text string) (clean string, stripped bool) {
	idx := strings.LastIndex(text, interfaceValuesOpen)
	if idx < 0 {
		return text, false
	}
	closeIdx := strings.Index(text[idx:], interfaceValuesClose)
	if closeIdx < 0 {
		return text, false
	}
	after := strings.TrimSpace(text[idx+closeIdx+len(interfaceValuesClose):])
	if after != "" {
		return text, false
	}
	return strings.TrimRight(text[:idx], " \t\r\n"), true
}

// settleValue 收尾已算出的属性值：补全表格里还带花括号的单元格，去掉不是变化量的 delta。
func (ec *evalContext) settleValue(typ, key string, pv PropValue, val any, scope map[string]any) any {
	switch {
	case typ == CompTable && (key == "rows" || key == "columns"):
		return ec.fillCells(val, scope)
	case typ == CompStat && (key == "delta" || key == "change"):
		switch v := val.(type) {
		case float64:
			if ec.bareInput(pv) {
				return nil
			}
		case string:
			if arrow := trendArrows[strings.ToLower(strings.TrimSpace(v))]; arrow != "" {
				return arrow
			}
		}
	}
	return val
}

// trendArrows 把只写了方向的变化量换成箭头，显示成涨跌图标而不是一个英文单词。
var trendArrows = map[string]string{"up": "↑", "down": "↓"}

// bareInput 报告属性是否只写了一个输入变量，如 delta={a}：那是用户正在调的数本身，不是变化量，显示成「+171」只会让人误会。
func (ec *evalContext) bareInput(pv PropValue) bool {
	name := strings.TrimSpace(pv.Expr)
	_, input := ec.defaults[name]
	return pv.IsEx && (input || ec.declared[name] || ec.stateVars[name]) && !ec.calcNames[name]
}

// liftFlatSliders 给没写初始值、又会停在 0 的滑块补上 1：它是除数或曲线的首项系数时，停在 0 会除以零或把曲线压成一条直线。
func liftFlatSliders(roots []*Node) {
	var sliders []*Node
	var exprs []string
	set := map[string]bool{}
	var walk func(nodes []*Node, depth int)
	walk = func(nodes []*Node, depth int) {
		if depth > MaxNestDepth {
			return
		}
		for _, n := range nodes {
			for key, pv := range n.Props {
				set[key] = set[key] || n.Type == CompState
				if pv.IsEx {
					exprs = append(exprs, pv.Expr)
				}
			}
			if fn, ok := n.Props["fn"].Raw.(string); ok {
				exprs = append(exprs, fn)
			}
			if n.Type == CompSlider {
				sliders = append(sliders, n)
			}
			walk(n.Children, depth+1)
		}
	}
	walk(roots, 0)
	for _, n := range sliders {
		name, _ := n.Props["name"].Raw.(string)
		low, _ := dsl.EvalPropValueWithBudget(n.Props["min"], nil, dsl.NewEvalBudget(MaxEvalSteps/20), false)
		high, _ := dsl.EvalPropValueWithBudget(n.Props["max"], nil, dsl.NewEvalBudget(MaxEvalSteps/20), false)
		top := chartNumber(high)
		_, first := n.Props["default"]
		_, value := n.Props["value"]
		if name == "" || set[name] || first || value || !(chartNumber(low) < 0 && top > 0) || !identOnly.MatchString(name) {
			continue
		}
		flat := regexp.MustCompile(`/\s*(?:` + name + `\b|\([^()+-]*\b` + name + `\b[^()+-]*\))|^\s*` + name + `\s*\*`)
		if slices.ContainsFunc(exprs, flat.MatchString) {
			n.SetProp("default", PropValue{Raw: min(1, top/2)})
		}
	}
}

// identOnly 匹配普通变量名。
var identOnly = regexp.MustCompile(`^[A-Za-z_]\w*$`)
