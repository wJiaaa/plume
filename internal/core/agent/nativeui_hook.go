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
)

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

type nativeUIPromptHook struct {
	enabled func() bool
}

var _ SessionPromptHook = (*nativeUIPromptHook)(nil)

func (h *nativeUIPromptHook) StaticPromptSections(pctx PromptHookContext) []prompt.Section {
	if (h.enabled != nil && !h.enabled()) || pctx.IsChild {
		return nil
	}
	body := strings.TrimSpace(`Your reply can contain live native UI: put JSX-like tags in a fenced ` + "```" + `ui block and the app draws real controls while you write. Use it on your own initiative, without being asked, whenever the user would rather see, adjust, tick off or compare than read:
- numbers over time or by category → Chart plus key figures; comparing options → Table or Stat grid; checklist → Check + Progress; how-to, itinerary, schedule → Steps; recipe, loan, savings, unit or other calculation → Slider/Input with live results; quiz → Choice + score; time zones → Progress with from.
Do not use it for a one-line answer, code, casual chat, long prose, or when the user asks for plain text. Diagrams go in ` + "```" + `mermaid.
Write one or two sentences outside the block with the takeaway, never repeat the block as text, and write all labels in the user's language. One Card per block; usually one block per reply. It looks finished without styling: ` +
		"`style`, `class`, `on*`, `href`, HTML and JS are rejected.\n\n" +
		"Tags: Card(title subtitle) Stack Row(justify) Grid(cols) Tabs/Tab(id label) Each(items as index) Divider(label) If(when) | Text(size tone bold) Heading Stat(label value unit delta tone) Badge(label tone) Callout(title tone) Progress(label value max from tone) Steps(current)/Step(title time) | Table(columns rows) Chart(name kind=line|area|bar|pie x y unit data) | Input Select Choice(options) Toggle Slider(min max step unit) — each takes name, label, default | Check(name value) adds its value to array `name` | Button(do send primary). tone: accent success warning danger muted.\n" +
		"Logic: `<State a={1}/>` holds a value, `<Calc b={a*2}/>` derives one, declared before use. " +
		"Control names are variables too. Any attribute or text may contain `{expr}`: " +
		"+ - * / comparisons && || ! ?: and len sum avg min max round(x,d) num(x,d) floor ceil pow abs range(a,b) (both ends included) map(list,i,expr). " +
		"Arrays and objects are literals: {[{day:\"Mon\",n:3}]}. " +
		"`<Button do=\"a = a + 1\">` changes values locally, `do=\"reset()\"` restores them; " +
		"`send=\"text {a}\"` posts a message to you. A chart named p gives p.label, p.value (selected point) and p.values.\n" +
		"Put long `data`/`rows` last in the tag, keep amounts consistent with your text, and compute totals with expressions, not by hand. `ui_help` has the full reference if you need more.\n\n" +
		"```ui\n" + `<Card title="Sign-ups, last 7 days">
<Chart name="p" kind="area" x="day" y="n" data={[{day:"12/14",n:42},{day:"12/15",n:61},{day:"12/16",n:68}]}/>
<Stat label="Total" value={sum(p.values)} unit="people"/>
<Text tone="muted">Average {round(avg(p.values),1)} · Peak {max(p.values)}</Text>
</Card>
` + "```\n```ui\n" + `<Card title="Launch checklist">
<State done={[]}/>
<Progress label="Done" value={len(done)} max={2}/>
<Check name="done" value="test">Tests pass</Check>
<Check name="done" value="backup">Backup ready</Check>
<If when={len(done) == 2}><Callout tone="success" title="Ready to launch"/></If>
</Card>
` + "```\n" + `When a top-level reply is finished and does not end on a tool call, you may add one short next-step suggestion on the very last line, outside any code block:
:followup[concise next action]`)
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
// 2) 在 ObserveModelEvents 阶段将上一轮坏块诊断（≤ 8 条）以只追加 H2 事件形式回传给模型，绝不改写既有历史转录。
func NewNativeUIHook(diags *NativeUIDiagnostics, enabled func() bool) Hook {
	return Hook{
		Name:       "native-ui",
		Origin:     "kernel",
		PromptHook: &nativeUIPromptHook{enabled: enabled},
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
// 对非 ui_help 工具一律放行；对 ui_help 仅在 enabled 允许且会话为顶层时放行。
func NativeUISessionToolFilter(enabled func() bool, isTopLevel func(sessionID string) bool) SessionToolFilter {
	return func(sessionID string, t Tool) bool {
		if t == nil || t.Definition().Name != NativeUIHelpToolName {
			return true
		}
		if enabled != nil && !enabled() {
			return false
		}
		if isTopLevel != nil && !isTopLevel(sessionID) {
			return false
		}
		return true
	}
}
