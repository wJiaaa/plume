// welcome_fox_send_and_toggle_test.go 验证首页发送 8 类反应从头演到尾并贴着输入框、提前收尾与立即消失、设置开关即时显隐与减弱动态效果静态表情切换。
package composer

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/mascot/pixelfox"
)

// sendFromHome 在首页发出 text 并切到对话页，返回承载演出的运行态。
func (h *welcomeFoxHarness) sendFromHome(t *testing.T, text string, attachImg bool) *welcomeFoxRuntime {
	t.Helper()
	submitted := 0
	h.host.SubmitComposer = func(_ string, _ bool, setText func(string)) {
		submitted++
		comp := h.cp.EnsureComposer()
		comp.Attachments = nil
		comp.Input = ""
		if setText != nil {
			setText("")
		}
		h.modeSig.Set(2)
	}
	comp := h.cp.EnsureComposer()
	comp.Input = text
	if attachImg {
		comp.Attachments = []state.PendingAttachment{{Id: "img-1", Name: "shot.png", IsImage: true}}
	}
	h.app.Signals.Notify(kit.DomainComposer)
	h.tt.Frame()

	v := newView(h.app, h.host)
	v.submitComposerForPane(v.composerBinding(h.cp), nil, false)
	if submitted != 1 {
		t.Fatalf("应立即调用 SubmitComposer，got=%d", submitted)
	}
	rt := welcomeFoxRuntimeFor(h.app, h.cp)
	if rt == nil || !rt.farewellActiveSig.Peek() {
		t.Fatal("发送后狐狸应立刻开始演出")
	}
	return rt
}

// step 推进一帧（Tester.Frame 自带一个刷新周期的时间）。
func (h *welcomeFoxHarness) step() { h.tt.Frame() }

func (h *welcomeFoxHarness) orange() (image.Rectangle, int) {
	return findFoxOrangeBounds(h.tt.Image(), ui.Rect{W: 1180, H: 760}, 1)
}

// maxShowFrames 是推进到演出上限所需的帧数，超过即视为卡住。
const maxShowFrames = int(pixelfox.SendShowMaxSec)*60 + 10

func TestWelcomeFoxSendPlaysEightReactionsInFullOnTheInputEdge(t *testing.T) {
	longText := strings.Repeat("请帮我梳理这份包含系统架构、并发边界、回滚策略与验收指标的长篇技术设计方案。", 24)
	cases := []struct {
		name      string
		text      string
		attachImg bool
		wantKind  pixelfox.SendCategory
	}{
		{"praise", "谢谢，太棒了", false, pixelfox.SendKindPraise},
		{"error", "报错了 panic: nil", false, pixelfox.SendKindError},
		{"question", "这是什么？", false, pixelfox.SendKindQuestion},
		{"code", "func sum(a, b int) int {\n\treturn a + b\n}", false, pixelfox.SendKindCode},
		{"long", longText, false, pixelfox.SendKindLong},
		{"attachment", "", true, pixelfox.SendKindAttachment},
		{"short", "嗯", false, pixelfox.SendKindShort},
		{"other", "帮我写个脚本", false, pixelfox.SendKindOther},
	}

	seenActions := map[string]pixelfox.SendCategory{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{width: 1180, height: 760})
			rt := h.sendFromHome(t, tc.text, tc.attachImg)
			if rt.farewellCategory != tc.wantKind {
				t.Fatalf("分类错误: got=%q want=%q", rt.farewellCategory, tc.wantKind)
			}
			if prev, dup := seenActions[rt.farewellAction]; dup {
				t.Fatalf("类别 %s 与 %s 首选动作撞车: %q", tc.wantKind, prev, rt.farewellAction)
			}
			seenActions[rt.farewellAction] = tc.wantKind

			var acts []string
			reactT := 0.0
			rideFrames := 0
			for i := 0; rt.farewellActiveSig.Peek(); i++ {
				if i > maxShowFrames {
					t.Fatalf("演出没有按时结束，停在 %v", acts)
				}
				h.step()
				act, at := rt.ctrl.Action()
				if act == "" {
					continue
				}
				if len(acts) == 0 || acts[len(acts)-1] != act {
					acts = append(acts, act)
				}
				if act == rt.farewellAction {
					reactT = at
				}
				// 下落阶段双脚不离地，用画面核对它和正在飞的输入框贴在一起。
				if len(acts) == 1 && at < 0.22 {
					rideFrames++
					box, n := h.orange()
					if card := h.cardRect(); n < 60 || math.Abs(float64(box.Max.Y)-float64(card.Y)) > 4 {
						t.Fatalf("第 %d 帧狐狸离开了输入框: 狐狸底 %d 输入框顶 %.1f 像素 %d", i, box.Max.Y, card.Y, n)
					}
				}
			}
			if rideFrames < 3 {
				t.Fatalf("下落阶段只核对到 %d 帧", rideFrames)
			}
			if len(acts) != 3 || acts[1] != rt.farewellAction {
				t.Fatalf("演出顺序 %v，应为下落、%s、钻走", acts, rt.farewellAction)
			}
			if reactT < 1.9 {
				t.Fatalf("%s 只演了 %.2fs", rt.farewellAction, reactT)
			}
			if _, n := h.orange(); n != 0 {
				t.Fatalf("演完后对话页残留狐狸像素: %d", n)
			}
		})
	}
}

func TestWelcomeFoxSendShowEndsEarly(t *testing.T) {
	setup := func(t *testing.T) (*welcomeFoxHarness, *welcomeFoxRuntime) {
		h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{width: 1180, height: 760})
		// 两个会话共用同一窗格，用于演出途中切走。
		h.app.Views = map[string]*state.SessionView{"a": {Id: "a"}, "b": {Id: "b"}}
		h.cp.SessionID, h.app.CurrentID = "a", "a"
		rt := h.sendFromHome(t, "谢谢", false)
		for range 60 {
			h.step()
		}
		if act, _ := rt.ctrl.Action(); act != rt.farewellAction {
			t.Fatalf("约 1 秒时应正在演 %q，实际 %q", rt.farewellAction, act)
		}
		return h, rt
	}
	leaves := func(t *testing.T, h *welcomeFoxHarness, rt *welcomeFoxRuntime) {
		t.Helper()
		for i := 0; rt.farewellActiveSig.Peek(); i++ {
			if i > 110 {
				act, at := rt.ctrl.Action()
				t.Fatalf("提前收尾没有完成，停在 %q %.2fs", act, at)
			}
			h.step()
			if act, _ := rt.ctrl.Action(); act == rt.farewellAction {
				t.Fatal("收尾后又回到原来的反应")
			}
		}
		for range 30 {
			h.step()
		}
		if _, n := h.orange(); n != 0 {
			t.Fatalf("离开后又出现狐狸像素: %d", n)
		}
	}

	t.Run("接着打字", func(t *testing.T) {
		h, rt := setup(t)
		card := h.cardRect()
		h.tt.ClickAt(ui.Point{X: card.X + 60, Y: card.Y + 24})
		h.step()
		if act, _ := rt.ctrl.Action(); act != rt.farewellAction {
			t.Fatalf("只点输入框不打字不应打断反应，实际 %q", act)
		}
		h.tt.Type("再补一句")
		h.step()
		if got := h.cp.EnsureComposer().Input; got != "再补一句" {
			t.Fatalf("演出期间打字应正常进入输入框，实际 %q", got)
		}
		leaves(t, h, rt)
	})
	t.Run("再发一条", func(t *testing.T) {
		h, rt := setup(t)
		h.host.SubmitComposer = func(string, bool, func(string)) {}
		h.cp.EnsureComposer().Input = "第二条"
		v := newView(h.app, h.host)
		v.submitComposerForPane(v.composerBinding(h.cp), nil, false)
		h.step()
		leaves(t, h, rt)
	})
	t.Run("正文快碰到", func(t *testing.T) {
		h, rt := setup(t)
		h.app.Views["a"].TranscriptViewport.ContentBottomY = h.cardRect().Y - 40
		h.step()
		leaves(t, h, rt)
	})
	t.Run("切走会话", func(t *testing.T) {
		h, rt := setup(t)
		h.cp.SessionID, h.app.CurrentID = "b", "b"
		h.app.Signals.Notify(kit.DomainChat)
		h.step()
		if rt.farewellActiveSig.Peek() {
			t.Fatal("切走会话后应立即结束")
		}
		if _, n := h.orange(); n != 0 {
			t.Fatalf("切走会话的第一帧仍有狐狸像素: %d", n)
		}
	})
	t.Run("关掉开关", func(t *testing.T) {
		h, rt := setup(t)
		h.app.Prefs.HomePixelFox = state.BoolPtr(false)
		h.app.SyncSettingsSignals()
		h.app.Signals.Notify(kit.DomainSettings)
		h.step()
		if _, n := h.orange(); rt.farewellActiveSig.Peek() || n != 0 {
			t.Fatalf("关掉开关后应立即消失，像素 %d", n)
		}
	})
}

func TestWelcomeFoxToggleImmediateHideNoGapAndReopenWithoutIntro(t *testing.T) {
	h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{width: 1180, height: 760})
	cardBefore := h.cardRect()
	imgOn := h.tt.Image()
	_, orangeBefore := findFoxOrangeBounds(imgOn, ui.Rect{W: 1180, H: 760}, 1)
	if orangeBefore < 120 {
		t.Fatalf("默认开启时首页应显示小狐狸，orange=%d", orangeBefore)
	}

	// 1. 关掉开关：立即消失，输入框位置不变（不留空位）。
	h.app.Prefs.HomePixelFox = state.BoolPtr(false)
	h.app.SyncSettingsSignals()
	h.app.Signals.Notify(kit.DomainSettings)
	h.tt.Frame()
	h.tt.Frame()

	imgOff := h.tt.Image()
	_, orangeOff := findFoxOrangeBounds(imgOff, ui.Rect{W: 1180, H: 760}, 1)
	if orangeOff != 0 {
		t.Fatalf("关闭开关后狐狸未立即消失，orange=%d", orangeOff)
	}
	cardOff := h.cardRect()
	if cardOff.Y != cardBefore.Y || cardOff.H != cardBefore.H {
		t.Fatalf("关闭狐狸不应影响输入框位置或高度: before=%+v after=%+v", cardBefore, cardOff)
	}

	// 2. 再打开开关：直接稳坐原位，不触发开场重播。
	h.app.Prefs.FoxIntroCompleted = true
	h.app.Prefs.HomePixelFox = state.BoolPtr(true)
	h.app.SyncSettingsSignals()
	h.app.Signals.Notify(kit.DomainSettings)
	h.tt.Frame()
	h.tt.Frame()

	imgBack := h.tt.Image()
	_, orangeBack := findFoxOrangeBounds(imgBack, ui.Rect{W: 1180, H: 760}, 1)
	if orangeBack < 120 {
		t.Fatalf("重新打开开关后狐狸未回到首页，orange=%d", orangeBack)
	}
	if ctrl := h.foxCtrl(); ctrl == nil || ctrl.Pose() != pixelfox.RestPose() {
		t.Fatalf("重新打开后应直接稳坐默认姿态，pose=%+v", ctrl.Pose())
	}
	if !h.app.Prefs.FoxIntroCompleted {
		t.Fatal("重新打开首页小狐狸开关不得重置开场完成标记")
	}
}

func TestWelcomeFoxReducedMotionNoContinuousFramesAndStaticExpressionSwap(t *testing.T) {
	h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{width: 1180, height: 760, reduced: true})
	ctrl := h.foxCtrl()
	if ctrl == nil || !ctrl.ReducedMotion() {
		t.Fatal("开启减弱动态效果后控制器应进入 ReducedMotion 状态")
	}
	restPose := ctrl.Pose()
	restImg := cloneRGBA(h.tt.Image())

	// 1. 静置 12 秒：零连续动画帧、不主动玩耍、画面纹丝不动。
	for i := 0; i < 60; i++ {
		h.tt.Advance(200 * time.Millisecond)
		h.tt.Frame()
		if ctrl.NeedsContinuousFrame() {
			t.Fatalf("减弱动态效果下静置第 %d 步不应请求连续帧", i)
		}
		if act, _ := ctrl.Action(); act != "" {
			t.Fatalf("减弱动态效果下不应主动播放小动作 %q", act)
		}
		if ctrl.Pose() != restPose {
			t.Fatalf("减弱动态效果下静坐姿态发生漂移: got=%+v want=%+v", ctrl.Pose(), restPose)
		}
	}
	if diffRGBA(restImg, h.tt.Image()) != 0 {
		t.Fatal("减弱动态效果下静置 12 秒画面不应产生任何像素波动")
	}

	// 2. 发送消息：不启动连续动画帧，立即静态切换表情，保持到看得清的时长后直接退出。
	h.host.SubmitComposer = func(_ string, _ bool, setText func(string)) {
		comp := h.cp.EnsureComposer()
		comp.Input = ""
		if setText != nil {
			setText("")
		}
		h.modeSig.Set(2)
	}
	comp := h.cp.EnsureComposer()
	comp.Input = "谢谢，太棒了"
	h.app.Signals.Notify(kit.DomainComposer)
	h.tt.Frame()

	v := newView(h.app, h.host)
	v.submitComposerForPane(v.composerBinding(h.cp), nil, false)
	h.tt.Frame()

	if ctrl.NeedsContinuousFrame() {
		t.Fatal("减弱动态效果下发送反应不应请求连续动画帧")
	}
	swappedPose := ctrl.Pose()
	if swappedPose == restPose {
		t.Fatalf("减弱动态效果下发送反应必须切换到反应表情，got=%+v", swappedPose)
	}
	if _, _, fh := ctrl.Pos(); fh != 0 {
		t.Fatalf("减弱动态效果下发送反应不应有过程跳跃高度: fh=%v", fh)
	}
	// 1 秒内表情保持静止，没有过程动画帧。
	for range 8 {
		h.tt.Advance(100 * time.Millisecond)
		h.tt.Frame()
		if ctrl.Pose() != swappedPose {
			t.Fatalf("减弱动态效果下表情展示期间不应出现过程动画帧变化: got=%+v want=%+v", ctrl.Pose(), swappedPose)
		}
	}
	// 到点后直接撤掉，不残留。
	for range 8 {
		h.tt.Advance(100 * time.Millisecond)
		h.tt.Frame()
	}
	if rt := welcomeFoxRuntimeFor(h.app, h.cp); rt != nil && rt.farewellActiveSig.Peek() {
		t.Fatal("减弱动态效果下到点后应撤掉狐狸")
	}
	if _, n := h.orange(); n != 0 {
		t.Fatalf("减弱动态效果下结束后残留狐狸像素: %d", n)
	}
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func diffRGBA(a, b *image.RGBA) int {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return -1
	}
	n := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			n++
		}
	}
	return n
}
