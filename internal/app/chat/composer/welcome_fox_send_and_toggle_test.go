// welcome_fox_send_and_toggle_test.go 验证首页发送 8 类反应贴着输入框演完并留在对话页、对话里接着发和正文挨近时的分寸、设置开关即时显隐与减弱动态效果静态表情切换。
package composer

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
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
	h.syncSignals()
	h.tt.Frame()

	v := newView(h.app, h.host)
	v.submitComposerForPane(v.composerBinding(h.cp), nil, false)
	if submitted != 1 {
		t.Fatalf("应立即调用 SubmitComposer，got=%d", submitted)
	}
	rt := welcomeFoxRuntimeFor(h.app, h.cp)
	if rt == nil || !rt.ctrl.SendShowActive() {
		t.Fatal("发送后狐狸应立刻开始演出")
	}
	return rt
}

// step 推进一帧（Tester.Frame 自带一个刷新周期的时间）。
func (h *welcomeFoxHarness) step() { h.tt.Frame() }

func (h *welcomeFoxHarness) orange() (image.Rectangle, int) {
	return findFoxOrangeBounds(h.tt.Image(), ui.Rect{W: 1180, H: 760}, 1)
}

// maxShowFrames 是下落、最长反应再走回座位所需的帧数，超过即视为卡住。
const maxShowFrames = 7*60 + 10

// waitSeated 推进到狐狸演完并坐回座位。
func (h *welcomeFoxHarness) waitSeated(t *testing.T, rt *welcomeFoxRuntime) {
	t.Helper()
	for i := 0; rt.ctrl.SendShowActive(); i++ {
		if i > maxShowFrames {
			act, at := rt.ctrl.Action()
			t.Fatalf("没有按时坐回去，停在 %q %.2fs", act, at)
		}
		h.step()
	}
}

// requireSeated 核对狐狸稳稳坐在对话页的输入框上，并且之后一直都在。
func (h *welcomeFoxHarness) requireSeated(t *testing.T) {
	t.Helper()
	for i := range 240 {
		h.step()
		box, n := h.orange()
		card := h.cardRect()
		if n < 60 {
			t.Fatalf("第 %d 帧狐狸不见了", i)
		}
		if float64(box.Max.Y) < float64(card.Y)-24 || float64(box.Min.Y) < float64(card.Y)-90 {
			t.Fatalf("第 %d 帧狐狸离开了座位: %v 输入框顶 %.1f", i, box, card.Y)
		}
	}
}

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

			var acts []string
			reactT := 0.0
			rideFrames := 0
			for i := 0; rt.ctrl.SendShowActive(); i++ {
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
				if len(acts) == 2 {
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
			if len(acts) != 2 {
				t.Fatalf("演出顺序 %v，应为下落、反应", acts)
			}
			if got := pixelfox.ClassifySend(pixelfox.SendInput{Text: tc.text, ImageCount: map[bool]int{true: 1}[tc.attachImg]}); got != tc.wantKind {
				t.Fatalf("分类错误: got=%q want=%q", got, tc.wantKind)
			}
			if prev, dup := seenActions[acts[1]]; dup {
				t.Fatalf("类别 %s 与 %s 首选动作撞车: %q", tc.wantKind, prev, acts[1])
			}
			seenActions[acts[1]] = tc.wantKind
			if reactT < 1.9 {
				t.Fatalf("%s 只演了 %.2fs", acts[1], reactT)
			}
			h.requireSeated(t)
		})
	}
}

func TestWelcomeFoxInConversation(t *testing.T) {
	setup := func(t *testing.T) (*welcomeFoxHarness, *welcomeFoxRuntime, string) {
		h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{width: 1180, height: 760})
		// 两个会话共用同一窗格，用于演出途中切走。
		h.app.Views = map[string]*state.SessionView{"a": {Id: "a"}, "b": {Id: "b"}}
		h.cp.SessionID, h.app.CurrentID = "a", "a"
		rt := h.sendFromHome(t, "谢谢", false)
		for range 60 {
			h.step()
		}
		act, _ := rt.ctrl.Action()
		if act == "" || act == "sendRide" {
			t.Fatalf("约 1 秒时应正在演反应，实际 %q", act)
		}
		return h, rt, act
	}
	sendAgain := func(h *welcomeFoxHarness, text string) {
		h.host.SubmitComposer = func(_ string, _ bool, setText func(string)) {
			h.cp.EnsureComposer().Input = ""
			if setText != nil {
				setText("")
			}
		}
		h.cp.EnsureComposer().Input = text
		h.syncSignals()
		v := newView(h.app, h.host)
		v.submitComposerForPane(v.composerBinding(h.cp), nil, false)
		h.step()
	}
	fits := func(h *welcomeFoxHarness, act string) bool {
		return pixelfox.ActionMaxLeftCells(act) <= 14
	}

	t.Run("接着打字时看向光标", func(t *testing.T) {
		h, rt, act := setup(t)
		card := h.cardRect()
		h.tt.ClickAt(ui.Point{X: card.X + 60, Y: card.Y + 24})
		h.step()
		if got, _ := rt.ctrl.Action(); got != act {
			t.Fatalf("只点输入框不打字不应打断反应，实际 %q", got)
		}
		h.tt.Type("再补一句")
		h.step()
		if got := h.cp.EnsureComposer().Input; got != "再补一句" {
			t.Fatalf("演出期间打字应正常进入输入框，实际 %q", got)
		}
		if got, _ := rt.ctrl.Action(); got == act {
			t.Fatal("开始打字后应停下反应看向光标")
		}
		h.waitSeated(t, rt)
		h.requireSeated(t)
	})
	t.Run("接着发还有反应", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.waitSeated(t, rt)
		sendAgain(h, "报错了")
		if act, _ := rt.ctrl.Action(); act != "error" {
			t.Fatalf("上方空着时应演完整反应，实际 %q", act)
		}
		h.waitSeated(t, rt)
		h.requireSeated(t)
	})
	t.Run("正文挨近时收小动作", func(t *testing.T) {
		h, rt, act := setup(t)
		h.app.Views["a"].TranscriptViewport.ContentBottomY = h.cardRect().Y - 40
		h.step()
		if got, _ := rt.ctrl.Action(); got == act {
			t.Fatal("正文挨近后应提前收起大反应")
		}
		h.waitSeated(t, rt)
		for _, text := range []string{"报错了", "这是什么？", "帮我写个脚本", "谢谢"} {
			sendAgain(h, text)
			got, _ := rt.ctrl.Action()
			if got == "" || !fits(h, got) {
				t.Fatalf("正文挨着时发 %q 应只做原地小动作，实际 %q", text, got)
			}
		}
		h.requireSeated(t)
	})
	t.Run("往上翻看时缩下去让出字", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.waitSeated(t, rt)
		top := func() int { r, _ := h.orange(); return r.Min.Y }
		seated, vp := top(), &h.app.Views["a"].TranscriptViewport
		vp.ContentBelowView = 200
		for range 30 {
			h.step()
		}
		ducked, n := h.orange()
		if down := ducked.Min.Y - seated; down < 14 || down > 30 || n < 60 {
			t.Fatalf("应缩下去 21pt 上下（耳朵自己会动几个像素）且仍露着脸，实际下移 %d，像素 %d", down, n)
		}
		if card := h.cardRect(); float32(ducked.Max.Y) > card.Y+1 {
			t.Fatalf("缩下去的身子不应画到输入框上: fox=%+v card=%+v", ducked, card)
		}
		vp.ContentBelowView = 0
		for range 30 {
			h.step()
		}
		if back := top(); max(back-seated, seated-back) > 2 {
			t.Fatalf("翻回底部应坐回原位，原来 %d，现在 %d", seated, back)
		}
	})
	t.Run("平时只做原地小动作", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.waitSeated(t, rt)
		played := 0
		for range 60 * 60 {
			h.step()
			if act, at := rt.ctrl.Action(); act != "" {
				if !fits(h, act) {
					t.Fatalf("对话里不应走开或掏大道具，实际 %q", act)
				}
				if at < 0.02 {
					played++
				}
			}
		}
		if played == 0 {
			t.Fatal("一分钟里应有小动作，不能一直呆坐")
		}
	})
	t.Run("切会话还在", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.cp.SessionID, h.app.CurrentID = "b", "b"
		h.syncSignals()
		h.waitSeated(t, rt)
		h.requireSeated(t)
	})
	t.Run("关掉开关立即消失", func(t *testing.T) {
		h, _, _ := setup(t)
		h.app.Prefs.SetHomePixelFox(state.BoolPtr(false))
		h.step()
		if _, n := h.orange(); n != 0 {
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
	h.app.Prefs.SetHomePixelFox(state.BoolPtr(false))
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
	h.app.Prefs.SetFoxIntroCompleted(true)
	h.app.Prefs.SetHomePixelFox(state.BoolPtr(true))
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
	if !h.app.Prefs.FoxIntroCompleted() {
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

	// 2. 发送消息：不启动连续动画帧，立即静态切换表情，保持到看得清的时长后坐好。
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
	h.syncSignals()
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
	// 到点后换回静坐，留在对话页。
	for range 12 {
		h.tt.Advance(100 * time.Millisecond)
		h.tt.Frame()
	}
	if ctrl.Pose() != restPose {
		t.Fatalf("减弱动态效果下到点后应坐好: got=%+v", ctrl.Pose())
	}
	if _, n := h.orange(); n < 60 {
		t.Fatalf("减弱动态效果下狐狸也应留在对话页，像素 %d", n)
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
