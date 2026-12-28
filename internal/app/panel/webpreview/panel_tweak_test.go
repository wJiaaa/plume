// panel_tweak_test.go 覆盖原生交互网页预览面板的快照切换、重载/返回/关闭、弹出副窗移交、
// 失焦/隐藏暂停恢复、140ms 拖宽防抖，以及单一 Tweak 事实源的全部控件防抖、失败回滚与清理上报。
package webpreview

import (
	"errors"
	"image"
	"image/color"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newTestPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func makePosterBitmap(t *testing.T, w, h int, c color.RGBA) *ui.Bitmap {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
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

func sampleTweakSchema() *TweakSchema {
	return &TweakSchema{
		Groups: []TweakGroup{{
			ID:    "style",
			Title: "外观参数",
			Controls: []TweakControl{
				{Key: "radius", Label: "圆角", Type: TweakSlider, Value: 8.0, Min: 0, Max: 24, Step: 1},
				{Key: "cols", Label: "列数", Type: TweakNumber, Value: 2.0, Min: 1, Max: 6, Step: 1},
				{Key: "grid", Label: "显示网格", Type: TweakToggle, Value: false},
				{Key: "mode", Label: "排版模式", Type: TweakSelect, Value: "compact", Options: []TweakOption{
					{Label: "紧凑", Value: "compact"},
					{Label: "宽松", Value: "relaxed"},
				}},
				{Key: "accent", Label: "主色", Type: TweakColor, Value: "#3366FF"},
				{Key: "caption", Label: "角标文案", Type: TweakText, Value: "Beta"},
			},
		}},
	}
}

func TestWebPreviewPanelSnapshotsActionsBlurAndDebounce(t *testing.T) {
	mZH := locales.In("zh-Hans")
	a := &state.App{CurrentID: "sess-pan"}
	shownSig := ui.NewSignal(true)
	widthSig := ui.NewSignal[float32](540)
	focused := true

	snaps := []Snapshot{
		{ID: "prv-one", SessionID: "sess-pan", Title: "Chart One", Published: true, InPanel: true},
		{ID: "prv-two", SessionID: "sess-pan", Title: "Chart Two", Published: true, InPanel: true},
	}
	activeID := "prv-one"
	var (
		vpMounted   bool
		mounts      []MountInfo
		reloadedIDs []string
		returnedIDs []string
		selectedIDs []string
	)
	posterBmp := makePosterBitmap(t, 120, 90, color.RGBA{R: 120, G: 160, B: 230, A: 255})

	h := &Host{
		ListSnapshots:    func(string) []Snapshot { return append([]Snapshot(nil), snaps...) },
		ActiveSnapshotID: func(string) string { return activeID },
		BuildViewport: func(snapID string) {
			vpMounted = true
			ui.OnCleanup(func() { vpMounted = false })
			ui.Text("PANEL_VP_" + snapID)
		},
		WebViewAvailable: func() bool { return true },
		HasLiveHandle:    func(string) bool { return true },
		Focused:          func() bool { return focused },
		Poster:           func(string) *ui.Bitmap { return posterBmp },
		SyncMount: func(info MountInfo) (bool, error) {
			mounts = append(mounts, info)
			return false, nil
		},
		SelectSnapshot: func(_, id string) error {
			selectedIDs = append(selectedIDs, id)
			activeID = id
			return nil
		},
		Reload: func(_, id string) error {
			reloadedIDs = append(reloadedIDs, id)
			return nil
		},
		ReturnToChat: func(_, id string) error {
			returnedIDs = append(returnedIDs, id)
			for i := range snaps {
				if snaps[i].ID == id {
					snaps[i].InPanel = false
				}
			}
			return nil
		},
	}

	ref := statewf.PanelTabRef{
		ID:    9,
		Kind:  PanelKind,
		Owner: statewf.PanelOwnerKey{WindowID: "popout:panel:9", SessionID: "sess-pan"},
	}
	palSig := ui.NewSignal(newTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildWebPreviewPane(a, h, ref, PaneOptions{Shown: shownSig, Width: widthSig})
	}, 540, 620)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if !vpMounted || !tt.HasText("PANEL_VP_prv-one") {
		t.Fatalf("首屏应挂载 prv-one 视口：mounted=%v texts=%v", vpMounted, tt.Texts())
	}
	if len(mounts) == 0 || !mounts[0].Popout || mounts[0].WindowID != "popout:panel:9" {
		t.Fatalf("副窗挂载参数未正确透传：mounts=%+v", mounts)
	}

	// 1. 切换快照 prv-one -> prv-two。
	if err := tt.Click("Chart One"); err != nil {
		t.Fatalf("打开快照选择菜单失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("Chart Two"); err != nil {
		t.Fatalf("切换至 Chart Two 失败：%v", err)
	}
	tt.Frame()
	if len(selectedIDs) != 1 || selectedIDs[0] != "prv-two" || !tt.HasText("PANEL_VP_prv-two") {
		t.Fatalf("切换快照未生效：selected=%v texts=%v", selectedIDs, tt.Texts())
	}

	// 2. 点击重载触发 host.Reload。
	if err := tt.Click(mZH.PreviewWebReload()); err != nil {
		t.Fatalf("点击重载失败：%v", err)
	}
	tt.Frame()
	if len(reloadedIDs) != 1 || reloadedIDs[0] != "prv-two" {
		t.Fatalf("重载未回调 host.Reload：got=%v", reloadedIDs)
	}

	// 3. 140ms 拖宽防抖：50ms 内不提前提交，170ms 后提交新宽度。
	beforeResize := len(mounts)
	widthSig.Set(680)
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if len(mounts) != beforeResize {
		t.Fatalf("防抖窗口内不应提前调用 SyncMount：before=%d after=%d", beforeResize, len(mounts))
	}
	tt.Advance(130 * time.Millisecond)
	tt.Frame()
	if len(mounts) != beforeResize+1 || mounts[len(mounts)-1].Width != 680 {
		t.Fatalf("防抖到期后应提交新宽度 680：mounts=%+v", mounts)
	}

	// 4. 失焦暂停与复焦恢复。
	focused = false
	tt.SetWindowActive(false)
	tt.Frame()
	if vpMounted || !tt.HasText(mZH.PreviewWebPausedBlur()) {
		t.Fatalf("失焦后应卸载视口并展示暂停提示：mounted=%v texts=%v", vpMounted, tt.Texts())
	}
	focused = true
	tt.SetWindowActive(true)
	tt.Frame()
	if !vpMounted {
		t.Fatal("复焦后应恢复挂载活视口")
	}

	// 5. 返回对话流卸载视口并进入空态。
	if err := tt.Click(mZH.PreviewWebReturnToChat()); err != nil {
		t.Fatalf("点击返回对话流失败：%v", err)
	}
	tt.Frame()
	if vpMounted || len(returnedIDs) != 1 || !tt.HasText(mZH.PreviewWebPanelDesc()) {
		t.Fatalf("返回对话流后应回到空态：mounted=%v returned=%v texts=%v", vpMounted, returnedIDs, tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestWebPreviewTweakSingleSourceRollbackAndErrors(t *testing.T) {
	mZH := locales.In("zh-Hans")
	a := &state.App{CurrentID: "sess-tw"}
	snap := Snapshot{
		ID:        "prv-tw",
		SessionID: "sess-tw",
		Title:     "Tweak Panel",
		Published: true,
		InPanel:   true,
		Tweak:     sampleTweakSchema(),
	}

	var (
		applyCalls []map[string]any
		resetCalls []map[string]any
		sendCalls  []map[string]any
		toasts     []string
		applyErr   error
		resetErr   error
		sendErr    error
	)
	h := &Host{
		ListSnapshots:    func(string) []Snapshot { return []Snapshot{snap} },
		ActiveSnapshotID: func(string) string { return snap.ID },
		BuildViewport:    func(id string) { ui.Text("TW_VP_" + id) },
		WebViewAvailable: func() bool { return true },
		HasLiveHandle:    func(string) bool { return true },
		ApplyTweaks: func(_, _ string, values map[string]any) error {
			applyCalls = append(applyCalls, maps.Clone(values))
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
		NotifyToast: func(_, title, _ string) {
			toasts = append(toasts, title)
		},
	}

	ref := statewf.PanelTabRef{
		ID:    12,
		Kind:  PanelKind,
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-tw"},
	}
	palSig := ui.NewSignal(newTestPalette(false))
	mountedSig := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Show(mountedSig.Get, func() {
			BuildWebPreviewPane(a, h, ref)
		})
	}, 580, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 展开旋钮栏。
	if err := tt.Click(mZH.PreviewWebTweakToggle()); err != nil {
		t.Fatalf("展开旋钮栏失败：%v", err)
	}
	tt.Frame()

	// 2. ApplyTweaks 失败必须显式回滚 UI 控件值与脏态，并弹出错误提示与 Toast（绝不吞错或留脏 UI）。
	applyErr = errors.New("webview bridge unavailable")
	if err := tt.Click("显示网格"); err != nil {
		t.Fatalf("点击显示网格开关失败：%v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if len(applyCalls) != 1 || applyCalls[0]["grid"] != true {
		t.Fatalf("防抖到期后应调用 ApplyTweaks(grid=true)：got=%+v", applyCalls)
	}
	if !tt.HasText("webview bridge unavailable") || len(toasts) == 0 {
		t.Fatalf("ApplyTweaks 失败应展示错误条并推送 Toast：texts=%v toasts=%v", tt.Texts(), toasts)
	}
	// 失败回滚后，再次把 applyErr 置空并只点另一个控件，此前失败的 grid 应已回滚为 false。
	applyErr = nil
	if err := tt.Click("宽松"); err != nil {
		t.Fatalf("点击宽松芯片失败：%v", err)
	}
	if err := tt.Click("列数 +"); err != nil {
		t.Fatalf("点击列数加号失败：%v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if len(applyCalls) != 2 || applyCalls[1]["mode"] != "relaxed" || applyCalls[1]["cols"] != 3.0 {
		t.Fatalf("合批提交应包含 mode=relaxed 与 cols=3：got=%+v", applyCalls)
	}
	if _, leaked := applyCalls[1]["grid"]; leaked {
		t.Fatalf("已回滚的 grid 不应泄露进下一批 ApplyTweaks：%+v", applyCalls[1])
	}

	// 3. ResetTweaks 失败保留已提交状态并报错；恢复后点击重置恢复默认值并清空脏态。
	resetErr = errors.New("reset denied")
	if err := tt.Click(mZH.PreviewWebTweakReset()); err != nil {
		t.Fatalf("点击重置失败：%v", err)
	}
	tt.Frame()
	if len(resetCalls) != 1 || !tt.HasText("reset denied") {
		t.Fatalf("ResetTweaks 失败应报错：calls=%d texts=%v", len(resetCalls), tt.Texts())
	}
	resetErr = nil
	if err := tt.Click(mZH.PreviewWebTweakReset()); err != nil {
		t.Fatalf("重试重置失败：%v", err)
	}
	tt.Frame()
	if len(resetCalls) != 2 || tt.HasText("reset denied") {
		t.Fatalf("重置成功后应清错：calls=%d texts=%v", len(resetCalls), tt.Texts())
	}

	// 4. 修改参数且在防抖落地后点「发送修改」：首次失败保留已提交值与脏态，重试成功发送并清零脏态。
	if err := tt.Click("宽松"); err != nil {
		t.Fatalf("再次选择宽松失败：%v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	sendErr = errors.New("session is read-only")
	if err := tt.Click(mZH.PreviewWebTweakSend()); err != nil {
		t.Fatalf("点击发送修改失败：%v", err)
	}
	tt.Frame()
	if len(sendCalls) != 1 || !tt.HasText("session is read-only") {
		t.Fatalf("SendTweaks 失败应报错：calls=%d texts=%v", len(sendCalls), tt.Texts())
	}
	sendErr = nil
	if err := tt.Click(mZH.PreviewWebTweakSend()); err != nil {
		t.Fatalf("重试发送修改失败：%v", err)
	}
	tt.Frame()
	if len(sendCalls) != 2 || sendCalls[1]["mode"] != "relaxed" || sendCalls[1]["grid"] != false {
		t.Fatalf("发送修改应携带单一事实源全部当前值（含回滚后的 grid=false）：%+v", sendCalls)
	}
	if tt.HasText("session is read-only") {
		t.Fatalf("发送成功后应清错：texts=%v", tt.Texts())
	}

	// 5. 卸载前未防抖提交若报错必须上报 Toast 而不是静默吞错。
	prevToasts := len(toasts)
	applyErr = errors.New("cleanup flush failed")
	if err := tt.Click("显示网格"); err != nil {
		t.Fatalf("卸载前切换显示网格失败：%v", err)
	}
	tt.Frame()
	mountedSig.Set(false)
	tt.Frame()
	if len(toasts) <= prevToasts || !strings.Contains(toasts[len(toasts)-1], "cleanup flush failed") {
		t.Fatalf("卸载前 flush 失败不得吞错，应触发 Toast：toasts=%v", toasts)
	}

	// 6. 主题与语言热切零重建。
	palSig.Set(newTestPalette(true))
	tt.SetLocale("en")
	tt.Frame()
	assertCleanReactive(t, tt)
}
