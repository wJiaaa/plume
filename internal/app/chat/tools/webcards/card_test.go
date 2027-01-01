// card_test.go 覆盖对话中网页内容 BuildCard 的前端行为：生成时只占一行、检查过程不留痕迹、出现即可用、
// 没有外壳与标题栏、宽高跟随内容、自动打开绝不授予用户手势、移到侧栏释放视口并可放回、切走窗口不销毁、
// 被让位后静态画面兜底、140ms 拖宽防抖、失败可重试以及双主题双语零重建。
package webcards

import (
	"encoding/json"
	"errors"
	"image"
	"strconv"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const testSnapID = "snap-card"

func testPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func assertClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u, w, e := tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects(); len(u)+len(w)+len(e) > 0 {
		t.Fatalf("响应式问题：未追踪读取=%v 构建期写入=%v 静态副作用=%v", u, w, e)
	}
}

func cardDetails(t *testing.T, det CardDetails) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(det)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// cardBench 是一张已展示网页卡的测试台：动作像真实宿主那样稍后才有结果，由测试决定何时回报。
type cardBench struct {
	tt       *ui.Tester
	pal      *ui.Signal[theme.Palette]
	snap     Snapshot
	width    *ui.Signal[float32]
	shown    *ui.Signal[bool]
	notify   func()
	live     bool // 宿主是否仍保留这个网页
	hovered  bool
	mounted  bool
	mounts   int
	gestures []string
	calls    []string
	windows  []MountInfo
	fail     map[string]error
	pending  []func()
}

func (b *cardBench) action(name string, onDone func()) PageAction {
	return func(sessionID, snapshotID string, done func(error)) {
		b.calls = append(b.calls, name)
		if sessionID != "sess-c" || snapshotID != testSnapID {
			b.calls = append(b.calls, "参数不对:"+sessionID+"/"+snapshotID)
		}
		b.pending = append(b.pending, func() {
			err := b.fail[name]
			if err == nil && onDone != nil {
				onDone()
			}
			done(err)
		})
	}
}

func newCardBench(t *testing.T, height int, poster *ui.Bitmap) *cardBench {
	t.Helper()
	b := &cardBench{
		width: ui.NewSignal[float32](560), shown: ui.NewSignal(true), pal: ui.NewSignal(testPalette(false)), fail: map[string]error{},
		snap: Snapshot{ID: testSnapID, SessionID: "sess-c", Title: "Card Title", Height: height, Published: true},
	}
	spec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-c", CallID: "call-bench", WindowID: "win-1", Done: true,
			Details: cardDetails(t, CardDetails{SnapshotID: testSnapID, Title: b.snap.Title, Published: true, Height: height}),
		},
		WidthReader: b.width, Shown: b.shown,
	}
	host := Host{
		GetSnapshot: func(string, string) (Snapshot, bool) { return b.snap, true },
		WatchLocal: func(_ *ui.Context, fn func()) func() {
			b.notify = fn
			return func() { b.notify = nil }
		},
		BuildViewport: func(string) {
			b.mounts++
			b.mounted = true
			ui.OnCleanup(func() { b.mounted = false })
			ui.Column().Key("live-page").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#1EB46E"))).Children(func() {
				ui.Text("LIVE_PAGE")
			})
		},
		IsLive:       func(string) bool { return b.live },
		IsHovered:    func(string) bool { return b.hovered },
		MarkGesture:  func(id string) { b.gestures = append(b.gestures, id) },
		SyncMount:    func(info MountInfo) { b.windows = append(b.windows, info) },
		Activate:     b.action("activate", func() { b.live = true }),
		MoveToPanel:  b.action("move", func() { b.live, b.snap.InPanel = false, true }),
		ReturnToChat: b.action("return", func() { b.snap.InPanel = false }),
		Reload:       b.action("reload", nil),
		CopyPicture:  b.action("copy", nil),
	}
	if poster != nil {
		host.Poster = func(string) *ui.Bitmap { return poster }
	}
	b.tt = ui.NewTester(func() {
		theme.Bind(b.pal)
		ui.Column().Key("chat-col").Style(s.Width(func() s.Length { return s.Px(b.width.Get()) })).Children(func() { BuildCard(spec, host) })
	}, 900, 700)
	t.Cleanup(b.tt.Close)
	b.tt.SetLocale("zh-Hans")
	b.settle()
	return b
}

func (b *cardBench) settle() {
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

func (b *cardBench) changed() {
	b.notify()
	b.settle()
}

func (b *cardBench) count(name string) int {
	n := 0
	for _, c := range b.calls {
		if c == name {
			n++
		}
	}
	return n
}

func (b *cardBench) click(t *testing.T, label string) {
	t.Helper()
	if err := b.tt.Click(label); err != nil {
		t.Fatalf("点击 %q 失败：%v；画面=%v", label, err, b.tt.Texts())
	}
	b.settle()
}

func TestCardTellsHeightWhilePageIsStillBeingMade(t *testing.T) {
	var got []string
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(testPalette(false)))
		BuildCard(CardSpec{ToolCardReq: stateplugins.ToolCardReq{
			SessionID: "s", CallID: "c", Pending: true, VisibleHeight: func() float32 { return 700 },
		}}, Host{SetFitHeight: func(id string, h int) { got = append(got, id+"/"+strconv.Itoa(h)) }})
	}, 600, 200)
	defer tt.Close()
	tt.Frame()
	tt.Frame()
	if len(got) != 1 || got[0] != "/644" {
		t.Fatalf("应在生成期间告知一次，且还没有网页标识：%v", got)
	}
}

func TestCardStreamingShowsOneLineOnly(t *testing.T) {
	touched := 0
	spec := CardSpec{ToolCardReq: stateplugins.ToolCardReq{
		SessionID: "sess-stream", PaneID: "main", CallID: "call-stream", Pending: true,
		Partial: `{"title":"Live Plot","html":"<h2>Draft Chart</h2>`,
	}}
	host := Host{
		BuildViewport: func(string) { touched++ },
		GetSnapshot:   func(string, string) (Snapshot, bool) { touched++; return Snapshot{}, false },
		Activate:      func(string, string, func(error)) { touched++ },
	}
	pal := ui.NewSignal(testPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(pal)
		BuildCard(spec, host)
	}, 600, 400)
	t.Cleanup(tt.Close)
	for _, lang := range []string{"zh-Hans", "en"} {
		tt.SetLocale(lang)
		tt.Frame()
		if got, want := strings.Join(tt.Texts(), "|"), locales.In(lang).RichUiStreaming(); got != want {
			t.Fatalf("%s：生成中只应显示一行 %q，不露标题和源码，实际=%q", lang, want, got)
		}
	}
	if touched != 0 {
		t.Fatalf("生成中不得挂载网页或调用宿主，实际 %d 次", touched)
	}
	assertClean(t, tt)
}

func TestCardHidesChecksAndUnpublishedPages(t *testing.T) {
	touched := 0
	host := Host{BuildViewport: func(string) { touched++ }, Activate: func(string, string, func(error)) { touched++ }}
	pal := ui.NewSignal(testPalette(false))
	reqs := []stateplugins.ToolCardReq{
		{CallID: "check-ok", Done: true, Details: cardDetails(t, CardDetails{SnapshotID: "snap-1", Title: "Checked", Check: true, CheckedOK: true})},
		{CallID: "check-bad", Done: true, IsError: true, Details: cardDetails(t, CardDetails{
			SnapshotID: "snap-2", Title: "Broken", Check: true, Exceptions: []string{"ReferenceError: x"}, ConsoleErrors: []string{"boom"},
		})},
		{CallID: "blocked", Done: true, IsError: true, Details: cardDetails(t, CardDetails{Title: "Blocked"})},
		{CallID: "damaged", Done: true, Details: json.RawMessage(`[1,2`)},
	}
	tt := ui.NewTester(func() {
		theme.Bind(pal)
		for _, req := range reqs {
			BuildCard(CardSpec{ToolCardReq: req}, host)
		}
	}, 620, 520)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	if texts := tt.Texts(); len(texts) != 0 || touched != 0 {
		t.Fatalf("检查结果和失败原因只给模型看，对话里不应出现任何内容：texts=%v touched=%d", texts, touched)
	}
	assertClean(t, tt)
}

func TestCardIsUsableOnArrivalWithoutShellOrGesture(t *testing.T) {
	b := newCardBench(t, 300, nil)
	if !b.mounted || b.count("activate") != 1 {
		t.Fatalf("网页出现后应直接可用且只打开一次：mounted=%v calls=%v", b.mounted, b.calls)
	}
	if len(b.windows) != 1 || b.windows[0].WindowID != "win-1" {
		t.Fatalf("打开前应告诉宿主卡片在哪个窗口：%+v", b.windows)
	}
	if b.tt.HasText("Card Title") {
		t.Fatalf("对话中不应再有标题栏：%v", b.tt.Texts())
	}
	// 自动打开不是用户操作，绝不可授予手势，否则网页加载即可自动发消息。
	if len(b.gestures) != 0 {
		t.Fatalf("自动打开不得授予用户手势，实际=%v", b.gestures)
	}
	b.click(t, "LIVE_PAGE")
	if len(b.gestures) == 0 || b.gestures[0] != testSnapID {
		t.Fatalf("网页内的真实点击应上报手势，实际=%v", b.gestures)
	}
	assertClean(t, b.tt)
}

func TestCardFillsColumnAndFollowsContentHeight(t *testing.T) {
	b := newCardBench(t, 300, nil)
	isPage := func(x, y int) bool {
		px := b.tt.Image().RGBAAt(x, y)
		return px.G > 150 && px.R < 60 && px.B < 140
	}
	pageRows := func() int {
		n, img := 0, b.tt.Image()
		for y := range 700 {
			if px := img.RGBAAt(400, y); px.G > 150 && px.R < 60 && px.B < 140 {
				n++
			}
		}
		return n
	}
	if !isPage(1, 200) || !isPage(558, 200) {
		t.Fatalf("网页应与正文同宽，左右都不留边框：left=%v right=%v", b.tt.Image().RGBAAt(1, 200), b.tt.Image().RGBAAt(558, 200))
	}
	if got := pageRows(); got != 300 {
		t.Fatalf("网页高度应等于内容高度 300，实际 %d", got)
	}
	b.snap.Height = 420
	b.changed()
	if got := pageRows(); got != 420 || b.mounts != 1 {
		t.Fatalf("内容变高后应跟随到 420 且不重建网页，实际 %d，挂载 %d 次", got, b.mounts)
	}
	assertClean(t, b.tt)
}

func TestCardMovesToPanelAndComesBackUsable(t *testing.T) {
	zh := locales.In("zh-Hans")
	b := newCardBench(t, 300, nil)
	b.click(t, zh.RichUiOpenInPanel())
	if b.mounted || !b.tt.HasText(zh.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("移到侧栏后应释放对话中的网页并留一行说明：mounted=%v texts=%v", b.mounted, b.tt.Texts())
	}
	b.changed()
	if n := b.count("activate"); n != 1 {
		t.Fatalf("网页在侧栏时对话不得抢回来，实际打开 %d 次", n)
	}
	b.click(t, zh.PreviewWebReturnToChat())
	if !b.mounted || b.tt.HasText(zh.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("放回后应直接可用，不需要再点一次：mounted=%v texts=%v", b.mounted, b.tt.Texts())
	}

	// 用户直接关掉侧栏标签时，对话里的网页同样要自己回来。
	b.live, b.snap.InPanel = false, true
	b.changed()
	if b.mounted {
		t.Fatal("网页去了侧栏，对话里不应还留着一份")
	}
	b.snap.InPanel = false
	b.changed()
	if !b.mounted {
		t.Fatalf("侧栏标签关掉后对话应接着可用：%v", b.tt.Texts())
	}
	assertClean(t, b.tt)
}

func TestCardKeepsPageWhenWindowLosesFocusAndYieldsNothingWhenHidden(t *testing.T) {
	b := newCardBench(t, 300, nil)
	b.tt.SetWindowActive(false)
	b.settle()
	b.tt.SetWindowActive(true)
	b.settle()
	b.shown.Set(false)
	b.settle()
	b.shown.Set(true)
	b.settle()
	if !b.mounted || b.mounts != 1 || b.count("activate") != 1 {
		t.Fatalf("切走再回来不得重建或重复打开网页：mounted=%v mounts=%d calls=%v", b.mounted, b.mounts, b.calls)
	}
	assertClean(t, b.tt)
}

func TestCardShowsStillPictureAfterGivingWay(t *testing.T) {
	zh := locales.In("zh-Hans")
	img := image.NewRGBA(image.Rect(0, 0, 560, 300))
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:], []uint8{30, 90, 200, 255})
	}
	b := newCardBench(t, 300, ui.NewBitmap(img))
	b.live = false
	b.changed()
	if b.mounted {
		t.Fatal("宿主收回网页后卡片应退回静态画面")
	}
	rect, ok := b.tt.Find(zh.PreviewWebClickToActivate())
	if !ok {
		t.Fatalf("静态画面应可点击继续用：%v", b.tt.Texts())
	}
	if px := b.tt.Image().RGBAAt(int(rect.X+rect.W/2), int(rect.Y+rect.H/2)); px.B < 150 || px.R > 60 {
		t.Fatalf("静态画面上不应有任何遮挡，中心像素=%+v", px)
	}
	if n := b.count("activate"); n != 1 {
		t.Fatalf("被让位后不得自动抢回，实际打开 %d 次", n)
	}
	b.click(t, zh.PreviewWebClickToActivate())
	if !b.mounted || len(b.gestures) != 0 {
		t.Fatalf("点击静态画面应恢复网页且不授予手势：mounted=%v gestures=%v", b.mounted, b.gestures)
	}
	assertClean(t, b.tt)
}

func TestCardWidthDebounceFailuresAndThemes(t *testing.T) {
	zh := locales.In("zh-Hans")
	b := newCardBench(t, 300, nil)
	right := func() int {
		last, img := -1, b.tt.Image()
		for x := range 900 {
			if px := img.RGBAAt(x, 200); px.G > 150 && px.R < 60 && px.B < 140 {
				last = x
			}
		}
		return last + 1
	}
	b.width.Set(640)
	b.tt.Advance(50 * time.Millisecond)
	b.tt.Frame()
	if got := right(); got != 560 {
		t.Fatalf("拖宽过程中网页应停在旧宽度 560，实际 %d", got)
	}
	b.tt.Advance(120 * time.Millisecond)
	b.tt.Frame()
	if got := right(); got != 640 || b.mounts != 1 {
		t.Fatalf("停手后应一次贴合到 640 且不重建，实际 %d，挂载 %d 次", got, b.mounts)
	}

	b.fail["copy"] = errors.New("clipboard image writer unavailable")
	b.click(t, zh.ChatAttachmentMenuCopyImage())
	if !b.tt.HasText(zh.PreviewWebCopyFailed()) || b.tt.HasText("clipboard image writer unavailable") || b.tt.HasText(zh.CommonCopied()) {
		t.Fatalf("复制失败应说人话、不露内部原因，也不能说已复制：%v", b.tt.Texts())
	}
	b.click(t, zh.CommonRetry())
	if b.tt.HasText(zh.PreviewWebCopyFailed()) {
		t.Fatalf("重试后应清除错误：%v", b.tt.Texts())
	}

	mounts, before := b.mounts, b.tt.Image().RGBAAt(4, 690)
	b.pal.Set(testPalette(true))
	b.tt.SetDark(true)
	b.tt.SetLocale("en")
	b.settle()
	if before == b.tt.Image().RGBAAt(4, 690) || !b.tt.HasText("LIVE_PAGE") || b.mounts != mounts {
		t.Fatalf("切换主题和语言应生效且不重建网页：mounts=%d→%d", mounts, b.mounts)
	}
	assertClean(t, b.tt)
}

func TestCardOpenFailureCanRetry(t *testing.T) {
	zh := locales.In("zh-Hans")
	b := newCardBench(t, 300, nil)
	b.live = false
	b.fail["activate"] = errors.New("driver gone")
	b.snap.InPanel = true
	b.changed()
	b.snap.InPanel = false
	b.changed()
	if b.mounted || !b.tt.HasText(zh.PreviewWebUnavailable()) {
		t.Fatalf("打不开时应有一行说明：mounted=%v texts=%v", b.mounted, b.tt.Texts())
	}
	delete(b.fail, "activate")
	b.click(t, zh.CommonRetry())
	if !b.mounted || b.tt.HasText(zh.PreviewWebUnavailable()) {
		t.Fatalf("重试成功后应可用且不留说明：mounted=%v texts=%v", b.mounted, b.tt.Texts())
	}
	assertClean(t, b.tt)
}

// 外层只给固定宽度时没有可跟随的来源，不能留下空转的监听。
func TestCardWithFixedWidthHasNoIdleWatcher(t *testing.T) {
	spec := CardSpec{ToolCardReq: stateplugins.ToolCardReq{
		PaneID: "main", SessionID: "sess-c", CallID: "call-fixed", Width: 520, Done: true,
		Details: cardDetails(t, CardDetails{SnapshotID: testSnapID, Title: "Fixed", Published: true, Height: 320}),
	}}
	pal := ui.NewSignal(testPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(pal)
		BuildCard(spec, Host{})
	}, 600, 480)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	assertClean(t, tt)
}

func TestCardTellsPageHowMuchFitsAndWhereItIs(t *testing.T) {
	visible, fits, order := ui.NewSignal[float32](640), []int(nil), []string(nil)
	var where func() ui.Rect
	untracked := false
	host := Host{
		GetSnapshot: func(string, string) (Snapshot, bool) {
			return Snapshot{ID: testSnapID, Height: 300, Published: true}, true
		},
		BuildViewport: func(string) {},
		SetFitHeight:  func(_ string, h int) { fits, order = append(fits, h), append(order, "fit") },
		Activate:      func(_, _ string, done func(error)) { order = append(order, "open"); done(nil) },
	}
	mounted := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(testPalette(false)))
		ui.Column().Style(s.Width(560), s.Padding(40, 0, 0, 0)).Children(func() {
			ui.Show(mounted.Get, func() {
				BuildCard(CardSpec{ToolCardReq: stateplugins.ToolCardReq{
					SessionID: "s", CallID: "c", Done: true, VisibleHeight: visible.Get,
					Details: cardDetails(t, CardDetails{SnapshotID: testSnapID, Published: true, Height: 300}),
					TrackBlock: func(rect func() ui.Rect) func() {
						where = rect
						return func() { untracked = true }
					},
				}}, host)
			})
		})
	}, 600, 700)
	defer tt.Close()
	for range 3 {
		tt.Frame()
	}
	if strings.Join(order[:2], ",") != "fit,open" || fits[0] != 640-fitMargin {
		t.Fatalf("应在打开网页之前告诉它一屏能放多高：%v %v", order, fits)
	}
	if r := where(); r.Y < 30 || r.H < 300 || r.W < 500 {
		t.Fatalf("应登记卡片实际占的位置：%+v", r)
	}

	// 拖窗口时停手后才收放一次；窗口很矮也不会无限压缩。
	for _, h := range []float32{600, 500, 200} {
		visible.Set(h)
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	if len(fits) != 1 {
		t.Fatalf("拖动途中不应反复收放：%v", fits)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if len(fits) != 2 || fits[1] != minFitHeight {
		t.Fatalf("停手后应按最终高度收放一次：%v", fits)
	}
	assertClean(t, tt)
	mounted.Set(false)
	tt.Frame()
	if !untracked {
		t.Fatal("卡片卸下后应注销位置")
	}
}

func TestCardKeepsPlaceholderWhileExecutingBeforeDone(t *testing.T) {
	spec := CardSpec{ToolCardReq: stateplugins.ToolCardReq{
		SessionID: "sess-exec", PaneID: "main", CallID: "call-exec", Pending: false, Done: false,
	}}
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(testPalette(true)))
		BuildCard(spec, Host{})
	}, 600, 200)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if got, want := strings.Join(tt.Texts(), "|"), locales.In("zh-Hans").RichUiStreaming(); got != want {
		t.Fatalf("执行检查期间（Pending=false, Done=false）应继续维持占位而不闪空：got=%q want=%q", got, want)
	}
	assertClean(t, tt)
}

func TestCardArrivingSmoothlyExpandsFromPlaceholderToLivePage(t *testing.T) {
	posterImg := image.NewRGBA(image.Rect(0, 0, 560, 360))
	for i := 0; i < len(posterImg.Pix); i += 4 {
		copy(posterImg.Pix[i:], []uint8{32, 110, 210, 255})
	}
	posterBmp := ui.NewBitmap(posterImg)
	wantSettledH := overlay.InlineFrameBar + 360

	t.Run("with_poster_expands_from_placeholder_then_hands_off_to_live", func(t *testing.T) {
		pal := theme.Compute(true, theme.AccentBlue, 0.5)
		live := false
		mounted := false
		var finishActivate func()
		var wrapEl ui.Element
		host := Host{
			GetSnapshot: func(string, string) (Snapshot, bool) {
				return Snapshot{ID: testSnapID, Height: 360, Published: true}, true
			},
			Poster: func(string) *ui.Bitmap { return posterBmp },
			IsLive: func(string) bool { return live },
			BuildViewport: func(string) {
				mounted = true
				ui.Column().Key("live-reveal").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.Text("LIVE_READY")
				})
			},
			Activate: func(_, _ string, done func(error)) {
				finishActivate = func() {
					live = true
					done(nil)
				}
			},
		}
		doneSig := ui.NewSignal(false)
		specDone := CardSpec{ToolCardReq: stateplugins.ToolCardReq{
			SessionID: "sess-arr", PaneID: "main", CallID: "call-arr", Done: true, Arriving: true,
			Details: cardDetails(t, CardDetails{SnapshotID: testSnapID, Published: true, Height: 360}),
		}}
		specWaiting := CardSpec{ToolCardReq: stateplugins.ToolCardReq{
			SessionID: "sess-arr", PaneID: "main", CallID: "call-arr", Pending: false, Done: false,
		}}
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			wrapEl = ui.Column().Style(s.Width(560)).Children(func() {
				ui.DynamicOn(doneSig.Get, func(done bool) {
					if !done {
						BuildCard(specWaiting, host)
						return
					}
					BuildCard(specDone, host)
				})
			})
		}, 640, 520)
		t.Cleanup(tt.Close)

		// 生成/检查阶段保持精确 32px 占位高度。
		hWait := wrapEl.Bounds().H
		if hWait != nativeui.StreamingPlaceholderHeight {
			t.Fatalf("到达前应保持精确 32px 占位高度，实际=%.1f", hWait)
		}

		// Done 翻转后的第 1 帧（+16ms）沿 EaseOpen 从 32px 平滑起步，不突跳顶栏也不抢挂原生 WebView。
		doneSig.Set(true)
		tt.Frame()
		h1 := wrapEl.Bounds().H
		if h1 <= hWait+10 || h1 >= 95 {
			t.Fatalf("到达后第 1 帧（+16ms）应从 32px 平滑起步，实际=%.1f", h1)
		}
		if mounted {
			t.Fatal("展开过渡中途不应抢先切入原生 WebView")
		}

		// 后台预热在展开中途完成，海报继续丝滑长高至中间高度，且不触发重建或抢挂。
		if finishActivate != nil {
			finishActivate()
		}
		tt.Advance(110 * time.Millisecond)
		hMid := wrapEl.Bounds().H
		if hMid <= h1+25 || hMid >= wantSettledH-10 {
			t.Fatalf("展开中段高度应位于 (%.1f, %.1f) 之间，实际=%.1f", h1+25, wantSettledH-10, hMid)
		}
		if mounted {
			t.Fatal("展开未完成前不应中断过渡提前挂载原生 WebView")
		}

		// 展开结束后自动无缝切入已预热好的活 WebView，总高精确对接 InlineFrameBar + 360 并严格 0fps 停钟。
		tt.Advance(450 * time.Millisecond)
		tt.Frame()
		if hEnd := wrapEl.Bounds().H; hEnd < wantSettledH-1 || hEnd > wantSettledH+1 {
			t.Fatalf("展开完成后应精确落定目标高度 %.0f，实际=%.1f", wantSettledH, hEnd)
		}
		if !mounted || !tt.HasText("LIVE_READY") {
			t.Fatalf("展开完成后应无缝切入已预热的活 WebView：mounted=%v texts=%q", mounted, tt.Texts())
		}
		if tt.FrameRequested() {
			t.Fatal("展开落定后应严格 0fps 停钟")
		}
		assertClean(t, tt)
	})

	t.Run("without_poster_holds_placeholder_until_live_then_expands", func(t *testing.T) {
		pal := theme.Compute(true, theme.AccentBlue, 0.5)
		live := false
		var finishActivate func()
		var wrapEl ui.Element
		host := Host{
			GetSnapshot: func(string, string) (Snapshot, bool) {
				return Snapshot{ID: testSnapID, Height: 360, Published: true}, true
			},
			IsLive: func(string) bool { return live },
			BuildViewport: func(string) {
				ui.Text("LIVE_NO_POSTER")
			},
			Activate: func(_, _ string, done func(error)) {
				finishActivate = func() {
					live = true
					done(nil)
				}
			},
		}
		spec := CardSpec{ToolCardReq: stateplugins.ToolCardReq{
			SessionID: "sess-np", PaneID: "main", CallID: "call-np", Done: true, Arriving: true,
			Details: cardDetails(t, CardDetails{SnapshotID: testSnapID, Published: true, Height: 360}),
		}}
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			wrapEl = ui.Column().Style(s.Width(560)).Children(func() { BuildCard(spec, host) })
		}, 640, 520)
		t.Cleanup(tt.Close)

		// 无海报且 WebView 尚未激活前，保持精确 32px 占位条（不提前撑出 34px 顶栏或 360px 空白空洞）。
		tt.Frame()
		tt.Frame()
		if hWait := wrapEl.Bounds().H; hWait != nativeui.StreamingPlaceholderHeight {
			t.Fatalf("无海报等待激活期间应保持 32px 占位高度，实际=%.1f", hWait)
		}
		if finishActivate == nil {
			t.Fatal("应已发起后台激活")
		}
		finishActivate()
		tt.Advance(520 * time.Millisecond)
		tt.Frame()
		if hEnd := wrapEl.Bounds().H; hEnd < wantSettledH-1 || hEnd > wantSettledH+1 || !tt.HasText("LIVE_NO_POSTER") {
			t.Fatalf("激活后应平滑展开到 %.0f 并显示活视口：h=%.1f texts=%q", wantSettledH, hEnd, tt.Texts())
		}
		if tt.FrameRequested() {
			t.Fatal("无海报展开落定后应严格 0fps 停钟")
		}
		assertClean(t, tt)
	})

	t.Run("reduced_motion_snaps_directly_to_settled_without_animation", func(t *testing.T) {
		pal := testPalette(true)
		live := false
		mounted := false
		var wrapEl ui.Element
		host := Host{
			GetSnapshot: func(string, string) (Snapshot, bool) {
				return Snapshot{ID: testSnapID, Height: 360, Published: true}, true
			},
			Poster: func(string) *ui.Bitmap { return posterBmp },
			IsLive: func(string) bool { return live },
			BuildViewport: func(string) {
				mounted = true
				ui.Text("LIVE_REDUCED")
			},
			Activate: func(_, _ string, done func(error)) {
				live = true
				done(nil)
			},
		}
		spec := CardSpec{ToolCardReq: stateplugins.ToolCardReq{
			SessionID: "sess-red", PaneID: "main", CallID: "call-red", Done: true, Arriving: true,
			Details: cardDetails(t, CardDetails{SnapshotID: testSnapID, Published: true, Height: 360}),
		}}
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			wrapEl = ui.Column().Style(s.Width(560)).Children(func() { BuildCard(spec, host) })
		}, 640, 520)
		t.Cleanup(tt.Close)

		tt.Frame()
		tt.Frame()
		if h := wrapEl.Bounds().H; h < wantSettledH-1 || h > wantSettledH+1 {
			t.Fatalf("减弱动效态应立即落定到 %.0f，实际=%.1f", wantSettledH, h)
		}
		if !mounted || !tt.HasText("LIVE_REDUCED") {
			t.Fatalf("减弱动效态应直接挂载活视口：mounted=%v texts=%q", mounted, tt.Texts())
		}
		if tt.FrameRequested() {
			t.Fatal("减弱动效态应保持 0fps 停钟")
		}
		assertClean(t, tt)
	})
}
