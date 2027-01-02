package pluginsurface

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestReplyActionPerMessageTargetAndActiveVisibility(t *testing.T) {
	var gotEvents []uischema.ActionEvent
	var gotSessions []string
	st := NewState(func(_, _, _, sid string, ev uischema.ActionEvent) error {
		gotSessions = append(gotSessions, sid)
		gotEvents = append(gotEvents, ev)
		return nil
	})
	attachTestGestureIssuer(st)

	makeReplySurf := func(rev uint64, activeTarget string) Surface {
		return Surface{
			Owner:      "com.plumeai.voice",
			Generation: "g1",
			SurfaceID:  "reply:tts",
			Revision:   rev,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				ID:            "voice-tts",
				Slot:          uischema.SlotReplyAction,
				Icon:          "volume-2",
				Tooltip:       "朗读回复",
				ReplyAction: &uischema.ReplyActionSpec{
					ActiveTarget:          activeTarget,
					ActiveIcon:            "pause",
					ActiveTooltip:         "暂停朗读",
					KeepVisibleWhenActive: true,
				},
			},
		}
	}

	st.SetSurfaces([]Surface{makeReplySurf(1, "seq:2")})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Children(func() {
			st.BuildReplyActionsForTarget("s1", "seq:1")
			st.BuildReplyActionsForTarget("s1", "seq:2")
		})
	}, 320, 120)
	defer tt.Close()
	tt.Frame()
	assertCleanReactive(t, tt)

	if st.HasActiveReplyActionForTarget("s1", "seq:1") {
		t.Fatal("seq:1 未激活时不应要求保持可见")
	}
	if !st.HasActiveReplyActionForTarget("s1", "seq:2") {
		t.Fatal("seq:2 命中 ActiveTarget 且 KeepVisibleWhenActive 时应返回 true")
	}

	if err := tt.Click("朗读回复"); err != nil {
		t.Fatalf("seq:1 应展示默认标签「朗读回复」并可点击: %v", err)
	}
	if err := tt.Click("暂停朗读"); err != nil {
		t.Fatalf("seq:2 命中 ActiveTarget 时应原位切换为「暂停朗读」并可点击: %v", err)
	}
	if len(gotEvents) != 2 {
		t.Fatalf("期望派发 2 次点击事件，got=%d", len(gotEvents))
	}
	if gotEvents[0].Target != "seq:1" || gotEvents[1].Target != "seq:2" {
		t.Fatalf("点击事件 Target 透传错误: got=[%q, %q]", gotEvents[0].Target, gotEvents[1].Target)
	}
	if len(gotSessions) != 2 || gotSessions[0] != "s1" || gotSessions[1] != "s1" {
		t.Fatalf("全局 reply_action 点击必须透传挂载窗格 sessionID: got=%v", gotSessions)
	}
	if gotEvents[0].GestureToken == "" || gotEvents[1].GestureToken == "" {
		t.Fatal("reply_action 点击必须携带宿主一次性手势令牌")
	}

	// 暂停态：ActiveTarget 仍指向 seq:2，ActiveIcon 回到 volume-2 且 KeepVisibleWhenActive=false，悬停展示「继续朗读」。
	st.SetSurfaces([]Surface{{
		Owner:      "com.plumeai.voice",
		Generation: "g1",
		SurfaceID:  "reply:tts",
		Revision:   2,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			ID:            "voice-tts",
			Slot:          uischema.SlotReplyAction,
			Icon:          "volume-2",
			Tooltip:       "朗读回复",
			ReplyAction: &uischema.ReplyActionSpec{
				ActiveTarget:          "seq:2",
				ActiveIcon:            "volume-2",
				ActiveTooltip:         "继续朗读",
				KeepVisibleWhenActive: false,
			},
		},
	}})
	tt.Frame()
	if st.HasActiveReplyActionForTarget("s1", "seq:2") {
		t.Fatal("暂停态 KeepVisibleWhenActive=false 不应强制常显底栏")
	}
	if err := tt.Click("继续朗读"); err != nil {
		t.Fatalf("暂停态目标消息应展示「继续朗读」并可点击续播: %v", err)
	}
	if len(gotEvents) != 3 || gotEvents[2].Target != "seq:2" || gotSessions[2] != "s1" {
		t.Fatalf("暂停态点击续播未透传目标与会话: events=%+v sessions=%v", gotEvents, gotSessions)
	}
}

func TestComposerControlModesMeterSpinnerAndZeroIdleFPS(t *testing.T) {
	var clicks int
	st := NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		clicks++
		if ev.GestureToken == "" {
			t.Error("composer_item 点击必须携带真实手势令牌")
		}
		return nil
	})
	attachTestGestureIssuer(st)

	makeVoiceSurf := func(rev uint64, mode uischema.ComposerControlMode, level float64, tip, hint string, disabled bool) Surface {
		return Surface{
			Owner:      "com.plumeai.voice",
			Generation: "g1",
			SurfaceID:  "composer:voice",
			Revision:   rev,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				ID:            "voice-input",
				Slot:          uischema.SlotComposerItem,
				Icon:          "mic",
				Tooltip:       tip,
				Disabled:      disabled,
				ComposerControl: &uischema.ComposerControlSpec{
					Placement:  uischema.ComposerPlacementTrailing,
					Mode:       mode,
					Tone:       uischema.ToneDanger,
					Level:      level,
					StatusHint: hint,
					Shortcut:   "Ctrl+M",
				},
			},
		}
	}

	st.SetSurfaces([]Surface{makeVoiceSurf(1, uischema.ComposerModeIcon, 0, "语音输入 ⌃M", "", false)})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Box().Style(s.Padding(48, 24)).Children(func() {
			st.BuildSlotForSession(uischema.SlotComposerItem, "s1")
		})
	}, 260, 140)
	defer tt.Close()
	tt.Frame()
	assertCleanReactive(t, tt)

	if err := tt.Click("语音输入 ⌃M"); err != nil {
		t.Fatalf("静息态应渲染「语音输入 ⌃M」图标按钮: %v", err)
	}
	if clicks != 1 {
		t.Fatalf("静息态点击应触发动作，clicks=%d", clicks)
	}

	// 切换至录音红圆动态声波态：应注册 30fps 节流定时器（非每帧空转）并可点击停止
	st.SetSurfaces([]Surface{makeVoiceSurf(2, uischema.ComposerModeMeterCircle, 0.72, "停止语音 ⌃M", "", false)})
	tt.Frame()
	if _, ok := tt.NextTimer(); !ok {
		t.Fatal("正常动效下录音波形态应通过 AnimationFrameRate 注册节流重绘定时器")
	}
	if err := tt.Click("停止语音 ⌃M"); err != nil {
		t.Fatalf("录音态应切换为「停止语音 ⌃M」红圆按钮: %v", err)
	}
	if clicks != 2 {
		t.Fatalf("录音态点击应触发停止动作，clicks=%d", clicks)
	}

	// 回归：模拟录音中每 55ms 推送音量刷新，导致鼠标按下(rev=2)与松手(rev=5)之间修订号递增，仍必须 100% 触发停止而非被吞掉！
	btn, ok := tt.Find("停止语音 ⌃M")
	if !ok {
		t.Fatal("应能定位录音红圆按钮几何位置")
	}
	center := ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2}
	tt.Press(center, 0)
	tt.Frame()
	st.SetSurfaces([]Surface{makeVoiceSurf(3, uischema.ComposerModeMeterCircle, 0.35, "停止语音 ⌃M", "", false)})
	tt.Frame()
	st.SetSurfaces([]Surface{makeVoiceSurf(4, uischema.ComposerModeMeterCircle, 0.90, "停止语音 ⌃M", "", false)})
	tt.Frame()
	st.SetSurfaces([]Surface{makeVoiceSurf(5, uischema.ComposerModeMeterCircle, 0.42, "停止语音 ⌃M", "", false)})
	tt.Frame()
	tt.Release(center)
	tt.Frame()
	if clicks != 3 {
		t.Fatalf("高频音量刷新期间按下到松手修订号递增不得吞掉停止点击，clicks=%d", clicks)
	}

	// 安全边界：按下在 meter_circle(rev=5)，松手前已切为 spinner(rev=6) 或 Disabled，必须被守卫拒绝，绝不误触发！
	tt.Press(center, 0)
	tt.Frame()
	st.SetSurfaces([]Surface{makeVoiceSurf(6, uischema.ComposerModeSpinner, 0, "正在完成...", "正在完成...", true)})
	tt.Frame()
	tt.Release(center)
	tt.Frame()
	if clicks != 3 {
		t.Fatalf("跨模式切换到 spinner/disabled 后不得误提交旧按压点击，clicks=%d", clicks)
	}

	// 切换至停止收尾转圈 + 「正在完成...」上方胶囊，且胶囊必须按 MaxContent 撑开，绝不坍缩成 28px 空白块
	if !tt.HasText("正在完成...") {
		t.Fatal("spinner 态带 StatusHint 时应渲染「正在完成...」提示胶囊")
	}
	if hintRect, ok := tt.Find("正在完成..."); !ok || hintRect.W < 44 {
		t.Fatalf("「正在完成...」提示胶囊文字宽度坍缩（不应被 28px 父按钮挤扁）: ok=%v rect=%+v", ok, hintRect)
	}

	// 减动效下应完全零定时器停钟
	tt.SetReduceMotion(true)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("减动效下 spinner 不应请求连续动画帧")
	}
	tt.SetReduceMotion(false)

	// 收尾完成恢复静息态：移开指针避免 Tooltip 悬停计时干扰，待旧节流定时器自然回收后稳态 0fps 且零定时器
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	st.SetSurfaces([]Surface{makeVoiceSurf(4, uischema.ComposerModeIcon, 0, "语音输入 ⌃M", "", false)})
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.HasText("正在完成...") {
		t.Fatal("恢复静息态后「正在完成...」胶囊应卸载")
	}
	if tt.FrameRequested() || tt.Animating() || tt.Timers() != 0 {
		t.Fatalf("恢复静息态后必须彻底停钟 0fps：requested=%v animating=%v timers=%d",
			tt.FrameRequested(), tt.Animating(), tt.Timers())
	}
	framesSettled := tt.Stats().Frames
	tt.Advance(300 * time.Millisecond)
	if tt.Stats().Frames != framesSettled {
		t.Fatalf("静息态推进 300ms 不应产生额外重绘帧: before=%d after=%d", framesSettled, tt.Stats().Frames)
	}
	assertCleanReactive(t, tt)
}

func TestComposerControlDangerCircleUsesWhiteBarsInLightAndDark(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pal := testPalette(tc.dark)
			bg, fg := composerControlCircleColor(pal, uischema.ToneDanger)
			wantWhite := s.RGB(255, 255, 255)
			if fg != wantWhite {
				t.Fatalf("%s 主题录音红圆前景必须固定纯白，got=%+v want=%+v", tc.name, fg, wantWhite)
			}
			if bg == pal.Danger {
				t.Fatalf("%s 主题录音红圆底色应略压深保证纯白声波高对比，got=%+v", tc.name, bg)
			}
		})
	}
}
