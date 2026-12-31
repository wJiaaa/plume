// actions.go 渲染 Button，并实现它的本地安全动作脚本解析与原子执行（分号隔开的赋值与 reset()）。
package nativeui

import (
	"fmt"
	"maps"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func cloneScopeMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// mergeChartRefs 将当前作用域内已登记的命名图表引用补进按钮私有 CalcScope，
// 避免污染共享 calcScope 或写入持久化表单值 merged。
func mergeChartRefs(calcScope, scope map[string]any, chartNames map[string]bool) map[string]any {
	out := cloneScopeMap(calcScope)
	for name := range chartNames {
		if val, ok := scope[name]; ok {
			if out == nil {
				out = make(map[string]any, len(chartNames))
			}
			out[name] = val
		}
	}
	return out
}

// ExecuteAction 解析并原子执行 <Button do="..."> 本地动作脚本，返回是否产生实际状态变更。
// 单次最多执行 MaxActionStmts 条语句、共享 MaxEvalSteps 步数预算、总状态变量不超过 MaxStateVars；
// 任意语句校验或求值失败时直接返回错误，不写入半截脏状态。
func ExecuteAction(
	script string,
	st *BlockState,
	dataScope, localScope, calcScope map[string]any,
) (bool, error) {
	if st == nil || strings.TrimSpace(script) == "" {
		return false, nil
	}
	st.ensureMaps()
	stmts, err := splitActionStatements(script)
	if err != nil {
		return false, err
	}
	if len(stmts) == 0 {
		return false, nil
	}
	if len(stmts) > MaxActionStmts {
		return false, fmt.Errorf("limit_action_stmts: action exceeds %d statements", MaxActionStmts)
	}

	nextValues := cloneScopeMap(st.Values)
	if nextValues == nil {
		nextValues = map[string]any{}
	}
	evalScope := buildActionScope(dataScope, st.defaults, nextValues, calcScope, localScope)
	budget := newChoiceBudget(st.choices, MaxEvalSteps)
	changed := false

	for _, stmt := range stmts {
		if isResetCall(stmt) {
			if len(nextValues) > 0 {
				changed = true
			}
			nextValues = map[string]any{}
			evalScope = buildActionScope(dataScope, st.defaults, nextValues, calcScope, localScope)
			continue
		}
		target, rhs, err := splitAssignment(stmt)
		if err != nil {
			return false, err
		}
		if err := validateActionTarget(target, st.defaults, nextValues, calcScope); err != nil {
			return false, err
		}
		val, err := dsl.EvalExprWithBudget(rhs, evalScope, budget, 0)
		if err != nil {
			return false, fmt.Errorf("action_eval on %q: %w", target, err)
		}
		if err := dsl.CheckValueSize(val, budget); err != nil {
			return false, fmt.Errorf("action_eval on %q: %w", target, err)
		}
		prev, existed := nextValues[target]
		if !existed || !equalAny(prev, val) {
			changed = true
		}
		nextValues[target] = val
		evalScope[target] = val
	}

	if !changed {
		return false, nil
	}
	st.Values = nextValues
	st.Dirty = true
	st.bumpRev()
	return true, nil
}

func buildActionScope(
	dataScope, defaults, values, calcScope, localScope map[string]any,
) map[string]any {
	size := len(dataScope) + len(defaults) + len(values) + len(calcScope) + len(localScope)
	out := make(map[string]any, size)
	for _, m := range []map[string]any{dataScope, defaults, values, calcScope, localScope} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func splitActionStatements(script string) ([]string, error) {
	var out []string
	depthParen, depthBracket, depthBrace := 0, 0, 0
	inQuote := byte(0)
	start := 0
	for i := 0; i < len(script); i++ {
		ch := script[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(script) {
				i++
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case '(':
			depthParen++
		case ')':
			if depthParen > 0 {
				depthParen--
			}
		case '[':
			depthBracket++
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
		case '{':
			depthBrace++
		case '}':
			if depthBrace > 0 {
				depthBrace--
			}
		case ';':
			if depthParen == 0 && depthBracket == 0 && depthBrace == 0 {
				if seg := strings.TrimSpace(script[start:i]); seg != "" {
					out = append(out, seg)
				}
				start = i + 1
			}
		}
	}
	if inQuote != 0 {
		return nil, fmt.Errorf("action_syntax: unclosed string literal")
	}
	if seg := strings.TrimSpace(script[start:]); seg != "" {
		out = append(out, seg)
	}
	return out, nil
}

func isResetCall(stmt string) bool {
	s := strings.TrimSpace(stmt)
	if !strings.HasPrefix(s, "reset") {
		return false
	}
	rest := strings.TrimSpace(s[len("reset"):])
	if !strings.HasPrefix(rest, "(") || !strings.HasSuffix(rest, ")") {
		return false
	}
	return strings.TrimSpace(rest[1:len(rest)-1]) == ""
}

func splitAssignment(stmt string) (target, rhs string, err error) {
	depthParen, depthBracket, depthBrace := 0, 0, 0
	inQuote := byte(0)
	eqIdx := -1
	for i := 0; i < len(stmt); i++ {
		ch := stmt[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(stmt) {
				i++
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case '(':
			depthParen++
		case ')':
			if depthParen > 0 {
				depthParen--
			}
		case '[':
			depthBracket++
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
		case '{':
			depthBrace++
		case '}':
			if depthBrace > 0 {
				depthBrace--
			}
		case '=':
			if depthParen != 0 || depthBracket != 0 || depthBrace != 0 {
				continue
			}
			var prev, next byte
			if i > 0 {
				prev = stmt[i-1]
			}
			if i+1 < len(stmt) {
				next = stmt[i+1]
			}
			if prev == '=' || prev == '!' || prev == '<' || prev == '>' || next == '=' {
				continue
			}
			eqIdx = i
		}
		if eqIdx >= 0 {
			break
		}
	}
	if eqIdx <= 0 {
		return "", "", fmt.Errorf("action_syntax: invalid statement %q", stmt)
	}
	target = strings.TrimSpace(stmt[:eqIdx])
	rhs = strings.TrimSpace(stmt[eqIdx+1:])
	if target == "" || rhs == "" {
		return "", "", fmt.Errorf("action_syntax: invalid assignment %q", stmt)
	}
	return target, rhs, nil
}

func validateActionTarget(target string, defaults, values, calcScope map[string]any) error {
	if !isSimpleActionIdent(target) {
		return fmt.Errorf("action_syntax: invalid variable name %q", target)
	}
	if target == "true" || target == "false" || target == "null" || target == "nil" {
		return fmt.Errorf("action_syntax: reserved identifier %q", target)
	}
	if dsl.IsForbiddenPropName(target) {
		return fmt.Errorf("unsafe_prop: variable %q is forbidden", target)
	}
	if _, ok := defaults[target]; ok {
		return nil
	}
	if _, ok := values[target]; ok {
		return nil
	}
	total := len(defaults)
	for k := range values {
		if _, ok := defaults[k]; !ok {
			total++
		}
	}
	for k := range calcScope {
		if _, ok := defaults[k]; ok {
			continue
		}
		if _, ok := values[k]; ok {
			continue
		}
		total++
	}
	if total+1 > MaxStateVars {
		return fmt.Errorf("limit_state_vars: state variables exceed hard limit of %d", MaxStateVars)
	}
	return nil
}

func isSimpleActionIdent(s string) bool {
	return s != "" && (s[0] < '0' || s[0] > '9') && dsl.WordEnd(s, 0, len(s), false) == len(s)
}

type btnStyleKey struct {
	sent    bool
	primary bool
}

// renderButton 渲染按钮：do 就地改值，send 把插值后的文字作为用户消息发出，发出后锁定到任一表单值变化为止。
func (r *renderCtx) renderButton(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	lblFn := func() string {
		cur := readNode()
		if lbl := dsl.PropString(cur.Props, "label", "text"); lbl != "" {
			return lbl
		}
		if cur.Text != "" {
			return cur.Text
		}
		return r.labels.Send
	}
	initLbl := ui.Untrack(lblFn)
	initSend := dsl.PropString(n.Props, "send")
	key := r.nodeKey(n, "btn")
	btnID := dsl.PropString(n.Props, "id", "name")
	if btnID == "" {
		btnID = fmt.Sprintf("%s:%s", initLbl, initSend)
		if n.Path != "" {
			btnID += "@" + n.Path
		}
	} else if n.EachPath != "" {
		btnID += "@" + n.EachPath
	}

	sentMemo := ui.NewMemo(func() bool {
		cur := readNode()
		if strings.TrimSpace(dsl.PropString(cur.Props, "send")) == "" {
			return false
		}
		_ = r.state.Rev()
		return r.state.IsButtonSent(btnID)
	})
	disabledFn := func() bool {
		cur := readNode()
		hasSend := strings.TrimSpace(dsl.PropString(cur.Props, "send")) != ""
		hasDo := strings.TrimSpace(dsl.PropString(cur.Props, "do")) != ""
		nodeDis := dsl.PropBool(cur.Props, "disabled")
		if hasSend {
			return !r.canSend() || nodeDis || sentMemo.Get()
		}
		if hasDo {
			return !r.isInteractive() || nodeDis
		}
		return true
	}

	btnKeyFn := func() btnStyleKey {
		return btnStyleKey{
			sent:    sentMemo.Get(),
			primary: dsl.PropBool(readNode().Props, "primary"),
		}
	}
	wrap := ui.Row().Key(key + "-wrap") // 横向容器让按钮保持自身宽度，不被竖排的父级拉满
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(btnKeyFn, func(bk btnStyleKey) {
			initCur := ui.Untrack(readNode)
			recordNodeBuild("button", initCur.Path)
			tone := action.ToneOutline
			if bk.primary {
				tone = action.TonePrimary
			}
			var ic *ui.SVG
			if bk.sent {
				tone = action.ToneSoft
				ic = icons.Check
			}
			displayLabel := func() string {
				if bk.sent {
					return r.labels.Sent
				}
				return lblFn()
			}
			onClick := func() {
				if !ui.Untrack(disabledFn) {
					r.pressButton(readNode, lblFn, btnID)
				}
			}
			if tone == action.ToneOutline {
				r.outlineButton(key, displayLabel, disabledFn, onClick)
				return
			}
			action.Button(action.ButtonSpec{
				Key:      key,
				Label:    displayLabel,
				Icon:     ic,
				Tone:     tone,
				Size:     action.SizeMD,
				Disabled: disabledFn,
				OnClick:  onClick,
			})
		})
	})
}

// pressButton 先执行按钮的 do，再把 send 插值后发出；发送成功后把按钮记为已发。
func (r *renderCtx) pressButton(readNode func() *ResolvedNode, label func() string, btnID string) {
	cur := ui.Untrack(readNode)
	sendTpl := strings.TrimSpace(dsl.PropString(cur.Props, "send"))
	if doScript := strings.TrimSpace(dsl.PropString(cur.Props, "do")); doScript != "" {
		changed, err := ExecuteAction(doScript, r.state, cur.DataScope, cur.LocalScope, cur.CalcScope)
		if err != nil {
			return
		}
		if changed {
			r.persist()
			if sendTpl != "" && r.live != nil {
				// 先复用缓存 AST 刷新节点 CalcScope，确保随后 send 读取到最新派生值。
				r.live.apply(r.live.lastSrc, r.live.lastOpen, true)
				cur = ui.Untrack(readNode)
			}
		}
	}
	if sendTpl == "" || r.opts.OnSend == nil {
		return
	}
	merged := r.state.MergedValues()
	scope := make(map[string]any, len(cur.DataScope)+len(merged)+len(cur.LocalScope)+len(cur.CalcScope))
	for _, layer := range []map[string]any{cur.DataScope, merged, cur.CalcScope, cur.LocalScope} {
		maps.Copy(scope, layer)
	}
	disp, model := buildSendPayloadWithScope(sendTpl, ui.Untrack(label), scope, merged)
	if disp == "" || !r.opts.OnSend(disp, model) {
		return
	}
	r.state.MarkButtonSent(btnID)
	r.persist()
}

// outlineButton 渲染描边按钮；深色下默认描边对比度过低，仅非禁用时增强，浅色保持原样。
func (r *renderCtx) outlineButton(key string, label func() string, disabled func() bool, onClick func()) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      key,
		Label:    label,
		Tone:     primitive.ToneOutline,
		Radius:   primitive.RadiusBtn,
		Height:   theme.HeightMD,
		Padding:  s.Padding(0, theme.Space10),
		Align:    s.Center,
		Justify:  s.Center,
		Disabled: disabled,
		ExtraStyle: []s.Attr{
			theme.StyleOf(r.reader(), func(cur theme.Palette) s.Attr {
				if cur.DarkMix <= 0 {
					return s.Of()
				}
				return s.When(func() bool { return !disabled() },
					s.BorderColor(cur.Ink.Alpha(0.22)),
					s.Hover(s.BorderColor(cur.Ink.Alpha(0.32))),
				)
			}),
		},
		OnClick: onClick,
		Children: func(primitive.InteractiveState) {
			ui.Text(label).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightRegular), s.SingleLine(true))
		},
	})
}

// canSendReader 返回带 send 按钮的权限读取器，未配置时回退到 Interactive。
func (o RenderOptions) canSendReader() func() bool {
	if o.CanSend != nil {
		return o.CanSend
	}
	return o.Interactive
}
