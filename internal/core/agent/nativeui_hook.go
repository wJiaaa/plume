// nativeui_hook.go 实现原生界面块诊断存储、顶层静态提示词钩子、下轮诊断副本注入与会话工具过滤。
package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

const (
	// NativeUIPromptSectionID 为原生界面块与 :followup 静态系统提示词段标识（参与首轮冻结）。
	NativeUIPromptSectionID = "nativeui:rules"
	nativeUIDiagOpenTag     = "<native-ui-diagnostics>"
	nativeUIDiagCloseTag    = "</native-ui-diagnostics>"
	// maxNativeUIRedo 限制同一轮内因界面写错而重画的次数，避免模型反复改不对时一直循环。
	maxNativeUIRedo = 2
)

// NativeUICheck 检查一步回复里的界面块，返回必须由模型更正的问题；由装配层注入，会话不适用时返回空。
type NativeUICheck func(sessionID, reply string) []string

// NativeUIDiagnosticItem 描述一条 ```ui 解析或门限校验失败的诊断记录。
type NativeUIDiagnosticItem struct {
	BlockKey string
	Message  string
}

// NativeUIDiagnostics 按会话线程安全维护待在下轮用户请求副本中回传给模型的诊断条目（每会话最多 8 条）。
type NativeUIDiagnostics struct {
	mu      sync.Mutex
	bySess  map[string][]NativeUIDiagnosticItem
	seenKey map[string]map[string]string // sessionID -> blockKey -> lastMessage，避免同一坏块每帧重复刷屏
}

// NewNativeUIDiagnostics 构造原生界面块诊断存储。
func NewNativeUIDiagnostics() *NativeUIDiagnostics {
	return &NativeUIDiagnostics{
		bySess:  map[string][]NativeUIDiagnosticItem{},
		seenKey: map[string]map[string]string{},
	}
}

// Record 记录指定会话的一条原生界面块诊断；同一块相同错误去重，超出 8 条保留最新 8 条。
func (s *NativeUIDiagnostics) Record(sessionID, blockKey, message string) {
	sid := strings.TrimSpace(sessionID)
	msg := strings.TrimSpace(message)
	if s == nil || sid == "" || msg == "" {
		return
	}
	bk := strings.TrimSpace(blockKey)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bySess == nil {
		s.bySess = map[string][]NativeUIDiagnosticItem{}
	}
	if s.seenKey == nil {
		s.seenKey = map[string]map[string]string{}
	}
	if bk != "" {
		if s.seenKey[sid] == nil {
			s.seenKey[sid] = map[string]string{}
		}
		if s.seenKey[sid][bk] == msg {
			return
		}
		s.seenKey[sid][bk] = msg
	}
	list := append(s.bySess[sid], NativeUIDiagnosticItem{BlockKey: bk, Message: msg})
	if len(list) > MaxNativeUIDiagnosticsPerSession {
		// 拷贝定长窗口切片，避免重复追加后底层数组持续保留旧诊断引用。
		trimmed := make([]NativeUIDiagnosticItem, MaxNativeUIDiagnosticsPerSession)
		copy(trimmed, list[len(list)-MaxNativeUIDiagnosticsPerSession:])
		list = trimmed
	}
	s.bySess[sid] = list
}

// TakeForModel 原子取出并清空指定会话积攒的诊断列表（至多 8 条），供下轮模型请求副本附带。
func (s *NativeUIDiagnostics) TakeForModel(sessionID string) []NativeUIDiagnosticItem {
	sid := strings.TrimSpace(sessionID)
	if s == nil || sid == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.bySess[sid]
	if len(list) == 0 {
		return nil
	}
	out := make([]NativeUIDiagnosticItem, len(list))
	copy(out, list)
	delete(s.bySess, sid)
	return out
}

// PeekCount 返回指定会话当前待注入的诊断条目数（供测试与诊断检查）。
func (s *NativeUIDiagnostics) PeekCount(sessionID string) int {
	sid := strings.TrimSpace(sessionID)
	if s == nil || sid == "" {
		return 0
	}
	s.mu.Lock()
	n := len(s.bySess[sid])
	s.mu.Unlock()
	return n
}

// Clear 清空指定会话的诊断与去重记录（用于会话删除、功能停用或重置）。
func (s *NativeUIDiagnostics) Clear(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if s == nil || sid == "" {
		return
	}
	s.mu.Lock()
	delete(s.bySess, sid)
	delete(s.seenKey, sid)
	s.mu.Unlock()
}

// ClearAll 清空全部会话的诊断状态（偏好停用时调用）。
func (s *NativeUIDiagnostics) ClearAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	clear(s.bySess)
	clear(s.seenKey)
	s.mu.Unlock()
}

// nativeUIPromptBody 只写何时用、标签清单与最容易写错的地方；完整写法由 ui_help 按需提供，长度受单测约束。
const nativeUIPromptBody = "Put JSX-like tags in a fenced ```ui block; the app draws them. " + `Use it unasked, in the first reply, for:
- quiz, exam: Quiz; functions, geometry, physics, their animation: Figure + Slider; words: Flashcards; architecture, process: Diagram; weather, what to wear, even from given numbers: Weather; data: Chart + Stat.
- trip: Tabs + Steps + cost; hard choice: weight Sliders + bar Chart; to-dos: Check per item + Progress; loan, savings, odds, how much: Sliders + live Stat; algorithm: Slider over listed steps + bar Chart highlight.
- anything better seen than read.
Not for one-line answers, code, chat, plain-text requests.
Do arithmetic in your head or <Calc>, never bash. No web page for what these tags can do.
Put the takeaway in 1-2 sentences outside the block; never mention it or tag names (Stat, delta), say the label shown. Use the user's language, data keys too. ` +
	"No HTML, JS, `style`, `class`, `on*` or `href`.\n\n" +
	`Tags: Stack Row Grid(cols) Tabs/Tab(label) Each(items as index) If(when) Card(title) Divider | Text(tone bold) Heading Formula(tex) Stat(label value unit delta) Badge(label tone) Callout(title tone) Progress(label value max) Steps/Step(title time) | Table(columns rows) Chart(name kind=line|area|bar|pie|scatter|radar x y=[keys] unit data; bar also stacked, horizontal, highlight=[index], line=key + lineUnit for a second axis) | Input Select Choice(options) Toggle Slider(min max step unit): name, label, default | Check(name label) | Button(do send primary). tone: accent success warning danger muted.
Quiz(name title)/Question(prompt options answer explain): the app numbers and grades, so no buttons; mode="exam" grades on hand-in. ` + "`answer` is an option's letter or exact text; array = several.\n" +
	`Flashcards(name title)/Flashcard(front sub pos back example translation): sub = pronunciation, required for words.
Diagram(name label steps kind)/Node(id label note group kind)/Edge(from to label note): steps={true} walks it; kind="sequence" only when parties answer each other: Nodes = parties, Edges = messages.
Weather(place time temp feels text kind humidity wind tip)/Day(label kind high low hours=[[hour,temp,text]]): real data only.
Figure(label x=[min,max] y=[min,max] axes grid play) holds Curve(fn|points) Line Arrow(from to) Point(at dragX dragY dragAngle) Circle(at r) Arc Polygon(points) Label(at text) Body(kind at h), each with color, label. Draw a path as one Curve, not Each of Lines. Colors, one per object: blue orange green purple gray ink. play={3} animates 3 s, ` + "`t` in seconds; keep positions inside x/y.\n" +
	"Logic: `<State a={1}/>` holds, `<Calc b={a*2}/>` derives; control names are variables too. Attributes and text take `{expr}`: " +
	"+ - * / comparisons && || ! ?: len sum avg min max round num pow abs sin cos (radians) rad(degrees) range(a,b) map(list,i,expr). " +
	"`do=\"a = a + 1\"` changes values, `send=\"text {a}\"` sends you a message. Chart p gives p.label, p.value, p.values.\n" +
	"`ui_help`: full reference.\n\n" +
	"```ui\n" + `<State a={1}/>
<Figure label="y = a·sin x" x={[-6.3,6.3]} y={[-3,3]} axes={true} grid={true}><Curve fn="a*sin(x)" color="blue"/></Figure>
<Slider name="a" label="a" min={0.5} max={3} step={0.1}/>
` + "```\n" + `A finished reply (not a tool call) may end with one short next step, last line, outside blocks:
:followup[concise next action]`

type nativeUIPromptHook struct {
	enabled func() bool
}

var _ SessionPromptHook = (*nativeUIPromptHook)(nil)

func (h *nativeUIPromptHook) StaticPromptSections(pctx PromptHookContext) []prompt.Section {
	if (h.enabled != nil && !h.enabled()) || pctx.IsChild {
		return nil
	}
	body := strings.TrimSpace(nativeUIPromptBody)
	return []prompt.Section{{
		ID:   NativeUIPromptSectionID,
		Text: "## Intelligent UI & Follow-up Suggestions\n" + body,
	}}
}

func (*nativeUIPromptHook) DynamicPromptSections(_ PromptHookContext) []prompt.Section {
	return nil
}

// NewNativeUIHook 构造原生界面与 :followup 的 Agent 钩子：
// 1) 当 enabled 返回真且为顶层会话时，注入静态 Native UI 与 :followup 提示词规范；
// 2) 在 ObserveModelEvents 阶段将上一轮坏块诊断（≤ 8 条）以只追加 H2 事件形式回传给模型，绝不改写既有历史转录；
// 3) 回复流出时补上漏写的 ```ui 围栏；
// 4) 在回复自然结束时用 check 检查界面块，有错就让模型在同一轮里只重画那一块（check 为 nil 时不检查）。
func NewNativeUIHook(diags *NativeUIDiagnostics, enabled func() bool, check NativeUICheck) Hook {
	return Hook{
		Name:       "native-ui",
		Origin:     "kernel",
		PromptHook: &nativeUIPromptHook{enabled: enabled},
		NewReplyFilter: func() ReplyFilter {
			if enabled != nil && !enabled() {
				return nil
			}
			return newUIFencer()
		},
		ExternalStepEnd: true,
		AfterStepEnd: func(_ context.Context, in StepEndInput) (StepEndResult, error) {
			if !in.NaturalFinish || check == nil || (enabled != nil && !enabled()) {
				return StepEndResult{}, nil
			}
			problems := check(in.SessionID, in.Reply.Text())
			if len(problems) == 0 {
				if in.ContinueCount > 0 {
					diags.TakeForModel(in.SessionID) // 已经改好的旧问题不再带到下一轮
				}
				return StepEndResult{}, nil
			}
			if in.ContinueCount >= maxNativeUIRedo {
				return StepEndResult{}, nil
			}
			diags.TakeForModel(in.SessionID)
			return StepEndResult{Action: StepEndContinue, Guidance: nativeUIRedoGuidance(problems)}, nil
		},
		ObserveModelEvents: func(ctx context.Context, history []llm.Message) []prompt.EventInput {
			if (enabled != nil && !enabled()) || diags == nil || len(history) == 0 {
				return nil
			}
			sid := SessionIDFromContext(ctx)
			if sid == "" {
				return nil
			}
			items := diags.TakeForModel(sid)
			if len(items) == 0 {
				return nil
			}
			note := FormatNativeUIDiagnostics(items)
			if note == "" {
				return nil
			}
			return []prompt.EventInput{{
				ID:       "event:native_ui_diagnostics",
				Kind:     "native_ui_diagnostics",
				RawText:  note,
				Persist:  false,
				Priority: 2,
			}}
		},
	}
}

func nativeUIRedoGuidance(problems []string) string {
	if len(problems) > MaxNativeUIDiagnosticsPerSession {
		problems = problems[:MaxNativeUIDiagnosticsPerSession]
	}
	return "The ```ui block you just wrote cannot be shown correctly:\n- " + strings.Join(problems, "\n- ") +
		"\nReply with only the complete corrected ```ui block. It replaces the broken one, so do not apologize, explain, or repeat your other text."
}

// FormatNativeUIDiagnostics 将最多 8 条原生界面块诊断格式化为结构化文本块，供 H2 事件回传给模型。
func FormatNativeUIDiagnostics(diags []NativeUIDiagnosticItem) string {
	if len(diags) == 0 {
		return ""
	}
	if len(diags) > MaxNativeUIDiagnosticsPerSession {
		diags = diags[len(diags)-MaxNativeUIDiagnosticsPerSession:]
	}
	var sb strings.Builder
	sb.WriteString(nativeUIDiagOpenTag)
	sb.WriteByte('\n')
	for _, d := range diags {
		if d.BlockKey != "" {
			fmt.Fprintf(&sb, "- [%s] %s\n", d.BlockKey, d.Message)
		} else {
			fmt.Fprintf(&sb, "- %s\n", d.Message)
		}
	}
	sb.WriteString(nativeUIDiagCloseTag)
	return sb.String()
}

// NativeUISessionToolFilter 返回按原生界面开关与顶层会话资格过滤 ui_help 工具的会话过滤器。
// 关闭智能界面时一并隐藏 ui_help 与画页面的工具；ui_help 还要求会话为顶层，其余工具一律放行。
func NativeUISessionToolFilter(enabled func() bool, isTopLevel func(sessionID string) bool) SessionToolFilter {
	return func(sessionID string, t Tool) bool {
		if t == nil {
			return true
		}
		name := t.Definition().Name
		if name != NativeUIHelpToolName && name != nativeUIPageToolName {
			return true
		}
		if enabled != nil && !enabled() {
			return false
		}
		if name == nativeUIPageToolName {
			return true
		}
		if isTopLevel != nil && !isTopLevel(sessionID) {
			return false
		}
		return true
	}
}
