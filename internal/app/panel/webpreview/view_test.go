// view_test.go 覆盖网页内容侧栏的核心交互：空态、出现即打开、打不开时可重试、放回对话后不抢回、
// 切走窗口照常保留、隐藏时让出视口以及网页不可用时的说明。
package webpreview

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const paneSnapID = "snap-panel"

// paneBench 是一个侧栏标签的测试台：动作稍后才有结果，由测试决定何时回报。
type paneBench struct {
	tt          *ui.Tester
	host        *Host
	snaps       []Snapshot
	shown       *ui.Signal[bool]
	notify      func()
	live        bool
	unavailable bool
	mounted     bool
	mounts      int
	windows     []MountInfo
	calls       []string
	openErr     error
	pending     []func()
}

func newPaneBench(t *testing.T, windowID string, setup func(b *paneBench)) *paneBench {
	t.Helper()
	b := &paneBench{shown: ui.NewSignal(true), snaps: []Snapshot{{ID: paneSnapID, SessionID: "sess-pan", Title: "Dashboard", Height: 420, Published: true}}}
	act := func(name string) PageAction {
		return func(_, snapshotID string, done func(error)) {
			b.calls = append(b.calls, name+":"+snapshotID)
			b.pending = append(b.pending, func() {
				if b.openErr == nil {
					b.live = true
					for i := range b.snaps {
						b.snaps[i].InPanel = b.snaps[i].ID == snapshotID
					}
				}
				done(b.openErr)
			})
		}
	}
	b.host = &Host{
		Deps: Deps{
			ListSnapshots: func(string) []Snapshot { return b.snaps },
			WatchLocal: func(_ *ui.Context, fn func()) func() {
				b.notify = fn
				return func() { b.notify = nil }
			},
			BuildViewport: func(id string) {
				b.mounts++
				b.mounted = true
				ui.OnCleanup(func() { b.mounted = false })
				ui.Text("PANEL_VP_" + id)
			},
			WebViewAvailable: func() bool { return !b.unavailable },
			HasLiveHandle:    func(string) bool { return b.live },
			SyncMount:        func(info MountInfo) { b.windows = append(b.windows, info) },
			Activate:         act("open"),
			Reload:           act("reload"),
		},
	}
	if setup != nil {
		setup(b)
	}
	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true
	palSig := ui.NewSignal(pal)
	ref := statewf.PanelTabRef{ID: 7, Kind: PanelKind, Owner: statewf.PanelOwnerKey{WindowID: windowID, SessionID: "sess-pan"}}
	b.tt = ui.NewTester(func() {
		theme.Bind(palSig)
		BuildWebPreviewPane(&state.App{}, b.host, ref, PaneOptions{Shown: b.shown})
	}, 540, 620)
	t.Cleanup(b.tt.Close)
	b.tt.SetLocale("zh-Hans")
	b.settle()
	return b
}

func (b *paneBench) settle() {
	for range 4 {
		b.tt.Frame()
		todo := b.pending
		b.pending = nil
		for _, fn := range todo {
			fn()
		}
	}
	b.tt.Frame()
}

func (b *paneBench) assertClean(t *testing.T) {
	t.Helper()
	if u, w, e := b.tt.Untracked(), b.tt.OwnedWrites(), b.tt.StaticEffects(); len(u)+len(w)+len(e) > 0 {
		t.Fatalf("响应式问题：未追踪读取=%v 构建期写入=%v 静态副作用=%v", u, w, e)
	}
}

func TestPaneOpensPageOnItsOwnInTheRightWindow(t *testing.T) {
	b := newPaneBench(t, "popout:panel:7", nil)
	if len(b.windows) != 1 || b.windows[0].TabID != 7 || !b.windows[0].Popout || b.windows[0].WindowID != "popout:panel:7" {
		t.Fatalf("打开前应告诉宿主标签在哪个窗口：%+v", b.windows)
	}
	if !b.mounted || len(b.calls) != 1 || b.calls[0] != "open:"+paneSnapID {
		t.Fatalf("侧栏里的网页应自己打开一次：mounted=%v calls=%v", b.mounted, b.calls)
	}
	if b.tt.HasText("Dashboard") {
		t.Fatalf("标签页上已有标题，内容里不再重复：%v", b.tt.Texts())
	}
	b.assertClean(t)
}

func TestPaneRetryReturnAndEmptyState(t *testing.T) {
	zh := locales.In("zh-Hans")
	b := newPaneBench(t, state.MainWindowID, func(b *paneBench) { b.openErr = errors.New("backend unavailable") })
	if !b.tt.HasText(zh.PreviewWebUnavailable()) || b.tt.HasText("backend unavailable") {
		t.Fatalf("打不开时应说人话且不露内部原因：%v", b.tt.Texts())
	}
	b.notify()
	b.settle()
	if len(b.calls) != 1 {
		t.Fatalf("打不开后不得自己反复重试：%v", b.calls)
	}
	b.openErr = nil
	if err := b.tt.Click(zh.CommonRetry()); err != nil {
		t.Fatal(err)
	}
	b.settle()
	if len(b.calls) != 2 || b.tt.HasText(zh.PreviewWebUnavailable()) || !b.mounted {
		t.Fatalf("重试后应打开且说明消失：calls=%v texts=%v", b.calls, b.tt.Texts())
	}

	// 会话里的网页都没了，标签留空态。
	b.snaps, b.live = nil, false
	b.notify()
	b.settle()
	if b.mounted || !b.tt.HasText(zh.PreviewWebPanelDesc()) {
		t.Fatalf("没有内容时应显示空态：mounted=%v texts=%v", b.mounted, b.tt.Texts())
	}
	b.assertClean(t)
}

func TestPaneKeepsPageOnBlurAndYieldsWhenHidden(t *testing.T) {
	b := newPaneBench(t, state.MainWindowID, nil)
	b.tt.SetWindowActive(false)
	b.settle()
	b.tt.SetWindowActive(true)
	b.settle()
	if !b.mounted || b.mounts != 1 {
		t.Fatalf("切走窗口不得卸载网页：mounted=%v mounts=%d", b.mounted, b.mounts)
	}
	b.shown.Set(false)
	b.settle()
	if b.mounted {
		t.Fatal("侧栏看不见时应让出网页视口")
	}
	b.shown.Set(true)
	b.settle()
	if !b.mounted || len(b.calls) != 1 {
		t.Fatalf("重新看见时应直接恢复，不重新打开：mounted=%v calls=%v", b.mounted, b.calls)
	}
	b.assertClean(t)
}

func TestPaneExplainsWhenPagesCannotRun(t *testing.T) {
	b := newPaneBench(t, state.MainWindowID, func(b *paneBench) { b.unavailable = true })
	if b.mounted || len(b.calls) != 0 || !b.tt.HasText(locales.In("zh-Hans").PreviewWebUnavailable()) {
		t.Fatalf("网页不可用时应有一行说明：mounted=%v calls=%v texts=%v", b.mounted, b.calls, b.tt.Texts())
	}
	b.assertClean(t)
}

func TestPaneExplicitOpenSnapshotRetriesSameFailedID(t *testing.T) {
	zh := locales.In("zh-Hans")
	b := newPaneBench(t, state.MainWindowID, func(b *paneBench) { b.openErr = errors.New("load failed") })
	if len(b.calls) != 1 || !b.tt.HasText(zh.PreviewWebUnavailable()) {
		t.Fatalf("首次打开失败应展示错误并停在 1 次尝试：calls=%v texts=%v", b.calls, b.tt.Texts())
	}
	b.notify()
	b.settle()
	if len(b.calls) != 1 {
		t.Fatalf("普通刷新不得自动重试失败快照：calls=%v", b.calls)
	}
	b.openErr = nil
	ref := statewf.PanelTabRef{ID: 7, Kind: PanelKind, Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-pan"}}
	if prev := OpenSnapshot(b.host, ref, paneSnapID, "Dashboard"); prev != "" {
		t.Fatalf("同快照显式激活应返回空 previous，got=%q", prev)
	}
	b.notify()
	b.settle()
	if len(b.calls) != 2 || !b.mounted || b.tt.HasText(zh.PreviewWebUnavailable()) {
		t.Fatalf("显式 OpenSnapshot 同 ID 必须重置 tried 并成功拉起：calls=%v mounted=%v texts=%v", b.calls, b.mounted, b.tt.Texts())
	}
	b.assertClean(t)
}
