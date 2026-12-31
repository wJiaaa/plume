// live_test.go 验证 defaults/Values 分离、原地 Restore、ExecuteAction 本地动作、
// RenderLive 64KB 延后解析与流式保旧帧，以及重挂不重播淡入动效。
package nativeui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/quiz"
	"plume/internal/ui/tokens/theme"
)

func TestStateDefaultsSeparationFingerprintAndRestore(t *testing.T) {
	st := NewBlockState()
	st.SetDefaults(map[string]any{"env": "staging", "count": float64(4)})

	// defaults 不落入 Values，不触发 Dirty。
	if len(st.Values) != 0 || st.Dirty {
		t.Fatalf("defaults must not pollute Values or Dirty: values=%+v dirty=%v", st.Values, st.Dirty)
	}
	if st.Value("env") != "staging" {
		t.Fatalf("Value(env) = %v, want staging", st.Value("env"))
	}
	// ValuesFingerprint 与发送载荷均使用合并值。
	fpDefault := st.ValuesFingerprint()
	if fpDefault == "empty" {
		t.Fatal("ValuesFingerprint should include defaults")
	}
	_, model := BuildSendPayload("部署 {env}", "部署", st.MergedValues())
	if !strings.Contains(model, `"env":"staging"`) {
		t.Fatalf("send payload missing default value: %q", model)
	}

	// 用户写入覆盖默认值并解锁按钮。
	st.MarkButtonSent("b1")
	if !st.IsButtonSent("b1") {
		t.Fatal("button should be locked right after MarkButtonSent")
	}
	st.SetValue("env", "prod")
	if st.ValuesFingerprint() == fpDefault {
		t.Fatal("fingerprint must change after SetValue")
	}
	if st.IsButtonSent("b1") {
		t.Fatal("button should unlock after value change")
	}

	// ResetValues 清空用户写入但保留内存 defaults。
	if !st.ResetValues() {
		t.Fatal("ResetValues should report changed")
	}
	if len(st.Values) != 0 || st.Value("env") != "staging" {
		t.Fatalf("after reset expected Values empty and default retained: %+v / %v", st.Values, st.Value("env"))
	}

	// Restore 原地恢复不换指针、保留 defaults 与 rev 递增，并完整往返 persistedBlockState 全部 7 个持久字段。
	ptr := st
	src := NewBlockState()
	src.Values["env"] = "canary"
	src.Tabs["t1"] = "tab2"
	src.Sent["b1"] = "abc"
	src.SelectedPoints["c1"] = 3
	src.SetQuiz("q1", quiz.Progress{Submitted: true})
	src.SetDeck("d1", quiz.DeckProgress{Pos: 2, Flipped: true})
	src.Spots = map[string]string{"arch": "db"}
	raw := src.MarshalState()
	prevRev := st.RevPeek()
	if err := st.Restore(raw); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if st != ptr {
		t.Fatal("Restore must mutate in place")
	}
	if st.Value("env") != "canary" || st.Value("count") != float64(4) || st.Tabs["t1"] != "tab2" ||
		st.Sent["b1"] != "abc" || st.SelectedPoints["c1"] != 3 ||
		!st.Quiz["q1"].Submitted || st.Decks["d1"].Pos != 2 || !st.Decks["d1"].Flipped || st.Spots["arch"] != "db" {
		t.Fatalf("unexpected restored state: %+v count=%v", st.persistedBlockState, st.Value("count"))
	}
	if st.RevPeek() <= prevRev {
		t.Fatal("Restore must bump rev")
	}
	// 坏 JSON 返回错误且不破坏已有内存状态。
	if err := st.Restore(json.RawMessage(`{bad`)); err == nil {
		t.Fatal("expected error for invalid json")
	}
	if st.Value("env") != "canary" {
		t.Fatal("failed Restore must leave existing state intact")
	}
}

func TestExecuteActionScriptLimitsAndAtomicity(t *testing.T) {
	st := NewBlockState()
	st.SetDefaults(map[string]any{"step": float64(1), "open": false})

	// 链式赋值 + 布尔取反 + 共享作用域。
	changed, err := ExecuteAction("step = step + 1; open = !open; next = step * 10", st, nil, nil, nil)
	if err != nil || !changed {
		t.Fatalf("ExecuteAction failed: changed=%v err=%v", changed, err)
	}
	if st.Values["step"] != float64(2) || st.Values["open"] != true || st.Values["next"] != float64(20) {
		t.Fatalf("unexpected action values: %+v", st.Values)
	}

	// reset() 后衔接赋值：先清回 defaults 再加 5。
	if _, err := ExecuteAction("reset(); step = step + 5", st, nil, nil, nil); err != nil {
		t.Fatalf("reset + assign failed: %v", err)
	}
	if st.Values["step"] != float64(6) {
		t.Fatalf("expected step=6 after reset()+5, got %v", st.Values["step"])
	}
	if _, hasNext := st.Values["next"]; hasNext {
		t.Fatal("reset() should clear previous user-written next")
	}

	// 16 条上限。
	tooMany := strings.Repeat("step = step + 1; ", 17)
	if _, err := ExecuteAction(tooMany, st, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "limit_action_stmts") {
		t.Fatalf("expected limit_action_stmts, got %v", err)
	}

	// 失败原子性：第 2 条失败时第 1 条不得落入 st.Values。
	before := st.Values["step"]
	if _, err := ExecuteAction("step = 99; bad = unknownFunc()", st, nil, nil, nil); err == nil {
		t.Fatal("expected forbidden_call error")
	}
	if st.Values["step"] != before {
		t.Fatalf("failed action mutated state: got %v want %v", st.Values["step"], before)
	}

	// 状态变量 200 上限。
	bigSt := NewBlockState()
	defs := make(map[string]any, MaxStateVars)
	for i := 0; i < MaxStateVars; i++ {
		defs[string(rune('a'))+jsonNumber(i)] = float64(i)
	}
	bigSt.SetDefaults(defs)
	if _, err := ExecuteAction("overflowVar = 1", bigSt, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "limit_state_vars") {
		t.Fatalf("expected limit_state_vars, got %v", err)
	}
	// CalcScope 变量同样计入 200 状态变量上限。
	calcSt := NewBlockState()
	calcDefs := make(map[string]any, MaxStateVars-1)
	for i := 0; i < MaxStateVars-1; i++ {
		calcDefs["v"+jsonNumber(i)] = float64(i)
	}
	calcSt.SetDefaults(calcDefs)
	if _, err := ExecuteAction("overflowVar = 1", calcSt, nil, nil, map[string]any{"derived": 1}); err == nil || !strings.Contains(err.Error(), "limit_state_vars") {
		t.Fatalf("expected limit_state_vars counting calcScope, got %v", err)
	}
}

func jsonNumber(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func TestRenderLiveThresholdKeepPreviousAndMotionOnce(t *testing.T) {
	srcSig := ui.NewSignal(`<Card title="初始"><Text>首版内容</Text></Card>`)
	openSig := ui.NewSignal(true)
	st := NewBlockState()

	tt := ui.NewTester(func() {
		RenderLive(srcSig.Get, openSig.Get, st, RenderOptions{
			Key:           "live-t",
			PaneKey:       "pane-1",
			Interactive:   func() bool { return true },
			ReducedMotion: false,
		})
	}, 420, 260)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("首版内容") {
		t.Fatalf("expected initial content, texts=%q", tt.Texts())
	}

	// 1. 流式写入超过 64KB 时保留上一版画面，直到闭合。
	huge := `<Card title="超大"><Text>` + strings.Repeat("甲", LiveParseMaxBytes) + `</Text></Card>`
	srcSig.Set(huge)
	tt.Frame()
	if !tt.HasText("首版内容") {
		t.Fatal("open source > 64KB must preserve previous frame")
	}

	// 2. 流式写到一半遇到致命错误（禁用属性 style）仍保留上一版画面。
	srcSig.Set(`<Card style="color:red"><Text>坏帧</Text></Card>`)
	tt.Frame()
	if !tt.HasText("首版内容") || tt.HasText("坏帧") {
		t.Fatal("fatal error during streaming must preserve previous frame")
	}

	// 3. 合法更新后同帧呈现，闭合后保持稳定。
	srcSig.Set(`<Card title="更新"><Text>第二版内容</Text></Card>`)
	openSig.Set(false)
	tt.Frame()
	if !tt.HasText("第二版内容") {
		t.Fatalf("expected updated content after close, texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)

	// 4. 节点出现淡入只动一次：重挂且 PaneTransient 已记录 seen 时不启动 OnFrame。
	tr := st.Transient("pane-motion")
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	mountOnce := func(expectAnim bool, name string) {
		mtt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			box := ui.Box().Style(s.Width(100), s.Height(30))
			attachNodeEnterMotion(box, "0", tr, theme.Reader(), false)
		}, 160, 80)
		defer mtt.Close()
		mtt.Frame()
		if got := mtt.FrameRequested(); got != expectAnim {
			t.Fatalf("%s: FrameRequested=%v, want %v", name, got, expectAnim)
		}
		if expectAnim {
			mtt.Advance(200 * time.Millisecond)
			mtt.Frame()
			if mtt.FrameRequested() {
				t.Fatalf("%s: enter motion must settle to 0fps after 160ms", name)
			}
		}
	}
	mountOnce(true, "first mount")
	mountOnce(false, "remount")
}
