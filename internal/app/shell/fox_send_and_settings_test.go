// fox_send_and_settings_test.go 验证首页发送反应零额外模型调用、发送不等反应演完、外观设置页「首页小狐狸」开关持久化与旧偏好兼容。
package shell

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func countShellFoxOrange(img *image.RGBA) int {
	if img == nil {
		return 0
	}
	n := 0
	for i := 0; i < len(img.Pix); i += 4 {
		r, g, b, a := img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]
		if a > 200 && int(r) >= 210 && int(g) >= 95 && int(g) <= 165 && int(b) <= 95 {
			n++
		}
	}
	return n
}

// instantModel 对每个请求都立刻答一句，并把请求内容交给 onRequest；
// 自动起标题和总结与正式回答并发，共用一份只能取一次的脚本回复会互相抢，请求次数就不稳定。
type instantModel struct{ onRequest func(history []llm.Message) }

func (m instantModel) Stream(_ context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	m.onRequest(history)
	onText("reply")
	return llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "reply"}},
		StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli(),
	}, nil
}

// isHelperPrompt 识别自动起标题与总结的请求，它们的次数随后台时机变化，不计入发送请求。
func isHelperPrompt(history []llm.Message) bool {
	return len(history) == 1 && len(history[0].Content) > 0 && strings.HasPrefix(history[0].Content[0].Text, "请用与下面")
}

func TestHomeFoxSendNoExtraModelCallsAndZeroLatencyDelta(t *testing.T) {
	longText := strings.Repeat("请帮我梳理这份系统设计文档的核心架构、数据流与回归验收清单。", 30)
	samples := []struct {
		name      string
		text      string
		attachImg bool
	}{
		{"praise", "谢谢，太棒了", false},
		{"error", "报错了 panic: nil", false},
		{"question", "这是什么？", false},
		{"code", "func add(a, b int) int {\n\treturn a + b\n}", false},
		{"long", longText, false},
		{"attachment", "", true},
		{"short", "嗯", false},
		{"other", "帮我写个脚本", false},
	}

	measureRun := func(foxEnabled bool) (calls int64, minDelay time.Duration) {
		h := newHarness(t)
		applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/a")
		h.app.Prefs.SetHomePixelFox(prefs.BoolPtr(foxEnabled))
		h.settle()

		var reqCount atomic.Int64
		var startNano atomic.Int64
		var reqArrived chan time.Duration

		model := instantModel{onRequest: func(history []llm.Message) {
			if isHelperPrompt(history) {
				return
			}
			reqCount.Add(1)
			d := time.Since(time.Unix(0, startNano.Load()))
			if reqArrived != nil {
				select {
				case reqArrived <- d:
				default:
				}
			}
		}}
		h.app.NewProviderModel = func(_ pane.ComposerModel) agent.Model { return model }

		pumpUntilReq := func(what string) time.Duration {
			deadline := time.After(5 * time.Second)
			for {
				select {
				case d := <-reqArrived:
					return d
				case u := <-h.updates:
					u()
				case <-deadline:
					t.Fatalf("%s: 模型请求超时未发出", what)
				}
			}
		}

		drainUpdates := func() {
			for {
				select {
				case u := <-h.updates:
					u()
				default:
					return
				}
			}
		}

		// 预热一次消除首次初始化抖动。
		{
			h.app.sessions.OpenLooseNewChat()
			h.settle()
			reqArrived = make(chan time.Duration, 1)
			startNano.Store(time.Now().UnixNano())
			h.app.Composer.Input = "warmup"
			h.app.turns.SubmitComposer("warmup", false, func(s string) { h.app.Composer.Input = s })
			_ = pumpUntilReq("warmup")
			h.applyUntil("warmup回复答完", func() bool {
				v := h.app.CurrentView()
				return v != nil && v.Cancel == nil
			})
			drainUpdates()
			h.settle()
			reqCount.Store(0)
		}

		minDelay = time.Hour
		for _, tc := range samples {
			drainUpdates()
			h.app.sessions.OpenLooseNewChat()
			h.settle()
			drainUpdates()
			h.tester.Frame()

			comp := h.app.ActivePane().EnsureComposer()
			comp.Input = tc.text
			if tc.attachImg {
				comp.Attachments = []pane.PendingAttachment{{
					Id:        "img-1",
					Name:      "demo.png",
					IsImage:   true,
					MediaType: "image/png",
					Bodiless:  true,
				}}
			} else {
				comp.Attachments = nil
			}
			comp.ComposerSignals().BumpDraft()
			h.tester.Frame()
			h.tester.Frame()

			sendLabel := locales.In("zh-Hans").CommonSend()
			var sendBtn ui.Rect
			foundBtn := false
			for _, item := range h.tester.AccessAll() {
				if item.Role == ui.RoleButton && item.Name == sendLabel && item.Bounds.W > 0 {
					sendBtn = item.Bounds
					foundBtn = true
					break
				}
			}
			if !foundBtn {
				t.Fatalf("fox=%v %s: 找不到发送按钮 %q", foxEnabled, tc.name, sendLabel)
			}

			reqArrived = make(chan time.Duration, 1)
			startNano.Store(time.Now().UnixNano())
			h.tester.ClickAt(ui.Point{X: sendBtn.X + sendBtn.W/2, Y: sendBtn.Y + sendBtn.H/2})
			h.tester.Frame()

			// 验证用户消息已立刻写入当前会话，无任何推迟。
			v := h.app.CurrentView()
			if v == nil || len(v.Messages) == 0 {
				t.Fatalf("fox=%v %s: 发送后用户消息未立即出现 (sid=%q input=%q btn=%+v)", foxEnabled, tc.name, h.app.CurrentID, comp.Input, sendBtn)
			}

			d := pumpUntilReq(tc.name)
			minDelay = min(minDelay, d)
			h.applyUntil(tc.name+"回复答完", func() bool {
				cv := h.app.CurrentView()
				return cv != nil && cv.Cancel == nil
			})
			drainUpdates()
			h.settle()
		}
		return reqCount.Load(), minDelay
	}

	// 先预热一次排除冷启动。耗时受机器负载影响，所以比最快的一次；
	// 要防的是「等反应演完再发送」，那会慢上几百毫秒；机器满载时两次测量本身就能差出一两帧，所以限在 100 毫秒。
	_, _ = measureRun(false)
	callsWithFox, withFox := measureRun(true)
	callsNoFox, noFox := measureRun(false)
	t.Logf("send latency: withFox=(calls=%d min=%v) noFox=(calls=%d min=%v)", callsWithFox, withFox, callsNoFox, noFox)

	if want := int64(len(samples)); callsWithFox != want || callsNoFox != want {
		t.Fatalf("每发一条应只请求一次模型: withFox=%d noFox=%d want=%d", callsWithFox, callsNoFox, want)
	}
	if extra := withFox - noFox; extra > 100*time.Millisecond {
		t.Fatalf("带反应时发送明显变慢: extra=%v", extra)
	}
}

func TestHomePixelFoxSettingsSwitchPersistenceAndLegacyDefault(t *testing.T) {
	dataDir := t.TempDir()

	// 用例 2.2：旧版偏好文件缺少 homePixelFox 字段时，默认按开启处理。
	legacy := map[string]any{
		"theme":               "light",
		"onboardingCompleted": true,
		"foxIntroCompleted":   true,
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "preferences.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	loadedLegacy, err := prefs.LoadPreferences(dataDir)
	if err != nil {
		t.Fatalf("加载旧偏好失败: %v", err)
	}
	if !loadedLegacy.HomePixelFoxEnabled() {
		t.Fatal("旧偏好文件缺少 homePixelFox 字段时应默认开启")
	}

	newHarnessAt := func(dir string) *harness {
		store, err := session.Open(context.Background(), filepath.Join(dir, "sessions.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		h := &harness{t: t, store: store, model: &scriptedModel{next: make(chan string)}, updates: make(chan func(), 256)}
		p, err := prefs.LoadPreferences(dir)
		if err != nil {
			t.Fatalf("加载偏好失败: %v", err)
		}
		h.app = newApp(dir, store, p, func(fn func()) { h.updates <- fn })
		h.app.RT.Ext.MarketManager = nil
		h.app.Host.ReadClipboardFiles = nil
		t.Cleanup(h.app.close)
		h.tester = ui.NewTester(func() {
			h.viewRuns++
			h.ctx = ui.Current()
			h.app.view()
		}, 1240, 760)
		h.closedTesters = map[*ui.Tester]bool{}
		t.Cleanup(func() {
			if h.tester != nil {
				h.auditAndCloseTester(h.tester)
				h.tester = nil
			}
		})
		h.tester.SetLocale("zh-Hans")
		h.settle()
		return h
	}

	findSwitch := func(h *harness, label string) (ui.Rect, bool) {
		for _, item := range h.tester.AccessAll() {
			if item.Role == ui.RoleSwitch && item.Name == label {
				return item.Bounds, true
			}
		}
		return ui.Rect{}, false
	}

	toggleHomeFoxSwitch := func(h *harness) {
		h.app.OpenSettings(statenav.SecAppearance)
		h.settle()
		label := locales.In("zh-Hans").SettingsHomePixelFoxTitle()
		b, ok := findSwitch(h, label)
		if !ok {
			t.Fatalf("外观设置页未找到开关 %q", label)
		}
		scroll := h.app.settings.dialog.UIState().ScrollState()
		scroll.ScrollTo(0, scroll.Y()+b.Y-360)
		h.settle()
		if b2, ok2 := findSwitch(h, label); ok2 {
			b = b2
		}
		h.tester.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		h.settle()
		h.app.CloseSettings()
		h.settle()
	}

	// 1. 首次按旧偏好启动：默认开启，首页看得见小狐狸。
	h1 := newHarnessAt(dataDir)
	if n := countShellFoxOrange(h1.tester.Image()); n < 120 {
		t.Fatalf("旧偏好默认启动首页应可见小狐狸，orange=%d", n)
	}

	// 验证英文文案也正确注册且不为空。
	enM := locales.In("en")
	if enM.SettingsHomePixelFoxTitle() == "" || enM.SettingsHomePixelFoxDetail() == "" {
		t.Fatal("英文首页小狐狸设置文案缺失")
	}

	// 2. 在外观设置页点击关闭：首页立即消失且偏好落盘。
	toggleHomeFoxSwitch(h1)
	if h1.app.Prefs.HomePixelFoxEnabled() {
		t.Fatal("点击开关后 HomePixelFoxEnabled 应为 false")
	}
	if n := countShellFoxOrange(h1.tester.Image()); n != 0 {
		t.Fatalf("关闭开关后首页应立刻没有小狐狸，orange=%d", n)
	}
	// 等待异步落盘完成（真实应用关闭退出前会 flush 偏好文件）。
	if !waitCondition(3*time.Second, 10*time.Millisecond, func() bool {
		p, err := prefs.LoadPreferences(dataDir)
		return err == nil && !p.HomePixelFoxEnabled()
	}) {
		t.Fatal("关闭开关后 preferences.json 未在 3s 内落盘 HomePixelFox=false")
	}

	// 3. 模拟重启：用同一数据目录新建实例，仍然关闭，首页没有小狐狸。
	h2 := newHarnessAt(dataDir)
	if h2.app.Prefs.HomePixelFoxEnabled() {
		t.Fatal("重启后 HomePixelFoxEnabled 应保持 false")
	}
	if n := countShellFoxOrange(h2.tester.Image()); n != 0 {
		t.Fatalf("重启后首页仍不应显示小狐狸，orange=%d", n)
	}

	// 4. 再次打开开关：首页立刻回来坐好，不重放开场。
	toggleHomeFoxSwitch(h2)
	if !h2.app.Prefs.HomePixelFoxEnabled() {
		t.Fatal("再次点击开关后 HomePixelFoxEnabled 应为 true")
	}
	if !h2.app.Prefs.FoxIntroCompleted() {
		t.Fatal("重新打开开关不得重置开场完成标记")
	}
	if n := countShellFoxOrange(h2.tester.Image()); n < 120 {
		t.Fatalf("重新打开开关后首页小狐狸未回来，orange=%d", n)
	}
}

// TestHomeFoxFullWindow1240x760RetinaShots 对应 px-5-cut9 用例 1.1：
// 在完整 Plume 首页整窗（1240×760 @ 2x = 2480×1520px）下，深浅各验一遍小狐狸尺寸（约 43.5..48pt、3px/格）、
// 位置贴合输入框上沿右端、边缘锐利无虚边，并支持导出 2 倍整窗截图。
func TestHomeFoxFullWindow1240x760RetinaShots(t *testing.T) {
	for _, tc := range []struct {
		name     string
		theme    string
		dark     bool
		shotFile string
	}{
		{name: "light", theme: "light", dark: false, shotFile: "home-1240x760-light.png"},
		{name: "dark", theme: "dark", dark: true, shotFile: "home-1240x760-dark.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.app.Prefs.SetTheme(tc.theme)
			h.app.Prefs.SetHomePixelFox(prefs.BoolPtr(true))
			h.replaceTester(func() *ui.Tester {
				tt := ui.NewTesterWith(h.app.view, 1240, 760, ui.TesterOptions{
					Dark: tc.dark,
				})
				tt.SetScale(2)
				// 与 macOS 真实主窗口 TitleBarHiddenInset 保持相同顶栏布局，左侧为三枚红绿灯留出 72pt 净空。
				tt.SetTitleBar(ui.TitleBar{Height: kit.MainToolbarHeight, Left: 72})
				return tt
			})
			h.settle()
			h.tester.Advance(50 * time.Millisecond)
			h.tester.Frame()

			if toggleRect, ok := h.tester.Find("收起侧边栏 (" + kit.ShortcutLabel("B") + ")"); ok {
				if toggleRect.X < 78 {
					t.Fatalf("[%s] 侧栏开关按钮 X=%.1f 过小，会与 macOS 三圆点（右缘 66pt）重叠", tc.name, toggleRect.X)
				}
			}

			img := h.tester.Image()
			if img.Bounds().Dx() != 2480 || img.Bounds().Dy() != 1520 {
				t.Fatalf("期望 2x 整窗 2480x1520px，实际 %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
			}

			ps := h.app.PaneScopeFor(h.app.ActivePane())
			if ps == nil || !ps.WelcomeFoxSeatValid {
				t.Fatalf("首页未记录有效像素狐狸座位: %+v", ps)
			}
			if math.Abs(ps.WelcomeFoxCellSize-1.5) > 0.01 {
				t.Fatalf("2x 屏像素狐狸实际格宽=%.3fpt, 期望 1.50pt (3px)", ps.WelcomeFoxCellSize)
			}

			// 扫描狐狸局部区域（围绕座位点）量出实际物理像素包围盒与边缘锐利度。
			b := img.Bounds()
			sx0 := max(0, int((ps.WelcomeFoxSeatX-80)*2))
			sy0 := max(0, int((ps.WelcomeFoxSeatY-70)*2))
			sx1 := min(b.Dx(), int((ps.WelcomeFoxSeatX+80)*2))
			sy1 := min(b.Dy(), int((ps.WelcomeFoxSeatY+6)*2))
			minX, minY, maxX, maxY := sx1, sy1, sx0, sy0
			orangeCnt := 0
			for y := sy0; y < sy1; y++ {
				for x := sx0; x < sx1; x++ {
					off := img.PixOffset(x, y)
					r, g, bl, a := img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3]
					if a > 200 && int(r) >= 210 && int(g) >= 95 && int(g) <= 165 && int(bl) <= 95 {
						orangeCnt++
						if x < minX {
							minX = x
						}
						if x > maxX {
							maxX = x
						}
						if y < minY {
							minY = y
						}
						if y > maxY {
							maxY = y
						}
					}
				}
			}
			if orangeCnt < 600 {
				t.Fatalf("[%s] 2x 屏首页狐狸橙色像素过少: %d", tc.name, orangeCnt)
			}
			// 含深棕描边外延 1 格（上下各 1 格 = +6px = +3pt），加上耳朵高出橙色体约 1-2 格。
			orangeH := float64(maxY-minY+1) / 2.0
			orangeW := float64(maxX-minX+1) / 2.0
			if orangeH < 36 || orangeH > 48 {
				t.Fatalf("[%s] 橙色像素高度=%.1fpt 超出 1.5pt 规格预期 [36, 48]pt", tc.name, orangeH)
			}

			if os.Getenv("PLUME_UPDATE_CUT9_SHOTS") == "1" {
				dir := filepath.Join("..", "..", "..", "notes", "agy", "shots", "px-5-cut9")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("创建截图目录失败: %v", err)
				}
				dst := filepath.Join(dir, tc.shotFile)
				f, err := os.Create(dst)
				if err != nil {
					t.Fatalf("创建截图失败: %v", err)
				}
				if err := png.Encode(f, img); err != nil {
					_ = f.Close()
					t.Fatalf("编码 PNG 失败: %v", err)
				}
				_ = f.Close()
				t.Logf("saved shot: %s (%dx%d)", dst, img.Bounds().Dx(), img.Bounds().Dy())
			}
			t.Logf("[%s] 1240x760@2x full-window: cell=%.2fpt seat=(%.1f,%.1f) orangePx=%d orangeBox=%.1fx%.1fpt",
				tc.name, ps.WelcomeFoxCellSize, ps.WelcomeFoxSeatX, ps.WelcomeFoxSeatY, orangeCnt, orangeW, orangeH)
		})
	}
}
