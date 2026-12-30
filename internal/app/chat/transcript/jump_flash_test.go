package transcript

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/ui/tokens/theme"
)

func TestJumpFlashHighlightsTargetBubbleOnceAndSettles(t *testing.T) {
	app := newWiringTestApp()
	cp := app.Composer.Panes.Primary
	cp.SessionID = "jump-flash"
	msg := &statetranscript.ChatMessage{Id: 42, Seq: 1, Mine: true, Text: "需要定位的历史提问", Done: true}
	sv := &state.SessionView{Id: cp.SessionID, Messages: []*statetranscript.ChatMessage{msg}}
	app.Views[sv.Id] = sv
	vp := app.TranscriptViewportFor(cp, sv)
	p := theme.Compute(false, theme.AccentBlue, 0)

	var tracker *viewport.JumpFlashTracker
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		tracker = viewport.NewJumpFlashTracker(vp)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
			newView(app, &Host{}).buildUserBubbleFor(sv, cp, msg,
				func() bool { return true }, func() bool { return false }, true, nil, nil, tracker,
				func() float32 { return 520 }, nil, nil)
		})
	}, 640, 220)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	baseline := append([]byte(nil), tt.Image().Pix...)
	vp.TriggerJumpFlash(msg.Id)
	tt.Advance(50 * time.Millisecond)
	flashing := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(baseline, flashing) {
		t.Fatal("触发跳转定位闪光后目标用户气泡应出现明显高亮光环")
	}

	tt.Advance(1000 * time.Millisecond)
	settled := append([]byte(nil), tt.Image().Pix...)
	if !bytes.Equal(baseline, settled) {
		t.Fatal("900ms 焦点闪光结束后像素应完全回落至初始静息态")
	}
	if vp.JumpFlashMsgID != msg.Id || vp.JumpFlashGen != 1 {
		t.Fatalf("视口闪光状态异常: id=%d gen=%d", vp.JumpFlashMsgID, vp.JumpFlashGen)
	}
	assertCleanReactive(t, tt)
}

func TestJumpPendingScrollTriggersJumpFlash(t *testing.T) {
	vp := &statetranscript.TranscriptViewport{PendingJumpMsgID: 19}
	items := []statetranscript.TranscriptItem{
		{Key: "u-19", Kind: statetranscript.ItemUser, Msg: &statetranscript.ChatMessage{Id: 19, Mine: true}},
	}
	viewport.ApplyWindowPendingScroll(vp, items, nil)
	if vp.PendingJumpMsgID != 0 {
		t.Fatalf("跨窗跳转后应清零 PendingJumpMsgID，实际 %d", vp.PendingJumpMsgID)
	}
	if vp.JumpFlashMsgID != 19 || vp.JumpFlashGen != 1 {
		t.Fatalf("跨窗跳转落地后应触发对应消息闪光，got id=%d gen=%d", vp.JumpFlashMsgID, vp.JumpFlashGen)
	}
}

func TestFileDropOverlayRendersRingIconsAndSettles(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildFileDropOverlay("test-drop-overlay")
		})
	}, 520, 320)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	early := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(420 * time.Millisecond)
	settled := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(early, settled) {
		t.Fatal("拖入遮罩光环与错峰图标在入场后应完成动画落位")
	}
	if len(tt.Texts()) == 0 {
		t.Fatal("拖入遮罩应渲染本地化提示文案")
	}
	assertCleanReactive(t, tt)
}
