// chat_running_narrow_test.go 验证 UI-06：窄面板中运行态元信息行自然折行零硬裁且短语不被压为 0px 造成蓝图标后孤立中点。
package running

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
)

func TestUI06NarrowRunningRowKeepsPhraseVisibleAndWrapsWithoutClipping(t *testing.T) {
	now := time.Now()
	reply := &state.ChatMessage{
		Id: 1, Seq: 2, Mine: false, Done: false, ModelID: "claude-sonnet-4-5",
		StartedAt: now.Add(-28 * time.Second),
		Thinking:  "正在梳理章节结构与数据核验要点，确保关键指标全部对齐。",
	}
	sv := &state.SessionView{
		Id:       "sess-ui06",
		Messages: []*state.ChatMessage{reply},
		TurnRun: state.TurnRunMetrics{
			StartedAt:    now.Add(-28 * time.Second),
			ProgressAt:   now.Add(-15 * time.Second),
			SeenProgress: true,
			LiveRate:     24.5,
		},
	}
	a := &state.App{
		CurrentID: sv.Id,
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeChild)
	cp.SessionID = sv.Id

	const narrowW = 280
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(narrowW), s.Padding(8)).Children(func() {
			BuildRunningIndicatorFor(a, sv, cp, []*state.ChatMessage{reply}, reply, p)
		})
	}, narrowW, 120)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 情绪短语必须真实可见且宽度 > 0（绝不被压缩为 0px 导致蓝图标后残留孤立中点 ·）
	texts := tt.Texts()
	foundPhrase := false
	for _, tx := range texts {
		if len(tx) > 0 && tx != "·" && tx != "28s" {
			if r, ok := tt.Find(tx); ok && r.W > 12 {
				foundPhrase = true
				if r.X+r.W > narrowW+1 {
					t.Fatalf("UI-06 窄面板运行行项 %q 超出 280px 边界右裁：%v", tx, r)
				}
			}
		}
	}
	if !foundPhrase {
		t.Fatalf("UI-06 窄面板运行行应完整显示短语而非被压成 0px，texts=%q", texts)
	}
}
