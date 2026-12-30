// welcome_fox_test.go 验证首页像素狐狸的位置对齐、多行跟随、上方内容让位、分屏唯一性、会话切换保持、静止零重绘与灵性交互。
package composer

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/tokens/theme"
)

type welcomeFoxHarnessOpts struct {
	width           float32
	height          float32
	scale           float32
	dark            bool
	reduced         bool
	locale          string
	initialSidebarW float32
}

type welcomeFoxHarness struct {
	app         *state.App
	cp          *pane.ChatPane
	secondaryCP *pane.ChatPane
	host        *Host
	runHost     *chatrun.Host
	tt          *ui.Tester
	darkSig     *ui.Signal[bool]
	modeSig     *ui.Signal[int]
	sidebarSig  *ui.Signal[float32]
	splitSig    *ui.Signal[bool]
	reducedSig  *ui.Signal[bool]
	coveredSig  *ui.Signal[bool] // 模拟右侧面板全屏盖住对话
	cardEl      ui.Element
}

func newWelcomeFoxHarness(t *testing.T, width, height float32, dark bool) *welcomeFoxHarness {
	t.Helper()
	return newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
		width:  width,
		height: height,
		dark:   dark,
	})
}

func newWelcomeFoxHarnessWithOpts(t *testing.T, opts welcomeFoxHarnessOpts) *welcomeFoxHarness {
	t.Helper()
	// 固定 7 字母测试称呼与晚间时段，避免不同开发机/CI 用户名长度和运行时刻改变问候语宽度。
	t.Cleanup(chatrun.SetWelcomeUserNameForTest("Kittors"))
	width, height := opts.width, opts.height
	prefs := stateprefs.DefaultPreferences()
	if opts.reduced {
		prefs.ReduceMotion = "on"
	} else {
		prefs.ReduceMotion = "off"
	}
	app := &state.App{
		Prefs:       stateprefs.NewStore(prefs),
		SidebarOpen: width >= kit.CompactWindowWidth,
	}
	app.EnsurePanes()
	cp := app.PrimaryPane()
	cp.SessionID = ""

	h := &welcomeFoxHarness{
		app:        app,
		cp:         cp,
		host:       &Host{},
		runHost:    &chatrun.Host{},
		darkSig:    ui.NewSignal(opts.dark),
		modeSig:    ui.NewSignal(1),
		sidebarSig: ui.NewSignal(float32(0)),
		splitSig:   ui.NewSignal(false),
		reducedSig: ui.NewSignal(opts.reduced),
		coveredSig: ui.NewSignal(false),
	}
	if opts.initialSidebarW > 0 {
		h.sidebarSig.Set(opts.initialSidebarW)
	} else if width >= kit.CompactWindowWidth {
		h.sidebarSig.Set(kit.SidebarDefaultWidth)
	}
	h.host.EngineSlashCommands = func(_, _ string) []commands.Entry {
		return []commands.Entry{
			{Name: "clear", Description: "清空当前对话"},
			{Name: "help", Description: "查看全部斜杠命令"},
			{Name: "model", Description: "切换默认模型"},
		}
	}

	h.tt = ui.NewTesterWith(func() {
		c := ui.Current()
		mainWin := app.MainWindow()
		palMemo := ui.NewMemo(func() theme.Palette {
			p := theme.Compute(h.darkSig.Get(), s.Hex("#339cff"), 0)
			p.Reduced = h.reducedSig.Get()
			return p
		})
		theme.Bind(palMemo)
		c.Root().Style(s.Background(func() s.Color { return palMemo.Get().Shell })).
			ObserveInput(func(ev ui.InputEvent) {
				mainWin.ObserveRootInput(ev, c.Now())
			}).
			OnPointerMove(func(x, y float32) {
				mainWin.NotifyPointerMove(x, y)
			})
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(kit.MainToolbarHeight, 8, 8, 0)).Children(func() {
			ui.Show(func() bool { return h.sidebarSig.Get() > 0 }, func() {
				ui.Box().Key("mock-sidebar").Style(
					s.Width(func() s.Length { return s.Px(h.sidebarSig.Get()) }),
					s.Height(s.Fill),
					s.NoShrink(true),
				)
			})
			ui.Row().Key("mock-panes-row").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(8)).Children(func() {
				ui.Box().Key("mock-chat-pane").Ref(&cp.PaneHandle).Style(
					s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
					s.Background(func() s.Color { return palMemo.Get().WindowBg }),
					s.Radius(theme.CornerRadius),
				).Hidden(h.coveredSig.Get).Children(func() {
					ui.Show(func() bool { return h.modeSig.Get() != 1 }, func() {
						ui.Column().Key("mock-chat-messages").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
							ui.Text("已切入有消息对话").Style(s.FontSize(14), s.Grow(1))
						})
					})
					mountFoxComposerStage(app, h.runHost, h.host, cp, func() bool { return h.modeSig.Get() == 1 })
				})
				ui.Show(h.splitSig.Get, func() {
					if h.secondaryCP != nil {
						sec := h.secondaryCP
						ui.Box().Key("mock-split-pane").Ref(&sec.PaneHandle).Style(
							s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
							s.Background(func() s.Color { return palMemo.Get().WindowBg }),
							s.Radius(theme.CornerRadius),
						).Children(func() {
							mountFoxComposerStage(app, h.runHost, h.host, sec, alwaysCentered)
						})
					}
				})
			})
		})
		BuildComposerAutocompletePopoverFor(app, h.host, mainWin, app.PaneScopeFor(cp))
	}, width, height, ui.TesterOptions{
		Now: time.Date(2026, 12, 7, 21, 0, 0, 0, time.Local),
	})

	if opts.scale > 0 {
		h.tt.SetScale(opts.scale)
	}
	locale := opts.locale
	if locale == "" {
		locale = "zh-Hans"
	}
	h.tt.SetLocale(locale)
	t.Cleanup(func() { h.tt.Close() })
	for range 6 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	return h
}

func alwaysCentered() bool { return true }

// mountFoxComposerStage 按真实对话页的方式挂载常驻输入框：居中为首页，不居中则停靠到底部。
func mountFoxComposerStage(app *state.App, runHost *chatrun.Host, host *Host, cp *pane.ChatPane, centered func() bool) {
	centeredMemo := ui.NewMemo(centered)
	chatrun.BuildPersistentComposerStage(app, runHost, cp, chatrun.PersistentStageOptions{
		Centered:  centeredMemo,
		DockWidth: ui.NewMemo(func() float32 { return 0 }),
		StageSize: cp.PaneHandle.Size(),
	}, func() {
		BuildComposerPersistentFor(app, host, cp, PersistentOptions{Centered: centeredMemo.Get})
	})
}

// syncSignals 把测试里直接改过的导航、会话、批准条与输入框状态通知给界面。
func (h *welcomeFoxHarness) syncSignals() {
	h.app.SyncStageNav()
	h.app.BumpViewsRev()
	h.app.BumpApprovals()
	sig := h.cp.EnsureComposer().ComposerSignals()
	sig.BumpDraft()
	sig.BumpAutocomplete()
}

func (h *welcomeFoxHarness) cardRect() ui.Rect {
	comp := h.cp.EnsureComposer()
	if comp.ComposerHandle.Valid() {
		return comp.ComposerHandle.Bounds()
	}
	return ui.Rect{}
}

func (h *welcomeFoxHarness) greetingRect() ui.Rect {
	if ps := h.app.PaneScopeFor(h.cp); ps != nil && ps.WelcomeGreetingEl.Valid() {
		return ps.WelcomeGreetingEl.Bounds()
	}
	return ui.Rect{}
}

func (h *welcomeFoxHarness) foxCtrl() *pixelfox.Controller {
	return welcomeFoxControllerFor(h.app, h.cp)
}

func isFoxOrangePixel(c color.RGBA) bool {
	return c.A > 200 && int(c.R) >= 210 && int(c.G) >= 95 && int(c.G) <= 165 && int(c.B) <= 95
}

func findFoxOrangeBounds(img *image.RGBA, region ui.Rect, scale float32) (image.Rectangle, int) {
	if img == nil {
		return image.Rectangle{}, 0
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(region.X*scale))))
	y0 := max(b.Min.Y, int(math.Floor(float64(region.Y*scale))))
	x1 := min(b.Max.X, int(math.Ceil(float64((region.X+region.W)*scale))))
	y1 := min(b.Max.Y, int(math.Ceil(float64((region.Y+region.H)*scale))))
	minX, minY := x1, y1
	maxX, maxY := x0-1, y0-1
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if isFoxOrangePixel(img.RGBAAt(x, y)) {
				count++
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if count == 0 {
		return image.Rectangle{}, 0
	}
	return image.Rect(minX, minY, maxX+1, maxY+1), count
}

func rectsOverlap(a, b ui.Rect) bool {
	if a.W <= 0 || a.H <= 0 || b.W <= 0 || b.H <= 0 {
		return false
	}
	return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

func savePNGIfEnabled(t *testing.T, name string, img image.Image) {
	t.Helper()
	if os.Getenv("PLUME_UPDATE_FOX_SHOTS") != "1" {
		return
	}
	dir := filepath.Join("..", "..", "..", "..", "notes", "agy", "shots", "px-4")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir shots dir: %v", err)
	}
	outPath := filepath.Join(dir, name)
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", outPath, err)
	}
	t.Logf("saved shot: %s", outPath)
}

// 用例 2.1：窗口宽 720、1180、1600 三种 → 位置正确，脚踩输入框上沿，不与问候语重叠。
func TestWelcomeFoxPositionAndNoOverlapAcrossWidths(t *testing.T) {
	widths := []float32{720, 1180, 1600}
	for _, w := range widths {
		h := newWelcomeFoxHarness(t, w, 800, false)
		assertComposerReactiveClean(t, h.tt)

		ctrl := h.foxCtrl()
		if ctrl == nil {
			t.Fatalf("width=%.0f: 首页未初始化像素狐狸控制器", w)
		}
		card := h.cardRect()
		greet := h.greetingRect()
		if card.W <= 0 || card.H <= 0 {
			t.Fatalf("width=%.0f: composer-card 矩形异常: %+v", w, card)
		}
		if greet.W <= 0 || greet.H <= 0 {
			t.Fatalf("width=%.0f: welcome-greeting 矩形异常: %+v", w, greet)
		}

		// 检查狐狸在真实渲染图像中位于输入框上沿右端，脚底贴着上沿。
		img := h.tt.Image()
		searchRegion := ui.Rect{X: card.X, Y: max(float32(0), card.Y-140), W: card.W + 40, H: 148}
		foxBox, orangeCnt := findFoxOrangeBounds(img, searchRegion, 1)
		if orangeCnt < 80 {
			t.Fatalf("width=%.0f: 输入框上沿未渲染出像素狐狸 (orangeCnt=%d, card=%+v)", w, orangeCnt, card)
		}
		foxCenterX := float32(foxBox.Min.X+foxBox.Max.X) / 2
		wantCenterX := card.X + card.W - 84
		if math.Abs(float64(foxCenterX-wantCenterX)) > 40 {
			t.Fatalf("width=%.0f: 狐狸水平中心偏离输入框右端: got=%.1f want~=%.1f card=%+v", w, foxCenterX, wantCenterX, card)
		}
		// 脚底（非空像素底边）紧贴 card.Y（允许描边/尾巴 4px 容差）。
		fx, fy, _ := ctrl.Pos()
		if math.Abs(fy-float64(card.Y)) > 1.5 {
			t.Fatalf("width=%.0f: 狐狸地面线未贴合输入框上沿: fy=%.2f card.Y=%.2f", w, fy, card.Y)
		}
		if float32(foxBox.Max.Y) > card.Y+3 || float32(foxBox.Max.Y) < card.Y-18 {
			t.Fatalf("width=%.0f: 狐狸渲染底边未踩在输入框上沿: foxMaxY=%d card.Y=%.1f", w, foxBox.Max.Y, card.Y)
		}
		// 像素级与几何级双重验证：狐狸绝不与问候语重叠。
		_, greetOrange := findFoxOrangeBounds(img, greet, 1)
		if greetOrange > 0 {
			t.Fatalf("width=%.0f: 狐狸像素侵入问候语矩形 (orange=%d, greet=%+v, foxBox=%v)", w, greetOrange, greet, foxBox)
		}
		if minX, minY, maxX, maxY, ok := ctrl.PixelBounds(); ok {
			foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)}
			if rectsOverlap(foxRect, greet) {
				t.Fatalf("width=%.0f: 狐狸包围盒与问候语重叠: fox=%+v greet=%+v", w, foxRect, greet)
			}
		}
		t.Logf("width=%.0f: ok card=%+v greet=%+v fox=(%.1f,%.1f) foxBox=%v orange=%d", w, card, greet, fx, fy, foxBox, orangeCnt)

		if w == 1180 {
			// 验证侧栏收起与展开时狐狸紧跟输入框上沿移动且不重叠。
			h.sidebarSig.Set(0)
			for range 4 {
				h.tt.Frame()
			}
			cardCollapsed := h.cardRect()
			fxCol, fyCol, _ := ctrl.Pos()
			if math.Abs(fxCol-float64(cardCollapsed.X+cardCollapsed.W-84)) > 20 || math.Abs(fyCol-float64(cardCollapsed.Y)) > 1.5 {
				t.Fatalf("侧栏收起后狐狸未同步贴合输入框上沿: fox=(%.1f,%.1f) card=%+v", fxCol, fyCol, cardCollapsed)
			}
			h.sidebarSig.Set(kit.SidebarDefaultWidth)
			for range 4 {
				h.tt.Frame()
			}
			cardExpanded := h.cardRect()
			if math.Abs(float64(cardExpanded.X-card.X)) > 1.5 {
				t.Fatalf("侧栏恢复展开后输入框位置未复原: before=%+v after=%+v", card, cardExpanded)
			}
		}
	}
}

// 用例 2.2：输入多行文字把输入框撑高 → 狐狸跟着上沿走，不跳、不穿模。
func TestWelcomeFoxFollowsMultilineComposerHeight(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	ctrl := h.foxCtrl()
	if ctrl == nil {
		t.Fatal("未初始化像素狐狸")
	}
	initCard := h.cardRect()
	comp := h.cp.EnsureComposer()
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	h.tt.Frame()

	for i := 0; i < 5; i++ {
		h.tt.Type("这是一行用于撑高首页输入框的测试文案")
		h.tt.Key(ui.Shift, ui.KeyEnter)
		h.tt.Frame()
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()

		curCard := h.cardRect()
		_, fy, _ := ctrl.Pos()
		if math.Abs(fy-float64(curCard.Y)) > 1.5 {
			t.Fatalf("第 %d 行后狐狸地面线未同步贴合上沿: fy=%.2f card.Y=%.2f", i+1, fy, curCard.Y)
		}
		// 渲染检查：狐狸不得穿模落入输入框内部区域（card.Y+4 以下）。
		img := h.tt.Image()
		insideCard := ui.Rect{X: curCard.X + curCard.W - 180, Y: curCard.Y + 4, W: 170, H: curCard.H - 8}
		if _, insideOrange := findFoxOrangeBounds(img, insideCard, 1); insideOrange > 0 {
			t.Fatalf("第 %d 行后狐狸像素穿模进入输入框内部: insideOrange=%d card=%+v", i+1, insideOrange, curCard)
		}
	}
	finalCard := h.cardRect()
	if finalCard.H <= initCard.H+35 {
		t.Fatalf("多行输入未明显撑高输入框: before=%.1f after=%.1f", initCard.H, finalCard.H)
	}
	if finalCard.Y >= initCard.Y-10 {
		t.Fatalf("多行撑高后居中输入框上沿未上移: beforeY=%.1f afterY=%.1f", initCard.Y, finalCard.Y)
	}
	t.Logf("multiline ok: cardH %.1f->%.1f, cardY %.1f->%.1f", initCard.H, finalCard.H, initCard.Y, finalCard.Y)
}

// 用例 2.3：打开 / 补全浮层、出现批准条 → 狐狸让位，消失后回来；狐狸外区域交互照旧。
func TestWelcomeFoxYieldsToAutocompleteAndApproval(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	card := h.cardRect()
	searchRegion := ui.Rect{X: card.X, Y: max(float32(0), card.Y-140), W: card.W + 40, H: 148}

	beforeImg := h.tt.Image()
	if _, cnt := findFoxOrangeBounds(beforeImg, searchRegion, 1); cnt < 80 {
		t.Fatalf("让位前应可见像素狐狸: orange=%d", cnt)
	}

	// 场景 A：输入 "/" 打开斜杠补全浮层。
	comp := h.cp.EnsureComposer()
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	h.tt.Frame()
	h.tt.Type("/")
	for range 6 {
		h.tt.Advance(50 * time.Millisecond)
		h.tt.Frame()
	}
	if !comp.Ac.Open {
		t.Fatalf("键入 '/' 后自动补全浮层未打开")
	}
	acImg := h.tt.Image()
	if _, cnt := findFoxOrangeBounds(acImg, searchRegion, 1); cnt > 0 {
		t.Fatalf("打开 '/' 补全浮层后狐狸未让位隐藏: orange=%d", cnt)
	}

	// 按 Escape 关闭补全浮层 → 狐狸应平滑回来。
	h.tt.Key(0, ui.KeyEscape)
	for range 8 {
		h.tt.Advance(50 * time.Millisecond)
		h.tt.Frame()
	}
	if comp.Ac.Open {
		t.Fatalf("按 Escape 后补全浮层未关闭")
	}
	afterAcImg := h.tt.Image()
	if _, cnt := findFoxOrangeBounds(afterAcImg, searchRegion, 1); cnt < 80 {
		t.Fatalf("关闭补全浮层后狐狸未恢复显示: orange=%d", cnt)
	}

	// 场景 B：注入待审批项使批准条出现在输入框上方。
	h.cp.SessionID = "s-welcome-approve"
	h.app.CurrentID = "s-welcome-approve"
	h.app.AgentRuntime.ClearApprovals()
	h.app.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Req: agent.ApprovalRequest{
			ID:        "ap-1",
			SessionID: "s-welcome-approve",
			ToolName:  "bash",
			Title:     "需要批准执行命令",
		},
	})
	h.syncSignals()
	for range 8 {
		h.tt.Advance(50 * time.Millisecond)
		h.tt.Frame()
	}
	curCard := h.cardRect()
	approvalSearch := ui.Rect{X: curCard.X, Y: max(float32(0), curCard.Y-140), W: curCard.W + 40, H: 148}
	approvalImg := h.tt.Image()
	if _, cnt := findFoxOrangeBounds(approvalImg, approvalSearch, 1); cnt > 0 {
		t.Fatalf("批准条出现时狐狸未让位隐藏: orange=%d", cnt)
	}

	// 清除批准条 → 狐狸回来。
	h.app.AgentRuntime.ClearApprovals()
	h.syncSignals()
	for range 8 {
		h.tt.Advance(50 * time.Millisecond)
		h.tt.Frame()
	}
	restoredCard := h.cardRect()
	restoredSearch := ui.Rect{X: restoredCard.X, Y: max(float32(0), restoredCard.Y-140), W: restoredCard.W + 40, H: 148}
	if _, cnt := findFoxOrangeBounds(h.tt.Image(), restoredSearch, 1); cnt < 80 {
		t.Fatalf("批准条消失后狐狸未恢复显示: orange=%d", cnt)
	}

	// 狐狸以外的区域（例如输入框左侧文本区）点击照旧，绝不被狐狸层拦截。
	h.tt.ClickAt(ui.Point{X: restoredCard.X + 40, Y: restoredCard.Y + 24})
	h.tt.Frame()
	h.tt.Type("ok")
	h.tt.Frame()
	if comp.Input == "" {
		t.Fatalf("点击输入框文字区后输入失效，疑似被狐狸层拦截")
	}

	// 导出让位前后三联图（正常 / 补全让位 / 批准条让位）。
	if os.Getenv("PLUME_UPDATE_FOX_SHOTS") == "1" {
		b := beforeImg.Bounds()
		crop := image.Rect(int(card.X)-40, max(0, int(card.Y)-170), min(b.Max.X, int(card.X+card.W)+40), min(b.Max.Y, int(card.Y+card.H)+60))
		cw, ch := crop.Dx(), crop.Dy()
		out := image.NewRGBA(image.Rect(0, 0, cw*3+24, ch))
		draw.Draw(out, image.Rect(0, 0, cw, ch), beforeImg, crop.Min, draw.Src)
		draw.Draw(out, image.Rect(cw+12, 0, cw*2+12, ch), acImg, crop.Min, draw.Src)
		draw.Draw(out, image.Rect(cw*2+24, 0, cw*3+24, ch), approvalImg, crop.Min, draw.Src)
		savePNGIfEnabled(t, "yield-before-after.png", out)
	}
}

// 用例 2.4：分屏两个对话窗格都是首页 → 只在当前活动的那格出现一只。
func TestWelcomeFoxSplitPaneOnlyActiveShows(t *testing.T) {
	prefs := stateprefs.DefaultPreferences()
	prefs.ReduceMotion = "off"
	app := &state.App{Prefs: stateprefs.NewStore(prefs)}
	app.EnsurePanes()
	leftPane := app.PrimaryPane()
	rightPane, ok := app.Composer.Panes.OpenSecondary("")
	if !ok || rightPane == nil {
		t.Fatal("打开右侧分屏失败")
	}
	app.Composer.Panes.SetActive(leftPane.ID)
	host := &Host{}
	runHost := &chatrun.Host{}

	tt := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0)
		p.Reduced = false
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Padding(16)).Children(func() {
			ui.Box().Key("split-left").Ref(&leftPane.PaneHandle).Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(p.WindowBg)).Children(func() {
				mountFoxComposerStage(app, runHost, host, leftPane, alwaysCentered)
			})
			ui.Box().Key("split-right").Ref(&rightPane.PaneHandle).Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(p.WindowBg)).Children(func() {
				mountFoxComposerStage(app, runHost, host, rightPane, alwaysCentered)
			})
		})
	}, 1600, 800)
	defer tt.Close()

	for range 5 {
		tt.Frame()
	}

	leftCard := leftPane.EnsureComposer().ComposerHandle.Bounds()
	rightCard := rightPane.EnsureComposer().ComposerHandle.Bounds()
	img := tt.Image()
	_, leftCnt := findFoxOrangeBounds(img, ui.Rect{X: leftCard.X, Y: max(float32(0), leftCard.Y-140), W: leftCard.W + 20, H: 148}, 1)
	_, rightCnt := findFoxOrangeBounds(img, ui.Rect{X: rightCard.X, Y: max(float32(0), rightCard.Y-140), W: rightCard.W + 20, H: 148}, 1)
	if leftCnt < 80 || rightCnt > 0 {
		t.Fatalf("左格活动时应仅左格有狐狸: leftOrange=%d rightOrange=%d", leftCnt, rightCnt)
	}

	// 切换活动窗格到右格 → 仅右格显示一只狐狸。
	app.Composer.Panes.SetActive(rightPane.ID)
	app.SyncStageNav()
	for range 6 {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	img2 := tt.Image()
	_, leftCnt2 := findFoxOrangeBounds(img2, ui.Rect{X: leftCard.X, Y: max(float32(0), leftCard.Y-140), W: leftCard.W + 20, H: 148}, 1)
	_, rightCnt2 := findFoxOrangeBounds(img2, ui.Rect{X: rightCard.X, Y: max(float32(0), rightCard.Y-140), W: rightCard.W + 20, H: 148}, 1)
	if leftCnt2 > 0 || rightCnt2 < 80 {
		t.Fatalf("切换右格活动后应仅右格有狐狸: leftOrange=%d rightOrange=%d", leftCnt2, rightCnt2)
	}
}

// 用例 2.5：切到有消息的会话再切回 → 狐狸还在原位坐着，不重放入场。
func TestWelcomeFoxSessionSwitchPreservesState(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	ctrlBefore := h.foxCtrl()
	if ctrlBefore == nil {
		t.Fatal("初始首页未初始化狐狸")
	}
	xBefore, yBefore, _ := ctrlBefore.Pos()

	// 切到有消息会话（mode=2），欢迎页卸载，狐狸跟着输入框留下。
	h.modeSig.Set(2)
	for range 4 {
		h.tt.Frame()
	}
	cardInChat := h.cardRect()
	imgInChat := h.tt.Image()
	if _, cnt := findFoxOrangeBounds(imgInChat, ui.Rect{X: cardInChat.X, Y: max(float32(0), cardInChat.Y-140), W: cardInChat.W + 20, H: 148}, 1); cnt < 60 {
		t.Fatalf("进入有消息的对话后狐狸应接着坐在输入框上: orange=%d", cnt)
	}

	// 切回空会话首页（mode=1），狐狸应复用原控制器且仍在原位坐着。
	h.modeSig.Set(1)
	for range 4 {
		h.tt.Frame()
	}
	ctrlAfter := h.foxCtrl()
	if ctrlAfter != ctrlBefore {
		t.Fatalf("切回首页后新建了狐狸控制器，未保持原状态")
	}
	xAfter, yAfter, hAfter := ctrlAfter.Pos()
	if math.Abs(xAfter-xBefore) > 1.5 || math.Abs(yAfter-yBefore) > 1.5 || math.Abs(hAfter) > 1.0 {
		t.Fatalf("切回首页后狐狸位置跳变: before=(%.1f,%.1f) after=(%.1f,%.1f,h=%.1f)", xBefore, yBefore, xAfter, yAfter, hAfter)
	}
}

// 用例 2.6：静置 → 小动作间歇期在 60Hz、120Hz 和定时唤醒下均无持续重绘请求。
func TestWelcomeFoxIdleZeroContinuousRepaint(t *testing.T) {
	runMode := func(name string, step time.Duration, timerDriven bool) {
		t.Helper()
		h := newWelcomeFoxHarness(t, 1180, 800, false)
		ctrl := h.foxCtrl()
		if ctrl == nil {
			t.Fatalf("[%s] 未初始化狐狸", name)
		}
		// 先推进到静坐间歇期：出场淡入、招呼动作和头部滞后都要播完。
		busy := func() bool { return ctrl.NeedsContinuousFrame() || h.tt.FrameRequested() || h.tt.Animating() }
		for i := 0; i < 600 && busy(); i++ {
			h.tt.Advance(16 * time.Millisecond)
			h.tt.Frame()
		}
		if busy() {
			t.Fatalf("[%s] 初始未进入静止间歇期", name)
		}

		startNow := h.tt.Now()
		idleChecks := 0
		idleRequested := 0
		if timerDriven {
			// 按定时唤醒推进：验证下一次定时唤醒距离 > 16ms（非 60Hz 空转），且唤醒前无帧请求。
			d, ok := h.tt.NextTimer()
			if !ok {
				t.Fatalf("[%s] 静止间歇期未预约下一次按需定时唤醒", name)
			}
			if d <= 20*time.Millisecond {
				t.Fatalf("[%s] 静止间歇期定时唤醒过密: next=%v", name, d)
			}
			half := d / 2
			h.tt.Advance(half)
			if h.tt.FrameRequested() || h.tt.Animating() {
				t.Fatalf("[%s] 定时唤醒前出现多余帧请求: req=%v anim=%v", name, h.tt.FrameRequested(), h.tt.Animating())
			}
			h.tt.Advance(d - half + 2*time.Millisecond)
			h.tt.Frame()
			elapsed := h.tt.Now().Sub(startNow)
			if elapsed < d {
				t.Fatalf("[%s] 测试时钟真实差不足: got=%v want>=%v", name, elapsed, d)
			}
			t.Logf("[%s] ok: nextTimer=%v elapsed=%v", name, d, elapsed)
			return
		}

		// 60Hz / 120Hz 固定步长扫描 400ms 间歇期，统计未请求帧的比例。
		total := 400 * time.Millisecond
		for h.tt.Now().Sub(startNow) < total {
			if !ctrl.NeedsContinuousFrame() {
				idleChecks++
				if h.tt.FrameRequested() || h.tt.Animating() {
					idleRequested++
				}
			}
			h.tt.Advance(step)
			if h.tt.FrameRequested() {
				h.tt.Frame()
			}
		}
		elapsed := h.tt.Now().Sub(startNow)
		if elapsed < total {
			t.Fatalf("[%s] 测试时钟推进不足: got=%v want>=%v", name, elapsed, total)
		}
		if idleChecks == 0 {
			t.Fatalf("[%s] 期间未命中任何静止间歇检查点", name)
		}
		// 允许边界定时唤醒那一瞬触发 <= 4 次离散帧，但绝不能持续每帧重绘。
		if idleRequested > 4 {
			t.Fatalf("[%s] 静止间歇期出现持续重绘请求: requested=%d / checks=%d", name, idleRequested, idleChecks)
		}
		t.Logf("[%s] ok: elapsed=%v idleChecks=%d idleRequested=%d", name, elapsed, idleChecks, idleRequested)
	}

	runMode("60Hz", 16667*time.Microsecond, false)
	runMode("120Hz", 8333*time.Microsecond, false)
	runMode("timer-wake", 0, true)
}

// TestWelcomeFoxRestsWhileCovered 验证右侧面板全屏盖住对话时狐狸彻底停下，露出来后按最新状态继续。
func TestWelcomeFoxRestsWhileCovered(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	ctrl := h.foxCtrl()
	for range 60 {
		h.tt.Advance(100 * time.Millisecond)
		if act, _ := ctrl.Action(); act != "" {
			break
		}
	}
	if act, _ := ctrl.Action(); act == "" {
		t.Fatal("前置条件失败：等不到闲时小动作")
	}

	h.coveredSig.Set(true)
	h.tt.Frame()
	h.tt.Frame()
	clock := ctrl.Clock()
	for range 40 {
		h.tt.Advance(500 * time.Millisecond)
		if h.tt.FrameRequested() {
			t.Fatal("被盖住后仍在请求下一帧")
		}
	}
	if got := ctrl.Clock(); got != clock {
		t.Fatalf("被盖住后仍在推进动作：%.3f → %.3f", clock, got)
	}

	h.coveredSig.Set(false)
	h.pumpFrames(4, 16*time.Millisecond)
	if ctrl.Clock() == clock {
		t.Fatal("露出来后没有接着动")
	}
}

// TestWelcomeFoxCatchesUpAfterHoverCard 验证侧栏悬停卡弹出期间批准条来过或走掉，悬停卡一收狐狸就按最新状态让位或回来。
func TestWelcomeFoxCatchesUpAfterHoverCard(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	h.cp.SessionID, h.app.CurrentID = "s-hover", "s-hover"
	hover := h.app.SidebarSignals().HoverKind
	changeWhileHovering := func(approvals ...*state.PendingApproval) float64 {
		hover.Set(statenav.HoverCardSession)
		h.pumpFrames(2, 16*time.Millisecond)
		h.app.AgentRuntime.ClearApprovals()
		for _, pa := range approvals {
			h.app.AgentRuntime.EnqueueApproval(pa)
		}
		h.syncSignals()
		h.pumpFrames(8, 50*time.Millisecond)
		hover.Set(statenav.HoverCardNone)
		h.pumpFrames(8, 50*time.Millisecond)
		return welcomeFoxAlphaFor(h.app, h.cp)
	}
	pending := &state.PendingApproval{Req: agent.ApprovalRequest{ID: "ap-1", SessionID: "s-hover", ToolName: "bash", Title: "需要批准执行命令"}}
	if a := changeWhileHovering(pending); a > 0.01 {
		t.Fatalf("悬停卡期间来了批准条，收起后狐狸应让位: alpha=%.2f", a)
	}
	if a := changeWhileHovering(); a < 0.99 {
		t.Fatalf("悬停卡期间批准条已走，收起后狐狸却没回来: alpha=%.2f", a)
	}
}

// 用例 3.1：鼠标从左上移到右下 → 眼睛先动、头后动，两眼方向一致不斗鸡眼。
func TestWelcomeFoxGazeFollowsPointerEyesBeforeHead(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	ctrl := h.foxCtrl()
	if ctrl == nil {
		t.Fatal("未初始化狐狸")
	}

	// 先将鼠标放左上角并稳定 0.3s 让眼睛和头都看向左上。
	h.tt.MoveTo(ui.Point{X: 120, Y: 100})
	for range 20 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	gx1, gy1 := ctrl.Gaze()
	hx1, hy1 := ctrl.HeadGaze()
	if gx1 >= 0 || hx1 >= 0 {
		t.Fatalf("鼠标在左上时眼睛和头应向左看: gaze=(%d,%d) head=(%d,%d)", gx1, gy1, hx1, hy1)
	}

	// 立即移到右下角，在 32ms（< 110ms 头部滞后）时：眼睛先转右，头仍在左！
	h.tt.MoveTo(ui.Point{X: 1140, Y: 720})
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	h.tt.Advance(16 * time.Millisecond)
	h.tt.Frame()
	gxEarly, _ := ctrl.Gaze()
	hxEarly, _ := ctrl.HeadGaze()
	if gxEarly <= 0 {
		t.Fatalf("移到右下后眼睛应先转向右侧: gazeX=%d", gxEarly)
	}
	if hxEarly == gxEarly {
		t.Fatalf("移到右下 32ms 内头不应立刻跳到目标（应慢半拍）: gazeX=%d headX=%d", gxEarly, hxEarly)
	}

	// 再推进 140ms（总计 > 110ms），头部跟上右侧；且两眼方向一致（Pose.EX 为统一偏移量）。
	for range 10 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	gxLate, _ := ctrl.Gaze()
	hxLate, _ := ctrl.HeadGaze()
	if gxLate <= 0 || hxLate <= 0 {
		t.Fatalf("170ms 后头应跟上看向右侧: gaze=(%d) head=(%d)", gxLate, hxLate)
	}
	t.Logf("gaze lag ok: left=(%d,%d) early=(gaze=%d,head=%d) late=(gaze=%d,head=%d)", gx1, gy1, gxEarly, hxEarly, gxLate, hxLate)
}

// 用例 3.2：在输入框打字 → 它低头看向光标附近。
func TestWelcomeFoxLooksAtTypingCaret(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	ctrl := h.foxCtrl()
	if ctrl == nil {
		t.Fatal("未初始化狐狸")
	}
	// 先让鼠标停在右上方，使狐狸抬头向右看。
	h.tt.MoveTo(ui.Point{X: 1140, Y: 80})
	for range 15 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	comp := h.cp.EnsureComposer()
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	h.tt.Frame()

	// 在输入框开头打字 → 光标在输入框左侧，狐狸应转向左下看光标且左耳竖起。
	h.tt.Type("hello")
	for range 12 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	gxLeft, gyLeft := ctrl.Gaze()
	pose := ctrl.Pose()
	if gxLeft >= 0 {
		t.Fatalf("在输入框左侧打字时狐狸应向左看光标: gaze=(%d,%d)", gxLeft, gyLeft)
	}
	if pose.FY <= 0 || pose.EarL != "perk" {
		t.Fatalf("打字时狐狸应低头并竖起左耳: fy=%d earL=%q", pose.FY, pose.EarL)
	}

	// 继续输入长文本把光标推到输入框右侧 → 狐狸视线应跟着光标向右移动。
	h.tt.Type("这是一段比较长的测试内容用来把输入框光标一直推进到右侧靠近像素狐狸的位置继续观察视线追踪")
	for range 12 {
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
	}
	gxRight, gyRight := ctrl.Gaze()
	if gxRight <= gxLeft {
		t.Fatalf("光标推进到输入框右侧后狐狸视线应随之右移: left=(%d,%d) right=(%d,%d)", gxLeft, gyLeft, gxRight, gyRight)
	}
	t.Logf("typing gaze ok: left=(%d,%d) right=(%d,%d) fy=%d earL=%q", gxLeft, gyLeft, gxRight, gyRight, pose.FY, pose.EarL)
}

// 用例 3.3：真点界面上狐狸连点 5 次 → 至少两种不同反应，且无瞬移。
func TestWelcomeFoxClickAndFiveRapidClicks(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	ctrl := h.foxCtrl()
	if ctrl == nil {
		t.Fatal("未初始化狐狸")
	}
	seen := map[string]bool{}
	var seq []string
	for i := 0; i < 5; i++ {
		fx, fy, _ := ctrl.Pos()
		clickPt := ui.Point{X: float32(fx), Y: float32(fy - 36)}
		h.tt.ClickAt(clickPt)
		h.tt.Advance(16 * time.Millisecond)
		h.tt.Frame()
		afterX, _, _ := ctrl.Pos()
		if math.Abs(afterX-fx) > 2.0 {
			t.Fatalf("第 %d 次点击打断出现水平瞬移: before=%.2f after=%.2f", i+1, fx, afterX)
		}
		act, _ := ctrl.Action()
		if act == "" {
			t.Fatalf("第 %d 次真实点击狐狸未触发反应 (pt=%+v)", i+1, clickPt)
		}
		seen[act] = true
		seq = append(seq, act)
		// 间隔 250ms 连点。
		for range 15 {
			h.tt.Advance(16 * time.Millisecond)
			h.tt.Frame()
		}
	}
	if len(seen) < 2 {
		t.Fatalf("连点 5 次应触发至少两种不同反应: seq=%v", seq)
	}
	if seq[4] != "dizzy" {
		t.Fatalf("连点第 5 次应触发 dizzy: seq=%v", seq)
	}
	t.Logf("5 rapid clicks ok: seq=%v", seq)
}

// 用例 3.4：静置 60 秒（加速时钟并核对真实时间差）→ 至少出现 5 种不同小动作且不连续重复，且任意帧不与问候语重叠。
func TestWelcomeFoxIdle60SecondsVariety(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	ctrl := h.foxCtrl()
	if ctrl == nil {
		t.Fatal("未初始化狐狸")
	}
	greet := h.greetingRect()
	// 鼠标移离狐狸 200pt 之外，让它进入自由闲置。
	h.tt.MoveTo(ui.Point{X: 200, Y: 700})
	h.tt.Frame()

	startNow := h.tt.Now()
	const totalDur = 60 * time.Second
	const step = 50 * time.Millisecond
	unique := map[string]int{}
	var order []string
	prevAct := ""

	for h.tt.Now().Sub(startNow) < totalDur {
		h.tt.Advance(step)
		if h.tt.FrameRequested() {
			h.tt.Frame()
		}
		act, _ := ctrl.Action()
		if act != "" && act != prevAct {
			if len(order) > 0 && order[len(order)-1] == act {
				t.Fatalf("静置期间出现连续重复小动作: %q (order=%v)", act, order)
			}
			unique[act]++
			order = append(order, act)
		}
		prevAct = act

		if minX, minY, maxX, maxY, ok := ctrl.PixelBounds(); ok {
			foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)}
			if rectsOverlap(foxRect, greet) {
				t.Fatalf("静置动作 %q 期间与问候语重叠: fox=%+v greet=%+v", act, foxRect, greet)
			}
		}
	}

	elapsed := h.tt.Now().Sub(startNow)
	if elapsed < totalDur {
		t.Fatalf("加速时钟真实推进不足 60 秒: elapsed=%v", elapsed)
	}
	if len(unique) < 5 {
		t.Fatalf("静置 60 秒至少应出现 5 种不同小动作: got=%d (%v) order=%v", len(unique), unique, order)
	}
	t.Logf("60s idle ok: elapsed=%v unique=%d order=%v", elapsed, len(unique), order)
}
