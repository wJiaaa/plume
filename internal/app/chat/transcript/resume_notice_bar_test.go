// resume_notice_bar_test.go 验证对话尾槽停滞/中止恢复行展示与后台子任务抑制：
//  1. 异常停滞（StopReasonStalled）以极淡无描边琥珀柔底呈现说明 + 纯字动作按钮（「继续」「重新生成」），零孤立「·」；
//  2. 存在活跃后台子智能体（hasBgWork=true）时双重抑制 StopReasonStalled 误报，零残余告警与标点；
//  3. 用户主动停止（StopReasonAborted）呈现零外框极简暂停行，兼顾明暗主题、窄宽换行与中英文热切换。
package transcript

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestResumeNoticeBarActionsAndBgWorkSuppression(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#3b82f6"), 0.5)
		stalledMsg := &statetranscript.ChatMessage{Id: 10, Seq: 1, Mine: false, Done: true, Text: "已整理初步结果。"}
		sv := &state.SessionView{
			Id:       "s-q4",
			LastStop: &session.TurnStop{Reason: session.StopReasonStalled, Error: "智能体在重复操作中停滞，已主动停止"},
			Messages: []*statetranscript.ChatMessage{
				{Id: 9, Seq: 0, Mine: true, Done: true, Text: "请排查全部模块"},
				stalledMsg,
			},
		}
		a := &state.App{CurrentID: "s-q4", Views: map[string]*state.SessionView{"s-q4": sv}}
		cp := a.EnsurePanes().Primary
		cp.SessionID = "s-q4"

		continuedSID := ""
		v := newView(a, &Host{Deps: Deps{
			ContinueSession: func(sid string) { continuedSID = sid },
		},
		})

		// 1. 无后台子智能体时：NoticeBar 渲染告警说明 + 明确文字按钮「继续」「重试」，彻底清除孤立「·」。
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
				v.buildTranscriptTailFor(sv, cp, sv.Messages, stalledMsg, false, true)
			})
		}, 680, 140)
		tt.Frame()
		tt.Frame()

		m := locales.In("")
		for _, want := range []string{"智能体在重复操作中停滞，已主动停止", m.ChatContinue(), m.RetryConfirmButton()} {
			if !tt.HasText(want) {
				t.Fatalf("[dark=%v] 停滞 NoticeBar 缺少预期文本 %q，画面=%q", dark, want, tt.Texts())
			}
		}
		for _, txt := range tt.Texts() {
			if strings.TrimSpace(txt) == "·" {
				t.Fatalf("[dark=%v] 停滞恢复行绝不应残留孤立分隔符「·」，画面=%q", dark, tt.Texts())
			}
		}
		if err := tt.Click(m.ChatContinue()); err != nil {
			t.Fatalf("[dark=%v] 点击「继续」文字按钮失败: %v", dark, err)
		}
		if continuedSID != "s-q4" {
			t.Fatalf("[dark=%v] 点击「继续」应回调 ContinueSession(\"s-q4\")，got=%q", dark, continuedSID)
		}
		if err := tt.Click(m.RetryConfirmButton()); err != nil {
			t.Fatalf("[dark=%v] 点击「重试」文字按钮失败: %v", dark, err)
		}
		if a.MainWindow().Confirms.PeekRetry() == nil {
			t.Fatalf("[dark=%v] 点击「重试」应打开重试确认弹窗", dark)
		}
		assertCleanReactive(t, tt)

		// 2. 存在活跃运行中的子智能体（hasBgWork=true）时：抑制误报 StopReasonStalled，零残留文本。
		a.CloseRetryConfirmation(a.MainWindow())
		a.ReplaceSessionList([]session.Summary{{ID: "child-run", ParentSessionID: "s-q4", Owner: "plume.subagents"}})
		a.Views["child-run"] = &state.SessionView{Id: "child-run", Cancel: func() {}}
		ttBg := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
				v.buildTranscriptTailFor(sv, cp, sv.Messages, stalledMsg, false, true)
			})
		}, 680, 140)
		ttBg.Frame()
		if ttBg.HasText("智能体在重复操作中停滞，已主动停止") || len(ttBg.Texts()) != 0 {
			t.Fatalf("[dark=%v] 存在活跃子智能体等待回传时不应误渲染停滞 NoticeBar，画面=%q", dark, ttBg.Texts())
		}
		assertCleanReactive(t, ttBg)

		// 3. 用户主动停止（StopReasonAborted）：呈现中性停机提示条 + 明确「继续」按钮，零孤立「·」。
		delete(a.Views, "child-run")
		a.ReplaceSessionList(nil)
		sv.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
		ttAbort := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
				v.buildTranscriptTailFor(sv, cp, sv.Messages, stalledMsg, false, true)
			})
		}, 680, 140)
		ttAbort.Frame()
		if !ttAbort.HasText(m.ResumeStoppedUser()) || !ttAbort.HasText(m.ChatContinue()) {
			t.Fatalf("[dark=%v] 用户停止 NoticeBar 缺少说明或「继续」按钮，画面=%q", dark, ttAbort.Texts())
		}
		if pausedRect, ok := ttAbort.Find(m.ResumeStoppedUser()); ok {
			if contRect, ok2 := ttAbort.Find(m.ChatContinue()); ok2 {
				if gap := contRect.X - (pausedRect.X + pausedRect.W); gap > 80 {
					t.Fatalf("[dark=%v] 暂停提示条文案与「继续」按钮间距过大（未收紧内容宽）: gap=%.1f paused=%+v cont=%+v", dark, gap, pausedRect, contRect)
				}
			}
		}
		for _, txt := range ttAbort.Texts() {
			if strings.TrimSpace(txt) == "·" {
				t.Fatalf("[dark=%v] 用户停止行不应残留孤立「·」，画面=%q", dark, ttAbort.Texts())
			}
		}
		assertCleanReactive(t, ttAbort)
	}
}

func TestDiagnosticExportActionOnErrorAndFailureCard(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#3b82f6"), 0.5)
		m := locales.In("")

		// 1. 停滞/错误停机 NoticeBar 展示「导出诊断包」按钮并正确回调会话 ID。
		stalledMsg := &statetranscript.ChatMessage{Id: 21, Seq: 1, Mine: false, Done: true, Text: "部分回复"}
		sv := &state.SessionView{
			Id:       "s-err",
			LastStop: &session.TurnStop{Reason: session.StopReasonError, Error: "upstream 502"},
			Messages: []*statetranscript.ChatMessage{
				{Id: 20, Seq: 0, Mine: true, Done: true, Text: "执行任务"},
				stalledMsg,
			},
		}
		a := &state.App{CurrentID: "s-err", Views: map[string]*state.SessionView{"s-err": sv}}
		cp := a.EnsurePanes().Primary
		cp.SessionID = "s-err"

		exportedSID := ""
		v := newView(a, &Host{Deps: Deps{
			ContinueSession:         func(string) {},
			ExportSessionDiagnostic: func(sid string) { exportedSID = sid },
		},
		})
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
				v.buildTranscriptTailFor(sv, cp, sv.Messages, stalledMsg, false, true)
			})
		}, 760, 140)
		tt.Frame()
		tt.Frame()
		if !tt.HasText(m.ChatExportDiagnostic()) {
			t.Fatalf("[dark=%v] 错误提示条缺少「导出诊断包」按钮，画面=%q", dark, tt.Texts())
		}
		if err := tt.Click(m.ChatExportDiagnostic()); err != nil {
			t.Fatalf("[dark=%v] 点击「导出诊断包」按钮失败: %v", dark, err)
		}
		if exportedSID != "s-err" {
			t.Fatalf("[dark=%v] 期望回调 ExportSessionDiagnostic(%q)，got=%q", dark, "s-err", exportedSID)
		}
		assertCleanReactive(t, tt)

		// 2. 用户主动暂停（StopReasonAborted）不附加故障诊断按钮，保持轻量。
		sv.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
		ttAbort := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
				v.buildTranscriptTailFor(sv, cp, sv.Messages, stalledMsg, false, true)
			})
		}, 760, 140)
		ttAbort.Frame()
		if ttAbort.HasText(m.ChatExportDiagnostic()) {
			t.Fatalf("[dark=%v] 用户主动暂停提示条不应显示诊断包按钮，画面=%q", dark, ttAbort.Texts())
		}
		assertCleanReactive(t, ttAbort)
	}
}

func TestResumeRowFramelessPausedLayoutAndNarrowWrap(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#3b82f6"), 0.5)
		pausedMsg := &statetranscript.ChatMessage{Id: 31, Seq: 1, Mine: false, Done: true, Stopped: true, Text: "已排查到一部分结果。"}
		sv := &state.SessionView{
			Id:       "s-pause",
			LastStop: &session.TurnStop{Reason: session.StopReasonAborted},
			Messages: []*statetranscript.ChatMessage{
				{Id: 30, Seq: 0, Mine: true, Done: true, Text: "继续分析"},
				pausedMsg,
			},
		}
		a := &state.App{CurrentID: "s-pause", Views: map[string]*state.SessionView{"s-pause": sv}}
		cp := a.EnsurePanes().Primary
		cp.SessionID = "s-pause"

		continuedSID := ""
		v := newView(a, &Host{Deps: Deps{
			ContinueSession: func(sid string) { continuedSID = sid },
		},
		})

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
				v.buildTranscriptTailFor(sv, cp, sv.Messages, pausedMsg, false, true)
			})
		}, 680, 120)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		tt.Frame()

		zh := locales.In("zh-Hans")
		pausedRect, okP := tt.Find(zh.ResumeStoppedUser())
		contRect, okC := tt.Find(zh.ChatContinue())
		retryRect, okR := tt.Find(zh.RetryConfirmButton())
		if !okP || !okC || !okR {
			t.Fatalf("[dark=%v] 暂停行缺少预期文案，ok=(%v,%v,%v) texts=%q", dark, okP, okC, okR, tt.Texts())
		}
		if math.Abs(float64(pausedRect.Y-contRect.Y)) > 6 || math.Abs(float64(contRect.Y-retryRect.Y)) > 6 {
			t.Fatalf("[dark=%v] 暂停文案与动作按钮应在同一水平基线对齐: paused=%+v cont=%+v retry=%+v", dark, pausedRect, contRect, retryRect)
		}
		if pausedRect.X+pausedRect.W >= contRect.X || contRect.X+contRect.W >= retryRect.X {
			t.Fatalf("[dark=%v] 暂停行元素不应重叠: paused=%+v cont=%+v retry=%+v", dark, pausedRect, contRect, retryRect)
		}
		if gap := contRect.X - (pausedRect.X + pausedRect.W); gap < 8 || gap > 48 {
			t.Fatalf("[dark=%v] 暂停文案与「继续」视觉间距应在克制区间 [8,48] 内，got=%.1f", dark, gap)
		}
		// 用户主动暂停采用零外框布局：文案上方 4px 与行尾右侧背景像素须与 Shell 画布一致，无灰底外框；
		// 双竖微标与竖分隔线须与「已暂停」字形实际墨迹垂直居中对齐（偏差 <= 1px）。
		img := tt.Image()
		shellRGBA := color.RGBA{R: p.Shell.R, G: p.Shell.G, B: p.Shell.B, A: p.Shell.A}
		sampleAbove := img.RGBAAt(int(pausedRect.X), max(0, int(pausedRect.Y)-4))
		sampleAfter := img.RGBAAt(int(retryRect.X+retryRect.W)+24, int(retryRect.Y+retryRect.H/2))
		if sampleAbove != shellRGBA || sampleAfter != shellRGBA {
			t.Fatalf("[dark=%v] 主动暂停行不应绘制灰底外框: shell=%v above=%v after=%v", dark, shellRGBA, sampleAbove, sampleAfter)
		}
		markCenter, okMark := resumeInkCenterY(img, shellRGBA, int(pausedRect.X)-16, int(pausedRect.X)-2)
		txtCenter, okTxt := resumeInkCenterY(img, shellRGBA, int(pausedRect.X), int(pausedRect.X+pausedRect.W))
		sepCenter, okSep := resumeInkCenterY(img, shellRGBA, int(pausedRect.X+pausedRect.W)+2, int(contRect.X)-2)
		if !okMark || !okTxt || !okSep {
			t.Fatalf("[dark=%v] 暂停行墨迹采样失败: mark=%v txt=%v sep=%v", dark, okMark, okTxt, okSep)
		}
		if math.Abs(markCenter-txtCenter) > 1.0 || math.Abs(sepCenter-txtCenter) > 1.0 {
			t.Fatalf("[dark=%v] 双竖微标/竖线与「已暂停」字形垂直未居中: mark=%.2f txt=%.2f sep=%.2f", dark, markCenter, txtCenter, sepCenter)
		}
		if err := tt.Click(zh.ChatContinue()); err != nil || continuedSID != "s-pause" {
			t.Fatalf("[dark=%v] 点击「继续」失败: err=%v sid=%q", dark, err, continuedSID)
		}
		if err := tt.Click(zh.RetryConfirmButton()); err != nil || a.MainWindow().Confirms.PeekRetry() == nil {
			t.Fatalf("[dark=%v] 点击「重新生成」失败: err=%v retry=%v", dark, err, a.MainWindow().Confirms.PeekRetry())
		}

		// 中英文热切换校验：切至英文后文案与纯字按钮原地更新且不触发未追踪告警。
		a.CloseRetryConfirmation(a.MainWindow())
		tt.SetLocale("en")
		tt.Frame()
		en := locales.In("en")
		for _, want := range []string{en.ResumeStoppedUser(), en.ChatContinue(), en.RetryConfirmButton()} {
			if !tt.HasText(want) {
				t.Fatalf("[dark=%v] 切英文后暂停行未更新 %q，画面=%q", dark, want, tt.Texts())
			}
		}
		assertCleanReactive(t, tt)
		tt.Close()

		// 窄宽容器下长告警说明 + 三个纯字动作应自然换行且不溢出 320px 视口。
		sv.LastStop = &session.TurnStop{
			Reason: session.StopReasonStalled,
			Error:  "智能体在重复操作中停滞，已主动停止；你可以先查看上方工具输出再决定继续或重新生成",
		}
		vNarrow := newView(a, &Host{Deps: Deps{
			ContinueSession:         func(string) {},
			ExportSessionDiagnostic: func(string) {},
		},
		})
		ttNarrow := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
				vNarrow.buildTranscriptTailFor(sv, cp, sv.Messages, pausedMsg, false, true)
			})
		}, 320, 180)
		ttNarrow.SetLocale("zh-Hans")
		ttNarrow.Frame()
		ttNarrow.Frame()
		ttNarrow.Frame()
		if contR, ok := ttNarrow.Find(zh.ChatContinue()); !ok || contR.X > 24 {
			t.Fatalf("[dark=%v] 窄宽换行后「继续」左侧不应残留竖分隔线推挤: ok=%v rect=%+v", dark, ok, contR)
		}
		for _, want := range []string{zh.ChatContinue(), zh.RetryConfirmButton(), zh.ChatExportDiagnostic()} {
			rect, ok := ttNarrow.Find(want)
			if !ok {
				t.Fatalf("[dark=%v] 窄宽告警行缺少动作 %q，画面=%q", dark, want, ttNarrow.Texts())
			}
			if rect.X+rect.W > 320.5 {
				t.Fatalf("[dark=%v] 窄宽告警行动作 %q 溢出 320px 视口: rect=%+v", dark, want, rect)
			}
		}
		assertCleanReactive(t, ttNarrow)
		ttNarrow.Close()
	}
}

func resumeInkCenterY(img *image.RGBA, bg color.RGBA, x0, x1 int) (float64, bool) {
	b := img.Bounds()
	minY, maxY := b.Max.Y, -1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := max(b.Min.X, x0); x < min(b.Max.X, x1); x++ {
			px := img.RGBAAt(x, y)
			dr := absChannelDiff(px.R, bg.R)
			dg := absChannelDiff(px.G, bg.G)
			db := absChannelDiff(px.B, bg.B)
			if max(dr, dg, db) > 10 {
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxY < minY {
		return 0, false
	}
	return float64(minY+maxY) / 2.0, true
}

func absChannelDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
