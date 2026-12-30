// welcome_fox_send_and_toggle_test.go 验证小狐狸设置开关即时显隐与减弱动态效果静态表情切换（逐帧发送反应与对话长演测试已移至 //go:build visual）。
package composer

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/prefs"
	"plume/internal/ui/atoms/mascot/pixelfox"
)

func (h *welcomeFoxHarness) orange() (image.Rectangle, int) {
	return findFoxOrangeBounds(h.tt.Image(), ui.Rect{W: 1180, H: 760}, 1)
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
	h.app.Prefs.SetHomePixelFox(prefs.BoolPtr(false))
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
	h.app.Prefs.SetHomePixelFox(prefs.BoolPtr(true))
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
