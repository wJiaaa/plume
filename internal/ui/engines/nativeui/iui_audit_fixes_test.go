// iui_audit_fixes_test.go 回归验证第一批审核留下的 4 项功能与安全边界修复。
package nativeui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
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
	b := newEvalBudget(1)
	b.steps = 2 // 模拟步数已耗尽
	got, err := interpolateWithBudget("普通静态说明", nil, b, false)
	if err != nil {
		t.Fatalf("static text without '{' must ignore budget error, got err=%v", err)
	}
	if got != "普通静态说明" {
		t.Fatalf("expected original static text, got %q", got)
	}

	// 仍须照常扣费：给定初始步数预算足够时扣费递增。
	b2 := newEvalBudget(100)
	if _, err := interpolateWithBudget(strings.Repeat("a", 96), nil, b2, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if b2.steps != 3 {
		t.Fatalf("expected static text to still spend 3 steps for 96 bytes, got %d", b2.steps)
	}

	// 含 '{' 的表达式文本在步数耗尽时仍须返回错误。
	b3 := newEvalBudget(1)
	b3.steps = 2
	if _, err := interpolateWithBudget("值={1+2}", nil, b3, false); err == nil {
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

func TestIUILegacyArchiveInactiveTabSentPreserved(t *testing.T) {
	src := `<Stack>
  <Tabs id="t1" default="a">
    <Tab id="a" label="基础"><Input name="host" label="主机" default="localhost" /></Tab>
    <Tab id="b" label="高级"><Input name="token" label="令牌" default="secret-default" /></Tab>
  </Tabs>
  <Button id="submit" label="提交" send="提交配置" />
</Stack>`
	// 构造旧版存档：用户从未打开高级页签，当时只在默认值里记录了激活页签的 host="localhost"。
	oldState := NewBlockState()
	oldState.SetDefaults(map[string]any{"host": "localhost"})
	oldState.MarkButtonSent("submit")
	raw := oldState.MarshalState()
	// 重新加载旧存档并走宽容渲染路径。
	reloaded := UnmarshalState(json.RawMessage(raw))
	tt := ui.NewTester(func() {
		RenderLive(func() string { return src }, func() bool { return false }, reloaded, RenderOptions{
			Key:         "legacy-tab",
			Interactive: func() bool { return true },
			Labels:      Labels{Sent: "已发送"},
		})
	}, 720, 600)
	_ = tt
	if !reloaded.IsButtonSent("submit") {
		t.Fatalf("legacy archive lost sent status because inactive tab defaults were collected: defaults=%v values=%v sent=%v curFP=%s",
			reloaded.defaults, reloaded.Values, reloaded.Sent, reloaded.ValuesFingerprint())
	}
}
