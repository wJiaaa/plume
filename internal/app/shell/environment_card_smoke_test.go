package shell

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"

	envview "plume/internal/app/state/environment"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func seedEnvironmentSession(t *testing.T, h *harness, title, cwd string, msgs []llm.Message) string {
	t.Helper()
	s := seedTestSession(t, h, title, msgs)
	for i := range h.app.Sessions {
		if h.app.Sessions[i].ID == s.ID {
			h.app.Sessions[i].CWD = cwd
		}
	}
	h.app.openSession(s.ID)
	h.applyUntil("加载环境卡片测试会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == len(msgs)
	})
	h.settle()
	return s.ID
}

// TestEnvironmentCardToggleLayoutAndClickThrough 验证：
// 1. 欢迎页无顶栏环境开关；打开会话后出现开关，点击浮出右上角环境卡片且消息流列宽与输入框位置不变；
// 2. 卡片打开时，点击卡片下方空白列区可穿透命中下方用户消息气泡操作按钮。
func TestEnvironmentCardToggleLayoutAndClickThrough(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.AutoTitle = boolPtr(false)
	h.app.Prefs.ReduceMotion = "on"
	h.app.Prefs.PreferredEditor = preferredEditorReveal
	h.app.setGateway(testGateway)
	h.settle()

	m := locales.In("zh-Hans")
	if _, ok := h.tester.Find(m.EnvToggleLabel()); ok {
		t.Fatalf("欢迎页顶栏不应出现环境卡片开关按钮")
	}

	cwd := t.TempDir()
	now := time.Now().UnixMilli()
	seedEnvironmentSession(t, h, "环境卡片开关与点击穿透", cwd, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第一轮问题，用于把第二轮气泡推到环境卡片下方区域。"}}, Timestamp: now - 10_000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "第一轮回复。\n\n第二段内容确保纵向留足间距，让下一条用户气泡位于环境卡片底部之下。"}}, StopReason: llm.StopDone, Timestamp: now - 8_000},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第二轮用户气泡位于右侧环境卡片下方，用于验证点击穿透。"}}, Timestamp: now - 4_000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "收到。"}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
	})

	if _, ok := h.tester.Find(m.EnvToggleLabel()); !ok {
		t.Fatalf("打开会话后顶栏应出现环境开关 %q，画面=%q", m.EnvToggleLabel(), h.tester.Texts())
	}

	view := h.app.CurrentView()
	listWBefore := view.SelQuote.ListRect.W
	composerBefore, ok := h.tester.Find(m.ChatComposerLabel())
	if !ok {
		t.Fatalf("找不到底部输入框")
	}

	if err := h.tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("点击顶栏环境开关失败: %v", err)
	}
	h.settle()

	revealLabel := preferredEditorRevealLabel(m)
	openInRect, ok := h.tester.Find(revealLabel)
	if !ok {
		t.Fatalf("打开环境卡片后应显示 openIn 行 %q，画面=%q", revealLabel, h.tester.Texts())
	}
	if diff := math.Abs(float64(view.SelQuote.ListRect.W - listWBefore)); diff > 0.5 {
		t.Fatalf("打开环境卡片不得挤压消息流列宽: before=%.2f after=%.2f", listWBefore, view.SelQuote.ListRect.W)
	}
	composerAfter, ok := h.tester.Find(m.ChatComposerLabel())
	if !ok {
		t.Fatalf("打开环境卡片后找不到底部输入框")
	}
	if math.Abs(float64(composerAfter.X-composerBefore.X)) > 0.5 ||
		math.Abs(float64(composerAfter.Y-composerBefore.Y)) > 0.5 ||
		math.Abs(float64(composerAfter.W-composerBefore.W)) > 0.5 {
		t.Fatalf("打开环境卡片不得改变输入框几何位置: before=%+v after=%+v", composerBefore, composerAfter)
	}

	// 在 env-card-lane 下方空白区域命中第二轮用户消息的「编辑并重发」按钮（横向落在卡片列内、纵向位于卡片下方）。
	lastUser := view.Messages[2]
	editRect, ok := h.tester.Find(m.ChatEditResendLabel())
	if !ok {
		t.Fatalf("找不到用户消息编辑按钮 %q", m.ChatEditResendLabel())
	}
	// 当会话有两轮时 Find 返回第一轮或第二轮的编辑按钮；若命中第一轮则使用第二轮用户气泡文本右下位置悬停再查。
	secondBubbleRect, ok := h.tester.Find("第二轮用户气泡位于右侧环境卡片下方，用于验证点击穿透。")
	if !ok {
		t.Fatalf("找不到第二轮用户气泡")
	}
	// 确保点击目标位于环境卡片实底矩形下方且横向落于环境卡片 280px 通道内。
	cardBottom := openInRect.Y + openInRect.H + 8
	cardLeft := openInRect.X - 6
	if secondBubbleRect.Y <= cardBottom {
		t.Fatalf("测试夹具期望第二轮气泡在卡片下方: bubbleY=%.1f cardBottom=%.1f", secondBubbleRect.Y, cardBottom)
	}
	// 悬停到第二轮用户气泡触发其底部操作行，再点击紧邻右下角的编辑按钮。
	h.tester.Move(secondBubbleRect.X+secondBubbleRect.W-10, secondBubbleRect.Y+secondBubbleRect.H/2)
	h.settle()
	// 第二轮操作行位于气泡底部下方约 16px，编辑按钮靠气泡右端。
	// 从右向左扫描找到最后一个匹配区域或直接定位右侧操作按钮（时间、复制、撤回、编辑、分叉：编辑为倒数第二颗 26px 按钮）。
	editX := secondBubbleRect.X + secondBubbleRect.W - 44
	editY := secondBubbleRect.Y + secondBubbleRect.H + 17
	if editX < cardLeft || editY <= cardBottom {
		t.Fatalf("穿透点击坐标应落在卡片下方空白通道内: click=(%.1f,%.1f) cardLeft=%.1f cardBottom=%.1f editRect=%+v",
			editX, editY, cardLeft, cardBottom, editRect)
	}
	h.tester.ClickAt(editX, editY)
	h.settle()
	if !lastUser.InlineEditing {
		t.Fatalf("点击环境卡片下方空白通道应穿透命中下方用户消息编辑按钮（click=(%.1f,%.1f)）", editX, editY)
	}
}

// TestEnvironmentCardRightClickMenuAndPersistence 验证右键菜单隐藏/恢复分区与 preferences.json 持久化往返。
func TestEnvironmentCardRightClickMenuAndPersistence(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.AutoTitle = boolPtr(false)
	h.app.Prefs.ReduceMotion = "on"
	h.app.Prefs.PreferredEditor = preferredEditorReveal
	h.app.setGateway(testGateway)

	cwd := t.TempDir()
	now := time.Now().UnixMilli()
	seedEnvironmentSession(t, h, "环境卡片菜单与持久化", cwd, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查环境卡片持久化"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "好的。"}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})

	m := locales.In("zh-Hans")
	if err := h.tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("打开环境卡片失败: %v", err)
	}
	h.settle()

	revealLabel := preferredEditorRevealLabel(m)
	openInRect, ok := h.tester.Find(revealLabel)
	if !ok {
		t.Fatalf("卡片展开后应显示 %q", revealLabel)
	}

	// 右键卡片打开「显示哪些内容」菜单。
	h.tester.RightClickAt(openInRect.X+openInRect.W/2, openInRect.Y+openInRect.H/2)
	h.settle()
	if !h.app.EnvCard.SectionsMenu {
		t.Fatalf("右键环境卡片应打开「显示哪些内容」菜单")
	}
	popRect, ok := h.tester.Find(m.EnvSectionsTitle())
	if !ok {
		t.Fatalf("应渲染菜单标题 %q，画面=%q", m.EnvSectionsTitle(), h.tester.Texts())
	}

	// 取消勾选首项「打开方式」：卡片进入空态「选择显示的内容」，菜单保持打开，偏好记录隐藏项。
	h.tester.ClickAt(popRect.X+popRect.W/2, popRect.Y+40)
	h.settle()
	if h.app.Prefs.EnvironmentCard == nil || !h.app.Prefs.EnvironmentCard.IsHidden(envview.SectionOpenIn) {
		t.Fatalf("取消勾选后 prefs.EnvironmentCard 应隐藏 openIn: %+v", h.app.Prefs.EnvironmentCard)
	}
	if !h.app.EnvCard.SectionsMenu {
		t.Fatalf("勾选后「显示哪些内容」菜单应保持打开便于连续勾选")
	}
	if !h.tester.HasText(m.EnvChooseSections()) {
		t.Fatalf("全部内容隐藏后应切换为空态按钮 %q，画面=%q", m.EnvChooseSections(), h.tester.Texts())
	}

	// 验证隐藏态落盘可被 loadPreferences 完整读回（等待后台 prefsWriter 落盘）。
	h.applyUntil("preferences.json 写入隐藏 openIn", func() bool {
		reloaded, err := loadPreferences(h.app.DataDir)
		return err == nil && reloaded.EnvironmentCard != nil &&
			reloaded.EnvironmentCard.Open &&
			slices.Equal(reloaded.EnvironmentCard.Hidden, []string{string(envview.SectionOpenIn)})
	})

	// 再次点击恢复「打开方式」，并验证落盘后重读恢复。
	popRect, ok = h.tester.Find(m.EnvSectionsTitle())
	if !ok {
		t.Fatalf("菜单保持打开时应能再次定位 %q", m.EnvSectionsTitle())
	}
	h.tester.ClickAt(popRect.X+popRect.W/2, popRect.Y+40)
	h.settle()
	if h.app.Prefs.EnvironmentCard == nil || h.app.Prefs.EnvironmentCard.IsHidden(envview.SectionOpenIn) {
		t.Fatalf("再次点击应恢复 openIn 显示: %+v", h.app.Prefs.EnvironmentCard)
	}
	if !h.tester.HasText(revealLabel) {
		t.Fatalf("恢复后卡片应重新展示 %q，画面=%q", revealLabel, h.tester.Texts())
	}

	h.app.PrefsWriter.Close()
	reloaded, err := loadPreferences(h.app.DataDir)
	if err != nil {
		t.Fatalf("重读 preferences.json 失败: %v", err)
	}
	if reloaded.EnvironmentCard == nil || !reloaded.EnvironmentCard.Open || len(reloaded.EnvironmentCard.Hidden) != 0 {
		t.Fatalf("重读后的 EnvironmentCard 偏好异常: %+v", reloaded.EnvironmentCard)
	}
}

// TestEnvironmentCardDarkModeAndReducedMotion 验证暗黑主题渲染与减弱动效单帧瞬切无 panic。
func TestEnvironmentCardDarkModeAndReducedMotion(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.AutoTitle = boolPtr(false)
	h.app.Prefs.PreferredEditor = preferredEditorReveal
	h.app.setGateway(testGateway)

	cwd := t.TempDir()
	now := time.Now().UnixMilli()
	seedEnvironmentSession(t, h, "暗黑与减弱动效", cwd, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查暗黑与减弱动效"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "完成。"}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})

	m := locales.In("zh-Hans")
	h.app.setThemeSource(mygo.ThemeDark)
	h.tester.SetDark(true)
	h.app.Prefs.ReduceMotion = "on"
	h.settle()

	if err := h.tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("暗黑+减弱动效下打开环境卡片失败: %v", err)
	}
	// 减弱动效下仅需 1 帧即完全展开，无需等待 150ms 过渡。
	h.tester.Frame()
	revealLabel := preferredEditorRevealLabel(m)
	cardRect, ok := h.tester.Find(revealLabel)
	if !ok {
		t.Fatalf("减弱动效打开后首帧应立即可见 %q", revealLabel)
	}
	img := h.tester.Image()
	if img == nil || img.Bounds().Empty() {
		t.Fatalf("暗黑主题渲染输出为空")
	}
	cardLuma := regionMeanLuma(img, int(cardRect.X), int(cardRect.Y), int(cardRect.X+cardRect.W), int(cardRect.Y+cardRect.H))
	if cardLuma > 95 {
		t.Fatalf("暗黑模式下环境卡片应呈深色实底（luma<=95），实际=%.1f", cardLuma)
	}

	// 再次点击关闭：减弱动效下首帧即瞬切卸载，不再残留卡片内容。
	if err := h.tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("暗黑+减弱动效下关闭环境卡片失败: %v", err)
	}
	h.tester.Frame()
	if h.tester.HasText(revealLabel) {
		t.Fatalf("减弱动效关闭后首帧应立即卸载卡片，画面仍含 %q", revealLabel)
	}
}

// TestEnvironmentCardReflowPerfBudget 复用 10 节长回复场景，分别测量环境卡片关闭态与打开态下
// 26 帧右侧面板展开重排耗时（打印 avg/max/>16ms/>33ms）。
func TestEnvironmentCardReflowPerfBudget(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpFile := filepath.Join(cwd, "app_view.go")
	reply := buildLongUniqueMarkdownReply(10)

	for _, cardOpen := range []bool{false, true} {
		name := "CardClosed"
		if cardOpen {
			name = "CardOpen"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.app.Prefs.AutoTitle = boolPtr(false)
			h.app.Prefs.PreferredEditor = preferredEditorReveal
			h.app.Prefs.EnvironmentCard = &envview.Prefs{Open: cardOpen}
			h.app.setGateway(testGateway)

			now := time.Now().UnixMilli()
			seedEnvironmentSession(t, h, "环境卡片重排探针", cwd, []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "请做一次完整架构评审"}}, Timestamp: now - 5000},
				{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: reply}}, StopReason: llm.StopDone, Timestamp: now - 1000},
			})

			ticker := time.NewTicker(5 * time.Millisecond)
			defer ticker.Stop()
			deadline := time.After(3 * time.Second)
			for markdownWorkspaceIndexes.Revision.Load() == 0 {
				h.tester.Frame()
				select {
				case <-ticker.C:
				case <-deadline:
					t.Fatal("等待工作区文件索引就绪超时")
				}
			}
			h.settle()

			m := locales.In("zh-Hans")
			if cardOpen && !h.tester.HasText(preferredEditorRevealLabel(m)) {
				t.Fatalf("CardOpen 测量前环境卡片应处于完全打开稳态")
			}

			view := h.app.CurrentView()
			closedListW := view.SelQuote.ListRect.W
			h.app.openFilePreview(nil, tmpFile)

			var total, maxD time.Duration
			over16, over33 := 0, 0
			const frames = 26
			for i := 0; i < frames; i++ {
				if i > 0 {
					h.tester.Advance(16 * time.Millisecond)
				}
				t0 := time.Now()
				h.tester.Frame()
				dt := time.Since(t0)
				total += dt
				if dt > maxD {
					maxD = dt
				}
				if dt > 16*time.Millisecond {
					over16++
				}
				if dt > 33*time.Millisecond {
					over33++
				}
			}
			h.settle()
			settledOpenW := view.SelQuote.ListRect.W
			if settledOpenW >= closedListW-100 {
				t.Fatalf("%s 展开后列表宽度应明显收缩: closed=%.1f open=%.1f", name, closedListW, settledOpenW)
			}
			t.Logf("ENV_CARD_REFLOW %s avg=%.2fms max=%.2fms >16ms=%d/%d >33ms=%d/%d (closedW=%.1f -> openW=%.1f)",
				name,
				float64(total.Microseconds())/float64(frames)/1000.0,
				float64(maxD.Microseconds())/1000.0,
				over16, frames, over33, frames,
				closedListW, settledOpenW)
		})
	}
}
