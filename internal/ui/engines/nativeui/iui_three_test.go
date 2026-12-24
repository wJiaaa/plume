// iui_three_test.go 覆盖审核遗留 3 项回归（Each 内 Calc 去重计数、流式新增 Tab 保活内容面板、do={} 去外层花括号）。
package nativeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestIUIEachCalcCountsByName(t *testing.T) {
	src := `<Card title="循环派生值">
  <Each items={range(1, 70)} as="it">
    <Calc doubled={it*2} tripled={it*3} tag={"#" + it} />
    <Text>{tag}:{doubled}:{tripled}</Text>
  </Each>
</Card>`
	roots, _, diags, err := ResolveLenient(src, nil, false)
	if err != nil {
		t.Fatalf("70 rows with 3 Calc vars each should count by name and succeed, err=%v diags=%v", err, diags)
	}
	if len(roots) != 1 || len(roots[0].Children) != 70 {
		t.Fatalf("expected 70 expanded rows, got %d", len(roots))
	}
}

func TestIUIStreamingTabsKeepActivePanelAlive(t *testing.T) {
	counts := map[string]int{}
	nodeBuildHook = func(kind, path string) {
		counts[kind+":"+path]++
	}
	defer func() { nodeBuildHook = nil }()

	srcSig := ui.NewSignal(`<Tabs id="t" default="a"><Tab id="a" label="页签A"><State v={3} /><Slider name="v" label="数值" min={0} max={10} /></Tab></Tabs>`)
	openSig := ui.NewSignal(true)
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
				RenderLive(srcSig.Get, openSig.Get, st, RenderOptions{
					Key:           "stream-tabs",
					PaneKey:       "pane-stream-tabs",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
				})
			})
		})
	}, 600, 320)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("页签A") || !tt.HasText("数值") {
		t.Fatalf("initial tab should render, texts=%q", tt.Texts())
	}
	clear(counts)

	// 流式新增第二个和第三个 Tab 时，当前激活页签里的滑杆不得重建。
	srcSig.Set(`<Tabs id="t" default="a"><Tab id="a" label="页签A"><State v={3} /><Slider name="v" label="数值" min={0} max={10} /></Tab><Tab id="b" label="页签B"><Text>内容B</Text></Tab></Tabs>`)
	tt.Frame()
	srcSig.Set(`<Tabs id="t" default="a"><Tab id="a" label="页签A"><State v={3} /><Slider name="v" label="数值" min={0} max={10} /></Tab><Tab id="b" label="页签B"><Text>内容B</Text></Tab><Tab id="c" label="页签C"><Text>内容C</Text></Tab></Tabs>`)
	tt.Frame()

	if !tt.HasText("页签B") || !tt.HasText("页签C") {
		t.Fatalf("new tabs should appear in tab bar, texts=%q", tt.Texts())
	}
	for k, n := range counts {
		if n > 0 {
			t.Fatalf("active tab panel node rebuilt %d times when streaming new tabs (%s)", n, k)
		}
	}
	// 切到页签 B，确认切换仍正常工作。
	tt.Click("页签B")
	tt.Frame()
	if !tt.HasText("内容B") {
		t.Fatalf("clicking new tab should switch panel, texts=%q", tt.Texts())
	}
}

func TestIUIDoBraceSyntaxExecutes(t *testing.T) {
	src := `<Card title="花括号动作">
  <State count={0} />
  <Text>计数：{count}</Text>
  <Button label="加一" do={count = count + 1} />
  <Button label="加二" do={count = count + 2; count = count + 0} />
</Card>`
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "do-brace",
				PaneKey:       "pane-do-brace",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 480, 240)
	defer tt.Close()

	tt.Frame()
	tt.Click("加一")
	tt.Frame()
	if got := formatAny(st.Value("count")); got != "1" || !tt.HasText("计数：1") {
		t.Fatalf("do={count = count + 1} failed: count=%s texts=%q", got, tt.Texts())
	}
	tt.Click("加二")
	tt.Frame()
	if got := formatAny(st.Value("count")); got != "3" || !tt.HasText("计数：3") {
		t.Fatalf("multi-statement do={...} failed: count=%s texts=%q", got, tt.Texts())
	}
}
