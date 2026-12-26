// chat_message_footer_hover_test.go 验证主对话最后一轮单版本操作行改为悬停/聚焦显示且零跳动，
// 多版本（>=2）时照旧常驻显示版本切换器与操作行。
package transcript_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestReplyActionsHoverLastRoundAndMultiVersion(t *testing.T) {
	setup := func(multiVersion bool) (*ui.Tester, *state.SessionView, s.Color, locales.Messages) {
		dataDir := t.TempDir()
		ws := t.TempDir()
		mgr := filechanges.NewManager(dataDir)
		outFile := filepath.Join(ws, "note.txt")
		if err := os.WriteFile(outFile, []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		rel, bPtr, bStat, warn, err := mgr.CaptureBeforeToolWrite(outFile, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		afterSrc := "hello\n"
		if err := os.WriteFile(outFile, []byte(afterSrc), 0o644); err != nil {
			rel()
			t.Fatal(err)
		}
		changeRef := mgr.RecordAfterToolWrite("sess-hover", ws, outFile, bPtr, bStat, afterSrc, warn)
		rel()
		writeIn, _ := json.Marshal(map[string]any{"path": outFile, "content": afterSrc})

		view := &state.SessionView{
			Id: "sess-hover",
			Messages: []*state.ChatMessage{
				{Id: 1, Seq: 0, Mine: true, Text: "帮我建一个说明文件", Done: true},
				{Id: 2, Seq: 1, Done: true, ToolCalls: []*state.ToolCallEntry{{
					Id: "tc-1", Name: "write", Input: writeIn, Result: "ok", Done: true,
					DiffPath: outFile, DiffNew: afterSrc, DiffAdded: 1, Changes: changeRef,
				}}},
				{Id: 3, Seq: 2, Done: true, Text: "第一版回复内容。"},
			},
		}
		if multiVersion {
			view.SaveTurnVersionBeforeRetry(0)
			view.Messages = append(view.Messages[:2], &state.ChatMessage{
				Id: 4, Seq: 2, Done: true, Text: "第二版回复内容。",
			})
		}
		a := &state.App{
			DataDir:   dataDir,
			CurrentID: "sess-hover",
			Views:     map[string]*state.SessionView{"sess-hover": view},
			Sessions:  []session.Summary{{ID: "sess-hover", CWD: ws}},
			RT:        &state.Runtime{},
		}
		a.Prefs.SetReduceMotion("off")
		a.AgentRuntime.Workflow.FileChanges = mgr
		a.AgentRuntime.Workflow.EnsureInit()
		a.EnsurePanes()
		a.Composer.Panes.Primary.SessionID = "sess-hover"

		host := &chattranscript.Host{
			RetryLastTurnFor: func(string) {},
			Cards: &cards.Host{
				OpenReviewPanel:     func(string, string, string, string, string, filechanges.Summary) {},
				RequestDeliveryUndo: func(string, string, string, string, []string) {},
			},
		}
		p := kit.PlumePalette(false, theme.AccentBlue, 0.5)
		reduced := ui.NewSignal(false)
		tt := ui.NewTester(func() {
			theme.Bind(theme.NewResolver(func() theme.Target {
				return theme.Target{Dark: false, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reduced.Get()}
			}))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				chattranscript.BuildTranscript(a, host, view)
			})
		}, 900, 720)
		tt.SetLocale("zh-Hans")
		t.Cleanup(tt.Close)
		for range 6 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		return tt, view, p.Shell, locales.In("zh-Hans")
	}

	rectInk := func(tt *ui.Tester, bg s.Color, r ui.Rect) int {
		img := tt.Image()
		n := 0
		for y := int(r.Y) + 2; y < int(r.Y+r.H)-2; y++ {
			for x := int(r.X) + 2; x < int(r.X+r.W)-2; x++ {
				px := img.RGBAAt(x, y)
				n += max(absDelta(px.R, bg.R), absDelta(px.G, bg.G), absDelta(px.B, bg.B))
			}
		}
		return n
	}

	t.Run("single-version-hover-and-focus", func(t *testing.T) {
		tt, _, bg, m := setup(false)
		bodyRect, ok := tt.Find("第一版回复内容。")
		if !ok {
			t.Fatalf("找不到最后一轮回复正文，texts=%q", tt.Texts())
		}
		retryInfo, ok := tt.AccessByRole(ui.RoleButton, m.RetryConfirmButton())
		if !ok {
			t.Fatalf("找不到最后一轮重试按钮")
		}
		var copyRect ui.Rect
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleButton && acc.Name == m.CommonCopy() && acc.Bounds.Y > bodyRect.Y {
				copyRect = acc.Bounds
				break
			}
		}
		if copyRect.W == 0 {
			t.Fatalf("找不到最后一轮复制按钮")
		}
		delivBefore, ok := tt.Find(m.DeliveryCardTitle(1))
		if !ok {
			t.Fatalf("找不到正文下方的文件交付卡")
		}
		if !(bodyRect.Y < delivBefore.Y && delivBefore.Y < copyRect.Y) {
			t.Fatalf("纵向顺序必须严格为 正文 < 文件交付卡 < 操作行：bodyY=%.2f delivY=%.2f copyY=%.2f", bodyRect.Y, delivBefore.Y, copyRect.Y)
		}

		// 1. 未悬停时最后一轮操作行隐藏。
		if ink := rectInk(tt, bg, copyRect); ink != 0 {
			t.Fatalf("单版本最后一轮未悬停时复制按钮应隐藏，ink=%d", ink)
		}
		if ink := rectInk(tt, bg, retryInfo.Bounds); ink != 0 {
			t.Fatalf("单版本最后一轮未悬停时重试按钮应隐藏，ink=%d", ink)
		}

		// 2. 悬停正文后逐帧单调淡入显示，交付卡纵坐标始终不变。
		tt.MoveTo(bodyRect.Center())
		prev := 0
		for range 12 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			ink := rectInk(tt, bg, copyRect)
			if ink < prev {
				t.Fatalf("悬停淡入透明度应单调上升：%d→%d", prev, ink)
			}
			if cur, ok := tt.Find(m.DeliveryCardTitle(1)); !ok || cur.Y != delivBefore.Y {
				t.Fatalf("悬停显示操作行前后交付卡纵坐标不应变化：%.2f→%.2f ok=%v", delivBefore.Y, cur.Y, ok)
			}
			prev = ink
		}
		if prev == 0 || rectInk(tt, bg, retryInfo.Bounds) == 0 {
			t.Fatalf("悬停正文后复制与重试按钮均应可见：copyInk=%d retryInk=%d", prev, rectInk(tt, bg, retryInfo.Bounds))
		}

		// 2b. 指针沿 正文 → 文件交付卡 → 操作行 连续移动时，整回合悬停保持连贯不闪灭。
		for _, pt := range []ui.Point{delivBefore.Center(), copyRect.Center()} {
			tt.MoveTo(pt)
			for range 6 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			if ink := rectInk(tt, bg, copyRect); ink == 0 {
				t.Fatalf("指针移至 %+v 后操作行应保持可见，ink=%d", pt, ink)
			}
		}

		// 3. 移出鼠标后淡出回隐藏。
		tt.MoveTo(ui.Point{X: 10, Y: 10})
		for range 14 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		if ink := rectInk(tt, bg, copyRect); ink != 0 {
			t.Fatalf("移出鼠标后最后一轮操作行应隐藏，ink=%d", ink)
		}

		// 4. 键盘聚焦到重试按钮时操作行显示，移回失焦后隐藏。
		if err := tt.Focus(m.RetryConfirmButton()); err != nil {
			t.Fatalf("聚焦重试按钮失败：%v", err)
		}
		for range 14 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		if ink := rectInk(tt, bg, retryInfo.Bounds); ink == 0 {
			t.Fatalf("键盘聚焦重试按钮后操作行应可见")
		}
		if cur, ok := tt.Find(m.DeliveryCardTitle(1)); !ok || cur.Y != delivBefore.Y {
			t.Fatalf("键盘聚焦显示操作行前后下方交付卡纵坐标不应变化：%.2f→%.2f ok=%v", delivBefore.Y, cur.Y, ok)
		}
		assertCleanReactiveExt(t, tt)
	})

	t.Run("multi-version-stays-visible", func(t *testing.T) {
		tt, view, bg, m := setup(true)
		if active, total := view.TurnVersionInfo(0); active != 1 || total != 2 {
			t.Fatalf("多版本夹具状态异常：active=%d total=%d", active, total)
		}
		bodyRect, ok := tt.Find("第二版回复内容。")
		if !ok {
			t.Fatalf("找不到第二版回复正文，texts=%q", tt.Texts())
		}
		if !tt.HasText("2 / 2") {
			t.Fatalf("多版本时应常驻显示 2 / 2 版本切换器，texts=%q", tt.Texts())
		}
		var copyRect ui.Rect
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleButton && acc.Name == m.CommonCopy() && acc.Bounds.Y > bodyRect.Y {
				copyRect = acc.Bounds
				break
			}
		}
		if copyRect.W == 0 {
			t.Fatalf("找不到第二版操作行复制按钮")
		}
		if ink := rectInk(tt, bg, copyRect); ink == 0 {
			t.Fatalf("多版本最后一轮未悬停时操作行应保持常显")
		}
		assertCleanReactiveExt(t, tt)
	})
}

func TestReplyFooterInlineMetaAndCleanCopyTooltip(t *testing.T) {
	cr := 0.3
	cw := 3.75
	view := &state.SessionView{Id: "sess-meta-inline"}
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-meta-inline",
		Views:     map[string]*state.SessionView{"sess-meta-inline": view},
		Sessions:  []session.Summary{{ID: "sess-meta-inline"}},
		Providers: []llm.ProviderConfig{
			{
				ID: "anthropic",
				Models: []llm.ProviderModel{
					{
						ModelID: "claude-sonnet-4-6",
						Pricing: &llm.ModelPricing{Input: 3.0, Output: 15.0, CacheRead: &cr, CacheWrite: &cw},
					},
				},
			},
		},
		RT: &state.Runtime{},
	}
	a.Prefs.SetReduceMotion("off")
	a.EnsurePanes()
	a.Composer.Panes.Primary.SessionID = "sess-meta-inline"

	host := &chattranscript.Host{
		RetryLastTurnFor: func(string) {},
	}
	p := kit.PlumePalette(false, theme.AccentBlue, 0.5)
	reduced := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		if len(view.Messages) == 0 {
			base := ui.Current().Now().Add(-7 * 24 * time.Hour)
			view.Messages = []*state.ChatMessage{
				{Id: 1, Seq: 0, Mine: true, Text: "请总结这批日志", Done: true, CreatedAt: base.Add(-10 * time.Second)},
				{
					Id: 2, Seq: 1, Done: true,
					ProviderID: "anthropic", ModelID: "claude-sonnet-4-6",
					CreatedAt: base, StartedAt: base, FirstWordAt: base.Add(1 * time.Second), FinishedAt: base.Add(6 * time.Second),
					Usage: &llm.Usage{Input: 1_000, Output: 500, CacheRead: 200_000, CacheWrite: 1_000, Total: 202_500}, OutputTokens: 500,
				},
				{
					Id: 3, Seq: 2, Done: true, Text: "已完成日志分析与归因。",
					ProviderID: "anthropic", ModelID: "claude-sonnet-4-6",
					CreatedAt: base.Add(14 * time.Second), StartedAt: base.Add(8 * time.Second), FirstWordAt: base.Add(9 * time.Second), FinishedAt: base.Add(14 * time.Second),
					Usage: &llm.Usage{Input: 1_000, Output: 570, CacheRead: 231_730, Total: 233_300}, OutputTokens: 570,
				},
			}
		}
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: false, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reduced.Get()}
		}))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			chattranscript.BuildTranscript(a, host, view)
		})
	}, 900, 720)
	tt.SetLocale("zh-Hans")
	t.Cleanup(tt.Close)
	for range 6 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}

	rectInk := func(r ui.Rect) int {
		img := tt.Image()
		n := 0
		for y := int(r.Y) + 1; y < int(r.Y+r.H)-1; y++ {
			for x := int(r.X) + 1; x < int(r.X+r.W)-1; x++ {
				px := img.RGBAAt(x, y)
				n += max(absDelta(px.R, p.Shell.R), absDelta(px.G, p.Shell.G), absDelta(px.B, p.Shell.B))
			}
		}
		return n
	}

	mZh := locales.In("zh-Hans")
	bodyRect, ok := tt.Find("已完成日志分析与归因。")
	if !ok {
		t.Fatalf("找不到回复正文，texts=%q", tt.Texts())
	}
	const wantMetaZh = "435.8K · 缓存 99.3% · 107.0 tok/s · ≈$0.16"
	metaRect, ok := tt.Find(wantMetaZh)
	if !ok {
		t.Fatalf("底栏应内联挂载统计摘要 %q，texts=%q", wantMetaZh, tt.Texts())
	}
	ageRect, ok := tt.Find("7 天前")
	if !ok {
		t.Fatalf("底栏应内联挂载相对时间「7 天前」，texts=%q", tt.Texts())
	}
	retryInfo, ok := tt.AccessByRole(ui.RoleButton, mZh.RetryConfirmButton())
	if !ok {
		t.Fatalf("找不到重试按钮")
	}
	var copyRect ui.Rect
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Name == mZh.CommonCopy() && acc.Bounds.Y > bodyRect.Y {
			copyRect = acc.Bounds
			break
		}
	}
	if copyRect.W == 0 {
		t.Fatal("找不到回复操作栏复制按钮")
	}
	if !(retryInfo.Bounds.X+retryInfo.Bounds.W < ageRect.X && ageRect.X+ageRect.W < metaRect.X) {
		t.Fatalf("内联时间与指标应排在按钮右侧：retry=%+v age=%+v meta=%+v", retryInfo.Bounds, ageRect, metaRect)
	}

	// 1. 未悬停时统计摘要随操作行一起隐藏（零常驻视觉噪点）。
	if ink := rectInk(metaRect); ink != 0 {
		t.Fatalf("未悬停时内联统计应隐藏，ink=%d", ink)
	}

	// 2. 悬停正文后操作按钮与内联统计一同淡入可见。
	tt.MoveTo(bodyRect.Center())
	for range 14 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if rectInk(copyRect) == 0 || rectInk(ageRect) == 0 || rectInk(metaRect) == 0 {
		t.Fatalf("悬停回复后操作按钮与内联时间/统计均应可见：copy=%d age=%d meta=%d", rectInk(copyRect), rectInk(ageRect), rectInk(metaRect))
	}

	// 3. 悬停复制按钮：提示仅包含纯「复制这条消息」，绝不再夹杂耗时或 tok/s 明细。
	tt.MoveTo(copyRect.Center())
	for range 8 {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasExactText(mZh.ChatCopyMessageTooltip()) {
		t.Fatalf("悬停复制按钮应展示纯「%s」提示，texts=%q", mZh.ChatCopyMessageTooltip(), tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, mZh.ChatCopyMessageTooltip()) && (strings.Contains(txt, "tok/s") || strings.Contains(txt, "这一轮")) {
			t.Fatalf("复制按钮提示不应再混入轮次统计：%q", txt)
		}
	}

	// 4. 悬停右侧统计摘要：弹出完整多行明细（耗时/请求数、纯出字与 Token 拆分）。
	tt.MoveTo(metaRect.Center())
	for range 8 {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "这一轮 14.0s，模型应答 12.0s，2 次请求") || !strings.Contains(joined, "缓存读取 431.7K") {
		t.Fatalf("悬停统计摘要应弹出完整轮次明细，texts=%q", tt.Texts())
	}

	// 5. 运行期切至英文：零重建热更新为 7d ago 与 Cache 99.3%。
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("7d ago") || !tt.HasText("435.8K · Cache 99.3% · 107.0 tok/s · ≈$0.16") {
		t.Fatalf("切英文后底栏时间与指标应零重建热更新，texts=%q", tt.Texts())
	}

	// 6. 缩窄视口至 300px：左侧操作按钮维持 30px 尺寸不被挤扁，元信息留在行内不越界。
	tt.Resize(300, 720)
	tt.Frame()
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Name == locales.In("en").CommonCopy() && acc.Bounds.Y > bodyRect.Y {
			if acc.Bounds.W < 29.5 {
				t.Fatalf("窄视口下复制按钮不应被压缩：bounds=%+v", acc.Bounds)
			}
		}
	}
	assertCleanReactiveExt(t, tt)
}
