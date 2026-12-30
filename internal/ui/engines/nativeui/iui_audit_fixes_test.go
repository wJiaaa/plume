// iui_audit_fixes_test.go 回归验证第一批审核留下的 4 项功能与安全边界修复。
package nativeui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
)

func TestIUILongAttrNameRejectedWithinBudget(t *testing.T) {
	attr := strings.Repeat("X", 250_000)
	src := "<Each items={range(0,199)}><Each items={range(0,7)}><State " + attr + "={1} /></Each></Each>"

	// 严格模式必须报错。
	if _, _, err := ResolveAndValidate(src, nil); err == nil || !strings.Contains(err.Error(), "exceeds 64") {
		t.Fatalf("strict mode should reject attr name > 64 chars, got err=%v", err)
	}

	// 宽容模式忽略该属性、报一条诊断，且单次耗时不超过 250ms。
	start := time.Now()
	blk, diags, err := ParseLenient(src, false)
	if err != nil {
		t.Fatalf("lenient parse failed: %v", err)
	}
	_, defs, _, evalErr := ResolveBlockLenient(blk, nil, false)
	dur := time.Since(start)
	if evalErr != nil {
		t.Fatalf("lenient eval failed: %v", evalErr)
	}
	if dur > 250*time.Millisecond {
		t.Fatalf("long attr eval took %v > 250ms", dur)
	}
	if len(defs) != 0 {
		t.Fatalf("long attr should be ignored, got defs=%v", defs)
	}
	attrDiags := 0
	for _, d := range diags {
		if d.Code == "invalid_attr" {
			attrDiags++
		}
	}
	if attrDiags != 1 {
		t.Fatalf("expected exactly 1 invalid_attr diagnostic, got %d (%v)", attrDiags, diags)
	}
	t.Logf("long_attr_250k_each_1600: %v", dur)
}

func TestIUIStaticTextAfterBudgetExhausted(t *testing.T) {
	b := dsl.NewEvalBudget(1)
	_ = b.Spend(2) // 模拟步数已耗尽
	got, err := dsl.InterpolateWithBudget("普通静态说明", nil, b, false)
	if err != nil {
		t.Fatalf("static text without '{' must ignore budget error, got err=%v", err)
	}
	if got != "普通静态说明" {
		t.Fatalf("expected original static text, got %q", got)
	}

	// 仍须照常扣费：给定初始步数预算足够时扣费递增。
	b2 := dsl.NewEvalBudget(100)
	if _, err := dsl.InterpolateWithBudget(strings.Repeat("a", 96), nil, b2, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if b2.Steps() != 3 {
		t.Fatalf("expected static text to still spend 3 steps for 96 bytes, got %d", b2.Steps())
	}

	// 含 '{' 的表达式文本在步数耗尽时仍须返回错误。
	b3 := dsl.NewEvalBudget(1)
	_ = b3.Spend(2)
	if _, err := dsl.InterpolateWithBudget("值={1+2}", nil, b3, false); err == nil {
		t.Fatal("dynamic text with '{' must still report budget exhaustion")
	}
}

func TestIUINodeErrorLocalizedNotInternalEnglish(t *testing.T) {
	// 1. 节点文本求值出错：画面只显示本地化文案，不显示英文内部错误。
	badExprSrc := `<Text>值={1+}</Text>`
	st := NewBlockState()
	labels := Labels{NodeError: "此处暂时无法显示"}
	tt := ui.NewTester(func() {
		RenderLive(func() string { return badExprSrc }, func() bool { return false }, st, RenderOptions{
			Key:    "err-node",
			Labels: labels,
		})
	}, 720, 600)
	text := strings.Join(tt.Texts(), "\n")
	if strings.Contains(text, "eval_error") || strings.Contains(text, "syntax") {
		t.Fatalf("node error leaked internal English text: %q", text)
	}

	// 2. 整块致命错误：画面显示本地化文案，不显示英文 unsafe_prop。
	badBlockSrc := `<Button onclick="alert(1)">点我</Button>`
	st2 := NewBlockState()
	tt2 := ui.NewTester(func() {
		RenderLive(func() string { return badBlockSrc }, func() bool { return false }, st2, RenderOptions{
			Key:    "err-block",
			Labels: labels,
		})
	}, 720, 600)
	text2 := strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(text2, "此处暂时无法显示") {
		t.Fatalf("expected localized node error message, got %q", text2)
	}
	if strings.Contains(text2, "unsafe_prop") || strings.Contains(text2, "forbidden") {
		t.Fatalf("block error leaked internal English text: %q", text2)
	}
}

func TestIUIValuesFingerprintIncludesInactiveTabDefaults(t *testing.T) {
	src := `<Stack>
  <Tabs id="t1" default="a">
    <Tab id="a" label="基础"><Input name="host" label="主机" default="localhost" /></Tab>
    <Tab id="b" label="高级"><Input name="token" label="令牌" default="secret-default" /></Tab>
  </Tabs>
  <Button id="submit" label="提交" send="提交配置" />
</Stack>`

	st := NewBlockState()
	sendCount := 0
	tt := ui.NewTester(func() {
		RenderLive(func() string { return src }, func() bool { return false }, st, RenderOptions{
			Key:         "tab-fp",
			Interactive: func() bool { return true },
			Labels:      Labels{Sent: "已发送"},
			OnSend: func(_, _ string) bool {
				sendCount++
				return true
			},
		})
	}, 720, 600)
	defer tt.Close()
	tt.Frame()

	// 指纹必须覆盖所有实际参与发送的有效默认值（含非默认页签中的 token）。
	expected := NewBlockState()
	expected.SetDefaults(map[string]any{"host": "localhost", "token": "secret-default"})
	if got, want := st.ValuesFingerprint(), expected.ValuesFingerprint(); got != want {
		t.Fatalf("fingerprint should cover all effective defaults: got=%s want=%s defaults=%v", got, want, st.defaults)
	}

	// 当前会话发送后锁定，避免重复发送；持久化并重新加载同一块后保持锁定。
	clickByText(t, tt, "提交")
	tt.Frame()
	if sendCount != 1 || !st.IsButtonSent("submit") {
		t.Fatalf("expected button sent and locked once, sendCount=%d sent=%v", sendCount, st.Sent)
	}
	clickByText(t, tt, "已发送")
	tt.Frame()
	if sendCount != 1 {
		t.Fatalf("locked button must prevent duplicate send, got sendCount=%d", sendCount)
	}

	reloaded := UnmarshalState(json.RawMessage(st.MarshalState()))
	ttReload := ui.NewTester(func() {
		RenderLive(func() string { return src }, func() bool { return false }, reloaded, RenderOptions{
			Key:         "tab-fp-reload",
			Interactive: func() bool { return true },
			Labels:      Labels{Sent: "已发送"},
		})
	}, 720, 600)
	defer ttReload.Close()
	ttReload.Frame()
	if !reloaded.IsButtonSent("submit") {
		t.Fatalf("reloaded state with matching effective defaults should stay sent: defaults=%v sent=%v curFP=%s",
			reloaded.defaults, reloaded.Sent, reloaded.ValuesFingerprint())
	}

	// 修改非默认页签字段后指纹立即改变并解锁。
	reloaded.SetValue("token", "rotated")
	ttReload.Frame()
	if reloaded.IsButtonSent("submit") {
		t.Fatalf("editing inactive-tab field must unlock sent button")
	}

	// 仅包含激活页签默认值的旧指纹不再被兼容保留。
	partialOnly := NewBlockState()
	partialOnly.SetDefaults(map[string]any{"host": "localhost"})
	partialOnly.MarkButtonSent("submit")
	partialReloaded := UnmarshalState(json.RawMessage(partialOnly.MarshalState()))
	ttPartial := ui.NewTester(func() {
		RenderLive(func() string { return src }, func() bool { return false }, partialReloaded, RenderOptions{
			Key:         "tab-fp-partial",
			Interactive: func() bool { return true },
			Labels:      Labels{Sent: "已发送"},
		})
	}, 720, 600)
	defer ttPartial.Close()
	ttPartial.Frame()
	if partialReloaded.IsButtonSent("submit") {
		t.Fatalf("fingerprint without inactive-tab default must not match full effective defaults")
	}

	assertCleanReactive(t, tt)
	assertCleanReactive(t, ttReload)
	assertCleanReactive(t, ttPartial)
}

func TestIUIInactiveTabDefaultsComputeAndSend(t *testing.T) {
	src := `<Stack>
  <Tabs id="t1" default="a">
    <Tab id="a" label="基础"><Text>基础页</Text></Tab>
    <Tab id="b" label="高级">
      <Slider name="amt" label="金额" min="0" max="200" step="10" default={100} />
      <Slider name="extra" label="附加" min="0" max="100" step="10" default={10} />
      <Text>两倍={amt*2}</Text>
      <Button id="inc" label="加十" do="amt = amt + 10" />
      <Button id="send-btn" label="发送" send="提交金额" />
    </Tab>
  </Tabs>
</Stack>`
	st := NewBlockState()
	var gotModel string
	tt := ui.NewTester(func() {
		RenderLive(func() string { return src }, func() bool { return false }, st, RenderOptions{
			Key:         "inactive-calc",
			Interactive: func() bool { return true },
			Labels:      Labels{Sent: "已发送"},
			OnSend: func(_, modelText string) bool {
				gotModel = modelText
				return true
			},
		})
	}, 720, 600)
	defer tt.Close()
	tt.Frame()

	// 1. 切到第二个页签后，{amt*2} 必须算出 200。
	tabRect, ok := tt.Find("高级")
	if !ok {
		t.Fatalf("tab 高级 not found in %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: tabRect.X + tabRect.W/2, Y: tabRect.Y + tabRect.H/2})
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "两倍=200") {
		t.Fatalf("expected 两倍=200 after switching tab, got %q", tt.Texts())
	}

	// 2. 拖动同页签里的另一个滑杆 extra，两倍=200 仍应保持不变，且发送载荷包含 amt=100。
	extraLbl, ok := tt.Find("附加")
	if !ok {
		t.Fatalf("slider 附加 not found in %q", tt.Texts())
	}
	trackY := extraLbl.Y + extraLbl.H + 16
	tt.Press(ui.Point{X: extraLbl.X + 40, Y: trackY}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: extraLbl.X + 240, Y: trackY})
	tt.Frame()
	tt.Release(ui.Point{X: extraLbl.X + 240, Y: trackY})
	tt.Frame()
	if gotExtra := st.Value("extra"); gotExtra == float64(10) || gotExtra == nil {
		t.Fatalf("expected sibling slider extra to change after drag, got=%v", gotExtra)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "两倍=200") {
		t.Fatalf("expected 两倍=200 after dragging sibling slider, got %q", tt.Texts())
	}

	sendRect, ok := tt.Find("发送")
	if !ok {
		t.Fatalf("send button not found in %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sendRect.X + sendRect.W/2, Y: sendRect.Y + sendRect.H/2})
	tt.Frame()
	if !strings.Contains(gotModel, `"amt":100`) {
		t.Fatalf("expected send payload to include amt=100, got %q", gotModel)
	}

	// 3. 复制内容也包含非默认页签默认值与计算结果。
	copied := RenderBlockForCopy(src, st)
	if !strings.Contains(copied, "金额: 100") || !strings.Contains(copied, "两倍=200") {
		t.Fatalf("expected copy output to include amt=100 and 两倍=200, got %q", copied)
	}

	// 4. do 动作目标校验与求值作用域也包含非默认页签默认值。
	incRect, ok := tt.Find("加十")
	if !ok {
		t.Fatalf("do button 加十 not found in %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: incRect.X + incRect.W/2, Y: incRect.Y + incRect.H/2})
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "两倍=220") {
		t.Fatalf("expected 两倍=220 after do='amt = amt + 10', got %q", tt.Texts())
	}
}
