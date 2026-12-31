// labels_test.go 验证 nativeui.Labels 的中性英文默认兜底与自定义中文注入渲染。
package nativeui

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/engines/nativeui/quiz"
)

func TestLabelsWithDefaultsNeutralEnglish(t *testing.T) {
	got := (Labels{}).withDefaults()
	checks := map[string]string{
		"Streaming":         got.Streaming,
		"Sent":              got.Sent,
		"Send":              got.Send,
		"EmptyTable":        got.EmptyTable,
		"SelectEmpty":       got.SelectEmpty,
		"On":                got.On,
		"Off":               got.Off,
		"NodeError":         got.NodeError,
		"ViewSource":        got.ViewSource,
		"FallbackTruncated": got.FallbackTruncated,
		"ChartFallback":     got.ChartFallback,
	}
	for name, val := range checks {
		if strings.TrimSpace(val) == "" {
			t.Fatalf("Labels.withDefaults().%s should not be empty", name)
		}
		for _, r := range val {
			if r >= 0x3000 && r <= 0x9FFF || r >= 0xFF00 && r <= 0xFFEF {
				t.Fatalf("Labels.withDefaults().%s contains CJK/fullwidth rune %q in %q", name, r, val)
			}
		}
	}
	if got.ChartFallback != "Chart" {
		t.Fatalf("ChartFallback default = %q, want %q", got.ChartFallback, "Chart")
	}
	if gotAria := chartAriaLabel("Revenue", "Mon 12", ""); gotAria != "Revenue, Mon 12" {
		t.Fatalf("chartAriaLabel with title+readout = %q, want %q", gotAria, "Revenue, Mon 12")
	}
	if gotAria := chartAriaLabel("", "", ""); gotAria != "Chart" {
		t.Fatalf("chartAriaLabel empty fallback = %q, want %q", gotAria, "Chart")
	}
	if gotAria := chartAriaLabel("", "", "统计图表"); gotAria != "统计图表" {
		t.Fatalf("chartAriaLabel custom fallback = %q, want %q", gotAria, "统计图表")
	}

	// 校验子包 quiz / figure 全部默认兜底均为非空中性英文，杜绝硬编码中文回流。
	ql := (quiz.Labels{}).WithDefaults()
	dl := (quiz.DeckLabels{}).WithDefaults()
	diagL := (figure.DiagramLabels{}).WithDefaults()
	wl := (figure.WeatherLabels{}).WithDefaults()
	subChecks := map[string]string{
		"quiz.True":       ql.True,
		"quiz.False":      ql.False,
		"quiz.Multiple":   ql.Multiple,
		"quiz.Confirm":    ql.Confirm,
		"quiz.Correct":    ql.Correct,
		"quiz.Wrong":      ql.Wrong,
		"quiz.Partial":    ql.Partial,
		"quiz.Unscored":   ql.Unscored,
		"quiz.Progress":   ql.Progress,
		"quiz.Submit":     ql.Submit,
		"quiz.Score":      ql.Score,
		"quiz.Points":     ql.Points,
		"quiz.Summary":    ql.Summary,
		"quiz.Retry":      ql.Retry,
		"quiz.Joiner":     ql.Joiner,
		"deck.Hint":       dl.Hint,
		"deck.Known":      dl.Known,
		"deck.Unknown":    dl.Unknown,
		"deck.Position":   dl.Position,
		"deck.Summary":    dl.Summary,
		"deck.Practice":   dl.Practice,
		"deck.Restart":    dl.Restart,
		"deck.Remaining":  dl.Remaining,
		"diagram.Hint":    diagL.Hint,
		"diagram.Back":    diagL.Back,
		"diagram.Next":    diagL.Next,
		"diagram.Restart": diagL.Restart,
		"weather.Feels":   wl.Feels,
		"weather.Low":     wl.Low,
		"weather.Humid":   wl.Humid,
		"weather.Hours":   wl.Hours,
		"weather.NoHours": wl.NoHours,
	}
	for i := 1; i < len(wl.Skies); i++ {
		subChecks[fmt.Sprintf("weather.Skies[%d]", i)] = wl.Skies[i]
	}
	for name, val := range subChecks {
		if strings.TrimSpace(val) == "" {
			t.Fatalf("%s default should not be empty", name)
		}
		for _, r := range val {
			if r >= 0x3000 && r <= 0x9FFF || r >= 0xFF00 && r <= 0xFFEF {
				t.Fatalf("%s contains CJK/fullwidth rune %q in %q", name, r, val)
			}
		}
	}
}

func TestNativeUIDefaultEnglishAndCustomLabelsHeadless(t *testing.T) {
	uiSrc := `<Stack gap="8">
  <Table columns='["Col"]' rows='[]' />
  <Chart kind="pie" x="name" y="val" data='[{"name":"A","val":10},{"name":"B","val":20}]' />
  <Button id="bare-send" send="go" />
</Stack>`
	emptySelectSrc := `<Select name="pick" options='[]' />`

	var manyLines strings.Builder
	for i := 0; i < 205; i++ {
		fmt.Fprintf(&manyLines, "line %d\n", i+1)
	}
	fallbackSrc := manyLines.String() + `<Button onclick="alert(1)">x</Button>`

	// 1. 未注入 Labels（含 zh-Hans 语种环境）均渲染中性英文兜底，零中文硬编码残留。
	t.Run("default_english_without_labels", func(t *testing.T) {
		st := NewBlockState()
		selState := NewBlockState()
		sentCount := 0
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				RenderStreamingPlaceholder("lbl-en-stream", Labels{}, true)
				if diag, err := Render(emptySelectSrc, selState, RenderOptions{
					Key:           "lbl-en-sel",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
				}); err != nil || diag != nil {
					t.Fatalf("select render failed: err=%v diag=%+v", err, diag)
				}
				if diag, err := Render(uiSrc, st, RenderOptions{
					Key:           "lbl-en-main",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
					OnSend: func(_, _ string) bool {
						sentCount++
						return true
					},
				}); err != nil || diag != nil {
					t.Fatalf("render failed: err=%v diag=%+v", err, diag)
				}
			})
		}, 720, 900)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		for _, want := range []string{
			"Building interface…",
			"No data",
			"Select an option",
			"Send",
		} {
			if !tt.HasText(want) {
				t.Fatalf("默认英文兜底缺失 %q，实际=%q", want, tt.Texts())
			}
		}

		hasChartAria := false
		for _, n := range tt.AccessAll() {
			if n.Name == "Chart" {
				hasChartAria = true
			}
			if n.Name == "图表" {
				t.Fatalf("未注入 Labels 时图表无障碍名不应回退为中文 '图表'")
			}
		}
		if !hasChartAria {
			t.Fatalf("未注入 Labels 时无标题无读数饼图应使用默认英文无障碍名 'Chart'")
		}

		clickByText(t, tt, "Send")
		tt.Frame()
		if sentCount != 1 || !tt.HasText("Sent") {
			t.Fatalf("点击默认 Send 按钮后应显示 'Sent'：sentCount=%d texts=%q", sentCount, tt.Texts())
		}
		assertCleanReactive(t, tt)

		fbTT := ui.NewTester(func() {
			RenderFallback("lbl-en-fb", fallbackSrc, RenderOptions{})
		}, 720, 600)
		defer fbTT.Close()
		fbTT.SetLocale("zh-Hans")
		fbTT.Frame()
		for _, want := range []string{
			"This part could not be drawn",
			"(Showing first 200 lines; expand source below to view the rest)",
			"View source",
		} {
			if !fbTT.HasText(want) {
				t.Fatalf("降级视图默认英文兜底缺失 %q，实际=%q", want, fbTT.Texts())
			}
		}
		assertCleanReactive(t, fbTT)
	})

	// 2. 注入自定义中文 Labels 时正确渲染全部注入文案（含 ChartFallback）。
	t.Run("injected_chinese_labels", func(t *testing.T) {
		custom := Labels{
			Streaming:         "正在生成卡片…",
			Sent:              "已提交",
			Send:              "立即发送",
			EmptyTable:        "暂无表格数据",
			SelectEmpty:       "请选择一项",
			On:                "开",
			Off:               "关",
			NodeError:         "自定义失败提示",
			ViewSource:        "展开源码",
			FallbackTruncated: "（仅展示前 {limit} 行）",
			ChartFallback:     "统计图表",
		}
		st := NewBlockState()
		selState := NewBlockState()
		sentCount := 0
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				RenderStreamingPlaceholder("lbl-zh-stream", custom, true)
				if diag, err := Render(emptySelectSrc, selState, RenderOptions{
					Key:           "lbl-zh-sel",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
					Labels:        custom,
				}); err != nil || diag != nil {
					t.Fatalf("select render failed: err=%v diag=%+v", err, diag)
				}
				if diag, err := Render(uiSrc, st, RenderOptions{
					Key:           "lbl-zh-main",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
					Labels:        custom,
					OnSend: func(_, _ string) bool {
						sentCount++
						return true
					},
				}); err != nil || diag != nil {
					t.Fatalf("render failed: err=%v diag=%+v", err, diag)
				}
			})
		}, 720, 900)
		defer tt.Close()
		tt.Frame()

		for _, want := range []string{
			"正在生成卡片…",
			"暂无表格数据",
			"请选择一项",
			"立即发送",
		} {
			if !tt.HasText(want) {
				t.Fatalf("注入中文 Labels 缺失 %q，实际=%q", want, tt.Texts())
			}
		}

		hasCustomChartAria := false
		for _, n := range tt.AccessAll() {
			if n.Name == "统计图表" {
				hasCustomChartAria = true
				break
			}
		}
		if !hasCustomChartAria {
			t.Fatalf("注入 ChartFallback='统计图表' 后无障碍树未命中")
		}

		clickByText(t, tt, "立即发送")
		tt.Frame()
		if sentCount != 1 || !tt.HasText("已提交") {
			t.Fatalf("点击注入按钮后应显示 '已提交'：sentCount=%d texts=%q", sentCount, tt.Texts())
		}
		assertCleanReactive(t, tt)

		fbTT := ui.NewTester(func() {
			RenderFallback("lbl-zh-fb", fallbackSrc, RenderOptions{Labels: custom})
		}, 720, 600)
		defer fbTT.Close()
		fbTT.Frame()
		for _, want := range []string{
			"自定义失败提示",
			"（仅展示前 200 行）",
			"展开源码",
		} {
			if !fbTT.HasText(want) {
				t.Fatalf("降级视图注入中文 Labels 缺失 %q，实际=%q", want, fbTT.Texts())
			}
		}
		assertCleanReactive(t, fbTT)
	})
}
