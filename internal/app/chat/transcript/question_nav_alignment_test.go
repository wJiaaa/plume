// question_nav_alignment_test.go 真渲染验证左右严格对称留白、窄留白自动隐藏 QuestionNav 与宽留白下刻痕左对齐零压字。
package transcript

import (
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func absByteDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func scanNonBgSpanX(img *image.RGBA, bg s.Color, x0, x1, y0, y1, tol int) (firstX, lastX int) {
	bd := img.Bounds()
	x0, y0 = max(bd.Min.X, x0), max(bd.Min.Y, y0)
	x1, y1 = min(bd.Max.X, x1), min(bd.Max.Y, y1)
	firstX, lastX = -1, -1
	for x := x0; x < x1; x++ {
		for y := y0; y < y1; y++ {
			px := img.RGBAAt(x, y)
			if absByteDiff(px.R, bg.R) > tol || absByteDiff(px.G, bg.G) > tol || absByteDiff(px.B, bg.B) > tol {
				if firstX < 0 {
					firstX = x
				}
				lastX = x
				break
			}
		}
	}
	return firstX, lastX
}

func makeQuestionNavTestMessages(rounds int) []*statetranscript.ChatMessage {
	msgs := make([]*statetranscript.ChatMessage, 0, rounds*2)
	for i := 1; i <= rounds; i++ {
		msgs = append(msgs,
			&statetranscript.ChatMessage{Id: i*2 - 1, Seq: i*2 - 2, Mine: true, Text: fmt.Sprintf("第 %d 轮提问", i), Done: true},
			&statetranscript.ChatMessage{Id: i * 2, Seq: i*2 - 1, Mine: false, Text: fmt.Sprintf("第 %d 轮回复正文起点核验", i), Done: true},
		)
	}
	return msgs
}

// TestQuestionNavNarrowWindowHideAndWideLeftAlignment 验证：
//  1. 窄窗/中窄窗（左留白 < 48px）下自动隐藏 QuestionNav，同时消息流与底部输入框严格左右对称齐平；
//  2. 宽裕窗口（左留白 >= 48px）下 QuestionNav 显示于 Left=12px，未悬停时静息刻痕默认可见（当前轮 12dp、其余轮 6dp），
//     悬停时远端 6dp 短刻痕与 24dp 悬停主刻痕均左对齐于 18px 且零压字。
func TestQuestionNavNarrowWindowHideAndWideLeftAlignment(t *testing.T) {
	cases := []struct {
		name        string
		width       float32
		wideChat    bool
		wantColLeft float32
		wantVisible bool
	}{
		{
			name:        "narrow-420-hidden",
			width:       420,
			wantColLeft: 24,
			wantVisible: false,
		},
		{
			name:        "medium-600-hidden",
			width:       600,
			wantColLeft: 24,
			wantVisible: false,
		},
		{
			name:        "medium-widechat-800-hidden",
			width:       800,
			wideChat:    true,
			wantColLeft: 24,
			wantVisible: false,
		},
		{
			name:        "wide-860-visible",
			width:       860,
			wantColLeft: (860 - kit.ContentMaxWidth) / 2,
			wantVisible: true,
		},
		{
			name:        "wide-1100-visible",
			width:       1100,
			wantColLeft: (1100 - kit.ContentMaxWidth) / 2,
			wantVisible: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newWiringTestApp()
			a.Prefs.SetReduceMotion("on")
			a.Prefs.SetWideChat(tc.wideChat)
			a.CurrentID = "sess-qnav-align"
			a.ReplaceSessionList([]session.Summary{{ID: "sess-qnav-align", Title: "导航对齐", CWD: "/tmp/proj"}})
			a.Views["sess-qnav-align"] = &state.SessionView{
				Id:       "sess-qnav-align",
				Messages: makeQuestionNavTestMessages(5),
			}
			a.EnsurePanes()
			cp := a.PrimaryPane()
			cp.SessionID = "sess-qnav-align"
			cp.StageW = tc.width

			host := &Host{Deps: Deps{Composer: &composer.Host{Tools: &chattools.Host{}}}}
			p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
			p.Reduced = true

			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(p))
				BuildChatPaneFor(a, host, cp)
			}, tc.width, 640)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			advanceFrames(tt, 6, 16*time.Millisecond)

			replyRect, ok := tt.Find("第 5 轮回复正文起点核验")
			if !ok {
				t.Fatalf("未找到回复正文，texts=%q", tt.Texts())
			}
			if math.Abs(float64(replyRect.X-tc.wantColLeft)) > 2 {
				t.Fatalf("回复正文左缘不符：got=%.1f want=%.1f", replyRect.X, tc.wantColLeft)
			}

			// 校验底部输入框与消息流严格左右对称且同轴齐平。
			compRect := cp.EnsureComposer().ComposerHandle.Bounds()
			rightGap := tc.width - (compRect.X + compRect.W)
			if math.Abs(float64(compRect.X-tc.wantColLeft)) > 1.5 || math.Abs(float64(rightGap-tc.wantColLeft)) > 1.5 {
				t.Fatalf("输入框与消息流应严格左右对称于 %.1f：comp=(X=%.1f rightGap=%.1f rect=%+v)",
					tc.wantColLeft, compRect.X, rightGap, compRect)
			}

			msgs := locales.In("zh-Hans")
			navInfo, navVisible := tt.AccessByRole(ui.RoleGroup, msgs.ChatQuestionNavLabel())
			if navVisible != tc.wantVisible {
				t.Fatalf("QuestionNav 可见性不符：got=%v want=%v（bounds=%+v）", navVisible, tc.wantVisible, navInfo.Bounds)
			}
			if !tc.wantVisible {
				assertCleanReactive(t, tt)
				return
			}

			if math.Abs(float64(navInfo.Bounds.X-12)) > 1 || math.Abs(float64(navInfo.Bounds.W-28)) > 1 {
				t.Fatalf("宽窗下 QuestionNav 应位于 X=12、W=28，实际 %+v", navInfo.Bounds)
			}
			mark1, ok := tt.Find(msgs.ChatQuestionNavJump(1, "第 1 轮提问"))
			if !ok {
				t.Fatalf("未找到第 1 问刻痕")
			}
			mark5, ok := tt.Find(msgs.ChatQuestionNavJump(5, "第 5 轮提问"))
			if !ok {
				t.Fatalf("未找到第 5 问刻痕")
			}

			// 未悬停（静息态）下宽窗刻痕必须默认可见，不能靠鼠标移入才淡出。
			idleImg := tt.Image()
			activeIdx := a.TranscriptViewportFor(cp, a.Views["sess-qnav-align"]).QnavCenter
			if activeIdx < 0 || activeIdx >= 5 {
				t.Fatalf("未悬停时当前活跃轮索引异常：got=%d", activeIdx)
			}
			activeMark, ok := tt.Find(msgs.ChatQuestionNavJump(activeIdx+1, fmt.Sprintf("第 %d 轮提问", activeIdx+1)))
			if !ok {
				t.Fatalf("未找到当前活跃第 %d 问刻痕", activeIdx+1)
			}
			idleActiveL, idleActiveR := scanNonBgSpanX(idleImg, p.Shell, int(navInfo.Bounds.X), int(navInfo.Bounds.X+navInfo.Bounds.W), int(activeMark.Y)+1, int(activeMark.Y+activeMark.H)-1, 4)
			if idleActiveL < 0 || math.Abs(float64(idleActiveL-18)) > 1.5 {
				t.Fatalf("未悬停时当前轮 12dp 刻痕应默认可见且左对齐于 X=18，实际像素范围 [%d, %d]", idleActiveL, idleActiveR)
			}
			if idleActiveW := idleActiveR - idleActiveL + 1; idleActiveW < 11 || idleActiveW > 13 {
				t.Fatalf("未悬停时当前轮 12dp 刻痕宽度异常：got=%dpx（[%d,%d]）", idleActiveW, idleActiveL, idleActiveR)
			}
			inactiveMark := mark5
			if activeIdx == 4 {
				inactiveMark = mark1
			}
			idleShortL, idleShortR := scanNonBgSpanX(idleImg, p.Shell, int(navInfo.Bounds.X), int(navInfo.Bounds.X+navInfo.Bounds.W), int(inactiveMark.Y)+1, int(inactiveMark.Y+inactiveMark.H)-1, 4)
			if idleShortL < 0 || math.Abs(float64(idleShortL-18)) > 1.5 {
				t.Fatalf("未悬停时其余轮 6dp 短刻痕应默认可见且左对齐于 X=18，实际像素范围 [%d, %d]", idleShortL, idleShortR)
			}
			if idleShortW := idleShortR - idleShortL + 1; idleShortW < 5 || idleShortW > 8 {
				t.Fatalf("未悬停时其余轮 6dp 短刻痕宽度异常：got=%dpx（[%d,%d]）", idleShortW, idleShortL, idleShortR)
			}

			tt.MoveTo(mark1.Center())
			advanceFrames(tt, 4, 50*time.Millisecond)
			hovImg := tt.Image()

			shortL, shortR := scanNonBgSpanX(hovImg, p.Shell, int(navInfo.Bounds.X), int(navInfo.Bounds.X+navInfo.Bounds.W), int(mark5.Y)+1, int(mark5.Y+mark5.H)-1, 4)
			if shortL < 0 || math.Abs(float64(shortL-18)) > 1.5 {
				t.Fatalf("6dp 短刻痕应左对齐于 X=18，实际像素范围 [%d, %d]（可能被 ButtonBase 水平居中）", shortL, shortR)
			}
			if shortW := shortR - shortL + 1; shortW < 5 || shortW > 8 {
				t.Fatalf("6dp 短刻痕宽度异常：got=%dpx（[%d,%d]）", shortW, shortL, shortR)
			}

			hovL, hovR := scanNonBgSpanX(hovImg, p.Shell, int(navInfo.Bounds.X), int(navInfo.Bounds.X+35), int(mark1.Y)+1, int(mark1.Y+mark1.H)-1, 18)
			if hovL < 0 || math.Abs(float64(hovL-18)) > 1.5 {
				t.Fatalf("24dp 悬停主刻痕应左对齐于 X=18，实际像素范围 [%d, %d]", hovL, hovR)
			}
			if barW := hovR - hovL + 1; barW < 22 || barW > 26 {
				t.Fatalf("24dp 悬停主刻痕宽度异常：got=%dpx（[%d,%d]）", barW, hovL, hovR)
			}
			if float32(hovR) >= replyRect.X-2 {
				t.Fatalf("24dp 悬停主刻痕右沿侵入正文：bar=[%d,%d] replyX=%.1f", hovL, hovR, replyRect.X)
			}
			assertCleanReactive(t, tt)
		})
	}
}

// TestQuestionNavAutoHidesWhenRightDockShrinksGutter 验证右侧停靠栏开关动态挤压/恢复主列净宽时，
// QuestionNav 按真实左留白自动隐藏与恢复，且消息流与输入框始终对称齐平。
func TestQuestionNavAutoHidesWhenRightDockShrinksGutter(t *testing.T) {
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("on")
	a.Prefs.SetWideChat(false)
	envPrefs := a.Prefs.EnvironmentCardPrefs()
	envPrefs.Open = false
	a.Prefs.SetEnvironmentCard(&envPrefs)
	a.CurrentID = "sess-qnav-dock"
	a.ReplaceSessionList([]session.Summary{{ID: "sess-qnav-dock", Title: "右停靠导航", CWD: "/tmp/proj"}})
	a.Views["sess-qnav-dock"] = &state.SessionView{
		Id:       "sess-qnav-dock",
		Messages: makeQuestionNavTestMessages(5),
	}

	const stageW float32 = 1000
	a.EnsurePanes()
	cp := pane.NewChatPane(pane.SecondaryID, pane.ModeFull)
	cp.SessionID = "sess-qnav-dock"
	cp.StageW = stageW
	a.Composer.Panes.Secondary = cp
	a.Composer.Panes.ActiveID = cp.ID

	host := &Host{Deps: Deps{
		Composer: &composer.Host{Tools: &chattools.Host{}},
		BuildEnvironmentCard: func(_ *state.SessionView, _ float32) {
			ui.Box().Key("mock-env-dock-card").Style(s.Width(s.Fill), s.Height(160))
		},
	},
	}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildChatPaneFor(a, host, cp)
	}, stageW, 640)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	msgs := locales.In("zh-Hans")
	// 1. 右停靠关闭：1000px 下左留白 120px >= 48px，显示 QuestionNav。
	if navInfo, ok := tt.AccessByRole(ui.RoleGroup, msgs.ChatQuestionNavLabel()); !ok || math.Abs(float64(navInfo.Bounds.X-12)) > 1 {
		t.Fatalf("右停靠关闭（左留白 120px）时应显示 QuestionNav 于 X=12：ok=%v bounds=%+v", ok, navInfo.Bounds)
	}

	// 2. 打开右停靠：主列缩至 708px（左留白 24px < 48px），自动隐藏 QuestionNav 且保持左右 24px 对称。
	envPrefs.Open = true
	a.Prefs.SetEnvironmentCard(&envPrefs)
	a.SyncStageNav()
	advanceFrames(tt, 6, 16*time.Millisecond)
	if !a.MainWindow().EnvCard.PeekDockedActive() {
		t.Fatalf("1000px 下打开环境卡应进入右侧停靠态")
	}
	if navInfo, ok := tt.AccessByRole(ui.RoleGroup, msgs.ChatQuestionNavLabel()); ok {
		t.Fatalf("右停靠压缩左留白至 24px 时应自动隐藏 QuestionNav，实际 %+v", navInfo.Bounds)
	}
	availW := stageW - a.MainWindow().EnvCard.DockLaneWidth()
	replyRect, ok := tt.Find("第 5 轮回复正文起点核验")
	if !ok || math.Abs(float64(replyRect.X-24)) > 2 {
		t.Fatalf("右停靠主列 %.0fpx 下消息流应保持左右对称 24px：ok=%v rect=%+v", availW, ok, replyRect)
	}
	compRect := cp.EnsureComposer().ComposerHandle.Bounds()
	wantPL, wantPR := kit.ChatColumnInsets(availW, a.ChatMaxWidth())
	assertRectAligned(t, "右停靠态底部输入框与消息流对称齐平", compRect, ui.Rect{X: wantPL, W: min(a.ChatMaxWidth(), availW-wantPL-wantPR)}, 1.5)

	// 3. 关闭右停靠：左留白恢复至 120px >= 48px，QuestionNav 干净恢复。
	envPrefs.Open = false
	a.Prefs.SetEnvironmentCard(&envPrefs)
	a.SyncStageNav()
	advanceFrames(tt, 6, 16*time.Millisecond)
	if navInfo, ok := tt.AccessByRole(ui.RoleGroup, msgs.ChatQuestionNavLabel()); !ok || math.Abs(float64(navInfo.Bounds.X-12)) > 1 {
		t.Fatalf("关闭右停靠恢复 120px 左留白后 QuestionNav 应重新显示于 X=12：ok=%v bounds=%+v", ok, navInfo.Bounds)
	}
	assertCleanReactive(t, tt)
}
