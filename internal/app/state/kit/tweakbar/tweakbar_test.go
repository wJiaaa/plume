// tweakbar_test.go 验证共享 Tweak Store 与原生旋钮栏的 6 类控件渲染、80ms 防抖合批、
// 失败显式回滚、初始脏态/切快照零 OwnedWrites 及卸载前清理上报。
package tweakbar

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func testPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func assertReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态效果：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在渲染期非法写信号 OwnedWrites：%v", got)
	}
}

func sampleSchema() *Schema {
	return &Schema{Groups: []Group{{
		ID: "style", Title: "外观参数",
		Controls: []Control{
			{Key: "radius", Label: "圆角", Type: ControlSlider, Value: 8.0, Min: 0, Max: 24, Step: 1},
			{Key: "cols", Label: "列数", Type: ControlNumber, Value: 2.0, Min: 1, Max: 6, Step: 1},
			{Key: "grid", Label: "显示网格", Type: ControlToggle, Value: false},
			{Key: "mode", Label: "排版模式", Type: ControlSelect, Value: "compact", Options: []Option{
				{Label: "紧凑", Value: "compact"}, {Label: "宽松", Value: "relaxed"},
			}},
			{Key: "accent", Label: "主色", Type: ControlColor, Value: "#3366FF"},
			{Key: "caption", Label: "角标文案", Type: ControlText, Value: "Beta"},
		},
	}}}
}

func TestTweakBarDebounceRollbackResetSendAndCleanup(t *testing.T) {
	mZH := locales.In("zh-Hans")
	schema := sampleSchema()
	var (
		applyCalls, resetCalls, sendCalls []map[string]any
		errMsgs, toasts                   []string
		clearedCnt                        int
		applyErr, resetErr, sendErr       error
		store                             *Store
	)
	palSig := ui.NewSignal(testPalette(false))
	mountedSig := ui.NewSignal(true)
	readOnlySig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Show(mountedSig.Get, func() {
			store = NewStore(Config{
				Ctx:       ui.Current(),
				SessionID: func() string { return "sess-1" },
				ApplyTweaks: func(_, _ string, patch map[string]any) error {
					applyCalls = append(applyCalls, maps.Clone(patch))
					return applyErr
				},
				ResetTweaks: func(_, _ string, defaults map[string]any) error {
					resetCalls = append(resetCalls, maps.Clone(defaults))
					return resetErr
				},
				SendTweaks: func(_, _ string, values map[string]any) error {
					sendCalls = append(sendCalls, maps.Clone(values))
					return sendErr
				},
				OnError:       func(msg string) { errMsgs = append(errMsgs, msg) },
				OnClearError:  func() { clearedCnt++ },
				OnNotifyToast: func(_, title, _ string) { toasts = append(toasts, title) },
			})
			store.Sync(Snapshot{ID: "snap-1", Schema: schema})
			ui.OnCleanup(func() {
				store.FlushPending()
				store.Dispose()
			})
			BuildBar(store, BarSpec{KeyPrefix: "tb-unit", SnapshotID: "snap-1", Schema: schema, ReadOnly: readOnlySig.Get})
		})
	}, 560, 600)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	assertReactiveClean(t, tt)

	// 1. Apply 失败显式回滚并上报错误与 Toast，不泄露进后续批次。
	applyErr = errors.New("apply rejected")
	if err := tt.Click("显示网格"); err != nil {
		t.Fatalf("点击显示网格失败：%v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if len(applyCalls) != 1 || applyCalls[0]["grid"] != true || len(errMsgs) != 1 || len(toasts) != 1 || store.IsDirty() {
		t.Fatalf("Apply 失败回滚异常：calls=%+v errs=%v toasts=%v dirty=%v", applyCalls, errMsgs, toasts, store.IsDirty())
	}

	// 2. 连续编辑两控件在 80ms 窗口内不提前提交，到期后合批落地且不含已回滚键。
	applyErr = nil
	if err := tt.Click("宽松"); err != nil {
		t.Fatalf("点击宽松失败：%v", err)
	}
	if err := tt.Click("列数 +"); err != nil {
		t.Fatalf("点击列数加号失败：%v", err)
	}
	tt.Advance(30 * time.Millisecond)
	if len(applyCalls) != 1 {
		t.Fatalf("80ms 窗口内不应提前落地：calls=%d", len(applyCalls))
	}
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if len(applyCalls) != 2 || applyCalls[1]["mode"] != "relaxed" || applyCalls[1]["cols"] != 3.0 || clearedCnt == 0 {
		t.Fatalf("合批提交结果异常：calls=%+v cleared=%d", applyCalls, clearedCnt)
	}
	if _, leaked := applyCalls[1]["grid"]; leaked {
		t.Fatalf("已回滚的 grid 不应泄露：%+v", applyCalls[1])
	}

	// 3. Reset 失败保留脏态，重试成功清空脏态。
	resetErr = errors.New("reset denied")
	if err := tt.Click(mZH.PreviewWebTweakReset()); err != nil {
		t.Fatalf("点击重置失败：%v", err)
	}
	tt.Frame()
	if len(resetCalls) != 1 || !store.IsDirty() {
		t.Fatalf("Reset 失败应保留脏态：calls=%d dirty=%v", len(resetCalls), store.IsDirty())
	}
	resetErr = nil
	if err := tt.Click(mZH.PreviewWebTweakReset()); err != nil {
		t.Fatalf("重试重置失败：%v", err)
	}
	tt.Frame()
	if len(resetCalls) != 2 || store.IsDirty() {
		t.Fatalf("Reset 成功应清空脏态：calls=%d dirty=%v", len(resetCalls), store.IsDirty())
	}

	// 4. Send 只读拦截、失败保脏、成功发送全部当前值。
	if err := tt.Click("宽松"); err != nil {
		t.Fatalf("选择宽松失败：%v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	readOnlySig.Set(true)
	tt.Frame()
	store.Send("snap-1", true)
	if len(sendCalls) != 0 {
		t.Fatalf("只读态严禁触发 Send：calls=%d", len(sendCalls))
	}
	readOnlySig.Set(false)
	tt.Frame()
	sendErr = errors.New("send failed")
	if err := tt.Click(mZH.PreviewWebTweakSend()); err != nil {
		t.Fatalf("点击发送修改失败：%v", err)
	}
	tt.Frame()
	if len(sendCalls) != 1 || !store.IsDirty() {
		t.Fatalf("Send 失败应保留脏态：calls=%d dirty=%v", len(sendCalls), store.IsDirty())
	}
	sendErr = nil
	if err := tt.Click(mZH.PreviewWebTweakSend()); err != nil {
		t.Fatalf("重试发送修改失败：%v", err)
	}
	tt.Frame()
	if len(sendCalls) != 2 || sendCalls[1]["mode"] != "relaxed" || sendCalls[1]["grid"] != false || store.IsDirty() {
		t.Fatalf("Send 成功结果异常：calls=%+v dirty=%v", sendCalls, store.IsDirty())
	}

	// 5. 卸载前未防抖落地失败经 Toast 上报。
	prevToasts := len(toasts)
	applyErr = errors.New("cleanup flush failed")
	if err := tt.Click("显示网格"); err != nil {
		t.Fatalf("卸载前切换开关失败：%v", err)
	}
	tt.Frame()
	mountedSig.Set(false)
	tt.Frame()
	if len(toasts) <= prevToasts || !strings.Contains(toasts[len(toasts)-1], "cleanup flush failed") {
		t.Fatalf("卸载清理失败应上报 Toast：toasts=%v", toasts)
	}
	assertReactiveClean(t, tt)
}

func TestTweakBarInitialSyncAndSnapshotSwitchZeroOwnedWrites(t *testing.T) {
	schema := sampleSchema()
	palSig := ui.NewSignal(testPalette(false))
	var store *Store

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		store = NewStore(Config{Ctx: ui.Current()})
		store.Sync(Snapshot{
			ID: "snap-dirty", Schema: schema,
			Values: map[string]any{"grid": true, "mode": "relaxed"}, Dirty: true,
		})
		BuildBar(store, BarSpec{KeyPrefix: "tb-init", SnapshotID: "snap-dirty", Schema: schema})
	}, 540, 560)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	assertReactiveClean(t, tt)
	if !store.IsDirty() || SchemaKey("snap-dirty", schema) == SchemaKey("snap-clean", schema) {
		t.Fatalf("初始脏态或 SchemaKey 异常：dirty=%v", store.IsDirty())
	}

	store.Sync(Snapshot{ID: "snap-clean", Schema: schema, Dirty: false})
	store.Sync(Snapshot{ID: "snap-clean", Schema: schema, Dirty: false})
	tt.Frame()
	if store.IsDirty() {
		t.Fatal("切换至干净快照后 IsDirty 应为 false")
	}
	palSig.Set(testPalette(true))
	tt.SetLocale("en")
	tt.Frame()
	assertReactiveClean(t, tt)
}

func TestPreviewSharedModelsAndGestureFilter(t *testing.T) {
	schema := sampleSchema()
	ps := PreviewSnapshot{
		ID:          "snap-shared",
		SessionID:   "sess-1",
		Title:       "Shared",
		Tweak:       schema,
		TweakValues: map[string]any{"grid": true},
		TweakDirty:  true,
	}
	ts := ps.TweakSnapshot()
	if ts.ID != "snap-shared" || ts.Schema != schema || ts.Values["grid"] != true || !ts.Dirty {
		t.Fatalf("TweakSnapshot 投影不符：%+v", ts)
	}

	det := ParseCardDetails(json.RawMessage(`{"snapshotId":"prv-1","title":"Demo","height":420,"check":true,"checkedOk":true,"published":false,"exceptions":["e1"]}`))
	if det.SnapshotID != "prv-1" || det.Title != "Demo" || det.Height != 420 || !det.Check || !det.CheckedOK || len(det.Exceptions) != 1 {
		t.Fatalf("ParseCardDetails 解析失败：%+v", det)
	}
	if empty := ParseCardDetails(json.RawMessage(`not-json`)); empty.SnapshotID != "" || empty.Published {
		t.Fatalf("非法 JSON 应返回空 CardDetails：%+v", empty)
	}

	if !IsRealGestureEvent(ui.InputEvent{Kind: ui.InputPointerDown}) ||
		!IsRealGestureEvent(ui.InputEvent{Kind: ui.InputKeyDown}) ||
		!IsRealGestureEvent(ui.InputEvent{Kind: ui.InputPointerUp}) {
		t.Fatal("按下与未取消抬起应识别为真实手势")
	}
	if IsRealGestureEvent(ui.InputEvent{Kind: ui.InputPointerUp, Canceled: true}) ||
		IsRealGestureEvent(ui.InputEvent{Kind: ui.InputKeyUp}) ||
		IsRealGestureEvent(ui.InputEvent{Kind: ui.InputText}) {
		t.Fatal("已取消抬起、按键抬起与纯文本事件不得识别为真实手势")
	}
}
