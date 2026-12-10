package shell

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	chatfilelink "plume/internal/app/chat/filelink"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func makeDemoPNG(t *testing.T, w, h int, top, bottom color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		f := float64(y) / float64(max(1, h-1))
		c := color.RGBA{
			R: uint8(float64(top.R)*(1-f) + float64(bottom.R)*f),
			G: uint8(float64(top.G)*(1-f) + float64(bottom.G)*f),
			B: uint8(float64(top.B)*(1-f) + float64(bottom.B)*f),
			A: 255,
		}
		for x := 0; x < w; x++ {
			if (x/16+y/16)%2 == 0 && x > w/5 && x < w*4/5 && y > h/5 && y < h*4/5 {
				img.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			} else {
				img.Set(x, y, c)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func saveTesterPNG(t *testing.T, dir, name string, tester *ui.Tester) {
	t.Helper()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, tester.Image()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestChatUserBubbleLayoutFoldInlineEditRevertAndFork(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()

	var longLines []string
	for i := 1; i <= 18; i++ {
		longLines = append(longLines, fmt.Sprintf("第 %02d 行详细需求说明：保持旧版 Plume 对话气泡的折叠体验与渐隐遮罩", i))
	}
	longText := strings.Join(longLines, "\n")

	s := seedTestSession(t, h, "气泡对齐测试", []llm.Message{
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "你好"}},
			Timestamp: now - 40_000,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "你好，有什么可以帮你的？"}},
			StopReason: llm.StopDone,
			Timestamp:  now - 35_000,
		},
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: longText}},
			Timestamp: now - 20_000,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "收到，已经按 18 行说明梳理清楚。"}},
			StopReason: llm.StopDone,
			Timestamp:  now - 10_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 4
	})
	h.settle()

	// 1. 短消息气泡应紧贴内容，而不是铺满整个 75% 对话列宽。
	shortTextRect, ok := h.tester.Find("你好")
	if !ok {
		t.Fatalf("找不到短用户消息，画面上是 %q", h.tester.Texts())
	}
	if shortTextRect.W > 200 {
		t.Fatalf("短用户消息文本宽度异常撑满：rect=%v", shortTextRect)
	}

	// 2. 超过 14 行的用户消息默认折叠，显示「展开全文」，点击后变为「收起」。
	if !h.tester.HasText("展开全文") {
		t.Fatalf("长用户气泡应自动折叠并显示「展开全文」，画面上是 %q", h.tester.Texts())
	}
	if err := h.tester.Click("展开全文"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("收起") {
		t.Fatalf("点击展开全文后应显示「收起」，画面上是 %q", h.tester.Texts())
	}

	// 3. 原地编辑：点击编辑按钮进入原地 MessageEditor，Esc 取消返回原气泡。
	v := h.app.CurrentView()
	lastUser := v.Messages[2]
	sessionops.BeginInlineEditFor(&h.app.App, "", lastUser)
	h.settle()
	if !lastUser.InlineEditing {
		t.Fatal("应进入原地编辑状态")
	}
	if _, ok := h.tester.Find("编辑消息"); !ok {
		t.Fatalf("原地编辑框未渲染，画面上是 %q", h.tester.Texts())
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if lastUser.InlineEditing {
		t.Fatal("按 Esc 应取消原地编辑")
	}

	// 4. 分叉用户消息：停止在目标消息之前，并把原提问放回新会话输入框。
	sessionops.ForkAtMessageFor(&h.app.App, "", lastUser, h.app.sessions.OpenSession)
	h.applyUntil("等待用户消息分叉完成", func() bool {
		cv := h.app.CurrentView()
		return h.app.CurrentID != s.ID && h.app.CurrentID != "" && cv != nil && !cv.Loading
	})
	h.settle()
	forkView := h.app.CurrentView()
	if len(forkView.Messages) != 2 {
		t.Fatalf("从第 3 条用户消息分叉后新会话应保留前 2 条消息，实际 %d", len(forkView.Messages))
	}
	if h.app.Composer.Input != longText {
		t.Fatalf("分叉用户消息应把原文本恢复到新会话输入框，实际 %q", h.app.Composer.Input)
	}

	// 5. 切回原会话测试撤回：撤回更早消息弹出「撤销这轮对话？」确认框；撤回最后一条用户消息直接撤回不弹窗。
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("切回原会话", func() bool {
		cv := h.app.CurrentView()
		return cv != nil && !cv.Loading && len(cv.Messages) == 4
	})
	h.settle()

	firstUser := h.app.CurrentView().Messages[0]
	turnhost.RequestRevertWithFilesFor(&h.app.App, "", firstUser, false, func(sid string, msg *state.ChatMessage, last bool) {
		sessionops.RequestRevertMessageSimpleFor(&h.app.App, sid, msg, last, func() { sessionops.ConfirmRevertMessage(&h.app.App) })
	})
	h.settle()
	if h.app.Overlays.RevertConfirm == nil || !h.tester.HasText("撤销这轮对话？") {
		t.Fatalf("撤回更早一条用户消息应弹出确认框，画面上是 %q", h.tester.Texts())
	}
	h.app.Overlays.RevertConfirm = nil
	h.notifyAll()
	h.settle()

	lastUserNow := h.app.CurrentView().Messages[2]
	turnhost.RequestRevertWithFilesFor(&h.app.App, "", lastUserNow, true, func(sid string, msg *state.ChatMessage, last bool) {
		sessionops.RequestRevertMessageSimpleFor(&h.app.App, sid, msg, last, func() { sessionops.ConfirmRevertMessage(&h.app.App) })
	})
	h.applyUntil("最后一条用户消息直接撤回", func() bool {
		cv := h.app.CurrentView()
		return cv != nil && len(cv.Messages) == 2
	})
	h.settle()
	if h.app.Overlays.RevertConfirm != nil {
		t.Fatal("撤回最后一条用户消息不应弹出确认框")
	}
	if h.app.Composer.Input != longText {
		t.Fatalf("直接撤回后应把文本退回输入框，实际 %q", h.app.Composer.Input)
	}
}

func TestChatQuestionNavLeftHoverPreviewAndJump(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()

	var msgs []llm.Message
	for i := 1; i <= 5; i++ {
		msgs = append(msgs,
			llm.Message{
				Role:      llm.RoleUser,
				Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("第 %d 个架构问题", i)}},
				Timestamp: now - int64((10-i*2)*60_000),
			},
			llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: fmt.Sprintf("## 回答 %d\n这里是 **第 %d 轮** 的详细结论与代码示例。\n\n```go\nfmt.Println(%d)\n```\n", i, i, i)}},
				StopReason: llm.StopDone,
				Timestamp:  now - int64((10-i*2)*60_000-5000),
			},
		)
	}
	s := seedTestSession(t, h, "问题导航对齐", msgs)
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载 5 轮消息", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 10
	})
	h.settle()

	navRect, ok := h.tester.Find("用户问题导航")
	if !ok {
		t.Fatalf("找不到左侧问题导航，画面上是 %q", h.tester.Texts())
	}
	chatLeft := kit.RailWidth + kit.SidebarDefaultWidth
	if navRect.X < chatLeft || navRect.X > chatLeft+40 {
		t.Fatalf("问题导航应贴在会话列左侧而不是右侧：nav=%v chatLeft=%.1f", navRect, chatLeft)
	}

	// 悬停第一道刻痕：应立即显示单问预览卡片（问题 + 去除 Markdown 标记的回答摘要）。
	mark1, ok := h.tester.Find("跳转到第 1 个问题：第 1 个架构问题")
	if !ok {
		t.Fatalf("找不到第 1 道问题刻痕，画面上是 %q", h.tester.Texts())
	}
	h.tester.MoveTo(ui.Point{X: mark1.X + mark1.W/2, Y: mark1.Y + mark1.H/2})
	h.tester.Frame()
	h.tester.Advance(200 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText("第 1 个架构问题") || !h.tester.HasText("回答 1") {
		t.Fatalf("悬停问题刻痕应在右侧浮出问题与回答摘要预览，画面上是 %q", h.tester.Texts())
	}

	// 点击刻痕：跳转并收起预览卡片。
	h.tester.ClickAt(ui.Point{X: mark1.X + mark1.W/2, Y: mark1.Y + mark1.H/2})
	h.settle()
	if !h.app.CurrentView().QnavDismissed {
		t.Fatal("点击刻痕跳转后应立刻收起悬停预览卡片")
	}
}

func TestChatThinkingToolGroupAndApprovalInteractions(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	// 推理默认不画（对齐旧 Plume prefs.ts），这里要看思考块的交互，打开「显示思考过程」。
	h.app.Prefs.ShowThinking = true
	now := time.Now().UnixMilli()

	readInA, _ := json.Marshal(map[string]any{"path": "chat.go", "offset": 1, "limit": 80})
	readInB, _ := json.Marshal(map[string]any{"path": "chat_tools.go"})
	editIn, _ := json.Marshal(map[string]any{
		"path":       "chat.go",
		"old_string": "oldLine()\n",
		"new_string": "newLineA()\nnewLineB()\n",
	})
	bashIn, _ := json.Marshal(map[string]any{"command": "go test ./..."})

	s := seedTestSession(t, h, "思考工具与审批", []llm.Message{
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "重构会话窗工具组"}},
			Timestamp: now - 30_000,
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "thinking", Thinking: "先检查 `chat.go` 与 `chat_tools.go` 的现有工具分组实现。"},
				{Type: "tool_use", ID: "t1", Name: "read", Input: readInA},
				{Type: "tool_use", ID: "t2", Name: "read", Input: readInB},
			},
			StopReason: llm.StopToolUse,
			Timestamp:  now - 26_000,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "t1", Result: "package main\n// chat.go"},
				{Type: "tool_result", ToolUseID: "t2", Result: "package main\n// chat_tools.go"},
			},
			Timestamp: now - 24_000,
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "t3", Name: "edit", Input: editIn},
				{Type: "tool_use", ID: "t4", Name: "bash", Input: bashIn},
			},
			StopReason: llm.StopToolUse,
			Timestamp:  now - 20_000,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{
					Type:      "tool_result",
					ToolUseID: "t3",
					Result:    "ok",
					DiffPath:  "chat.go",
					DiffOld:   "oldLine()\n",
					DiffNew:   "newLineA()\nnewLineB()\n",
				},
				{Type: "tool_result", ToolUseID: "t4", Result: "PASS\nok plume 0.8s"},
			},
			Timestamp: now - 18_000,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "已完成工具组样式与交互对齐。"}},
			StopReason: llm.StopDone,
			Timestamp:  now - 10_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载工具会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 4
	})
	h.settle()

	// 1. 对齐 Arc AI Chat：调用前的思考行独立显示在顶部（带 Plume 品牌微动效 Logo），
	// 连续工作流工具（read + edit + bash）紧随其下合为圆角工具胶囊 Pill 并带 DiffCount +2 −1。
	const mergedHeadline = "查看 2 个文件，修改 1 个文件，运行 1 个命令"
	if !h.tester.HasText(mergedHeadline) || !h.tester.HasText("+2") || !h.tester.HasText("−1") {
		t.Fatalf("连续工作流工具应聚合为统一工具胶囊并带 DiffCount，画面上是 %q", h.tester.Texts())
	}
	if !h.tester.HasText("思考了一会儿") || h.tester.HasText("现有工具分组实现") {
		t.Fatalf("调用前的思考行应独立展示且默认收起正文，画面上是 %q", h.tester.Texts())
	}
	// 中途交给工具的回复没有页脚，且 AI 底栏已对齐参考图保持极简（仅保留用户气泡分叉入口）。
	if n := strings.Count(strings.Join(h.tester.Texts(), "\n"), "从这里分叉"); n != 1 {
		t.Fatalf("应仅在用户气泡保留 1 个分叉按钮，实际 %d 个：%q", n, h.tester.Texts())
	}

	// 2. 点击思考行独立展开推理正文；点击工具胶囊展开工具列表并展开 bash 行看到 $ 命令框与输出。
	if err := h.tester.Click("思考过程：思考了一会儿"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("现有工具分组实现") {
		t.Fatalf("点击思考行后应展开思考内容，画面上是 %q", h.tester.Texts())
	}
	if err := h.tester.Click(mergedHeadline); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if err := h.tester.Click("运行 go test ./..."); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("$") || !h.tester.HasText("PASS") {
		t.Fatalf("展开 bash 工具后应看到命令框与输出，画面上是 %q", h.tester.Texts())
	}

	// 关掉「显示思考过程」后推理行整个不画，工具胶囊保留。
	h.app.Prefs.ShowThinking = false
	h.notifyAll()
	h.settle()
	if !h.tester.HasText(mergedHeadline) || h.tester.HasText("思考了一会儿") || h.tester.HasText("现有工具分组实现") {
		t.Fatalf("不显示思考时推理行不应出现且工具胶囊应保留，画面上是 %q", h.tester.Texts())
	}
	h.app.Prefs.ShowThinking = true
	h.notifyAll()
	h.settle()

	// 3. 审批卡片支持收起/展开，且包含类型标签与拒绝/允许按钮。
	resp1 := make(chan agent.ApprovalDecision, 1)
	resp2 := make(chan agent.ApprovalDecision, 1)
	chattools.EnqueueApproval(&h.app.App, agent.ApprovalRequest{
		ID:          "ap-1",
		SessionID:   s.ID,
		ToolName:    "bash",
		Title:       "运行终端命令",
		Summary:     "rm -rf ./dist",
		Reason:      "命令将修改工作区文件",
		AllowAlways: true,
	}, resp1, time.Now().Add(5*time.Minute))
	chattools.EnqueueApproval(&h.app.App, agent.ApprovalRequest{
		ID:        "ap-2",
		SessionID: s.ID,
		ToolName:  "write",
		Title:     "写入文件",
		Summary:   "notes.md",
	}, resp2, time.Now().Add(5*time.Minute))
	h.settle()

	if !h.tester.HasText("执行命令") || !h.tester.HasText("+1") || !h.tester.HasText("拒绝") || !h.tester.HasText("允许一次") {
		t.Fatalf("审批卡片缺少类型标签、队列计数或按钮，画面上是 %q", h.tester.Texts())
	}
	// 验证「拒绝」在左侧、「允许一次」在右侧防误触。
	denyR, ok1 := h.tester.Find("拒绝")
	allowR, ok2 := h.tester.Find("允许一次")
	if !ok1 || !ok2 || allowR.X-denyR.X < 150 {
		t.Fatalf("拒绝应靠左、允许一次靠右分隔防误触：deny=%v allow=%v", denyR, allowR)
	}
	// 点击审批卡片顶栏收起，再点击展开。
	if err := h.tester.Click("收起确认卡片"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.tester.HasText("允许一次") {
		t.Fatal("收起审批卡片后主体与按钮应隐藏")
	}
	if err := h.tester.Click("展开确认卡片"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("允许一次") {
		t.Fatal("再次点击应重新展开审批卡片")
	}

	// 4. 权限菜单选择「完全访问」应弹出含三项风险清单的确认框。
	if err := h.tester.Click("权限模式：帮我批准"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if err := h.tester.Click("完全访问"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("开启完全访问？") || !h.tester.HasText("文件和文件夹") || !h.tester.HasText("终端与 Git") || !h.tester.HasText("网络与插件") {
		t.Fatalf("开启完全访问确认框应包含三项风险说明，画面上是 %q", h.tester.Texts())
	}
}

func TestChatQuotesQueueAttachmentsLightboxAndResume(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()

	s := seedTestSession(t, h, "引文附件看图与恢复", []llm.Message{
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "帮我看一下这两张图"}},
			Timestamp: now - 20_000,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "只输出了一半就被中止了。"}},
			StopReason: llm.StopAborted,
			Timestamp:  now - 10_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载中止会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()

	// 1. 中止后的安静恢复行「已暂停」+ 重试弹出确认框「重新生成这次回答？」。
	if !h.tester.HasText("已暂停") {
		t.Fatalf("中止后底部应显示「已暂停」，画面上是 %q", h.tester.Texts())
	}
	if err := h.tester.Click("重新生成"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("重新生成这次回答？") {
		t.Fatalf("点击重新生成应先弹出二次确认框，画面上是 %q", h.tester.Texts())
	}
	if err := h.tester.Click("取消"); err != nil {
		t.Fatal(err)
	}
	h.settle()

	// 2. 多条行内引文芯片 + 点击打开预览弹窗。
	h.app.sessions.AddQuote("第一段被引用的长内容\n第二行补充细节", "assistant")
	h.app.sessions.AddQuote("第二条独立引用内容", "user")
	h.settle()
	if len(h.app.Composer.Quotes) != 2 {
		t.Fatalf("应保存 2 条引用，实际 %d", len(h.app.Composer.Quotes))
	}
	q1ID := h.app.Composer.Quotes[0].Id
	chipR := h.app.Composer.QuoteChipRect(q1ID)
	if chipR.W <= 0 || chipR.H <= 0 {
		t.Fatalf("第 1 条引用应落位为输入框行内引文芯片：rect=%+v input=%q", chipR, h.app.Composer.Input)
	}
	h.tester.ClickAt(ui.Point{X: chipR.X + chipR.W/2, Y: chipR.Y + chipR.H/2})
	h.settle()
	if !h.tester.HasText("第二行补充细节") || h.tester.HasText("助手消息") {
		t.Fatalf("点击行内引文芯片应弹出精简完整引文预览（无底部来源文字），画面上是 %q", h.tester.Texts())
	}
	popR, ok2 := h.tester.Find("对话引用")
	if !ok2 || popR.Y+popR.H > chipR.Y {
		t.Fatalf("引文预览弹窗应锚定在行内引文芯片上方：chip=%v pop=%v", chipR, popR)
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()

	// 3. 图片附件 56×56 缩略图点击打开看图器，多图翻页与点击图片本身不关闭，Esc 关闭。
	att1, err := deskmedia.SaveImageAttachment(&h.app.App, "shot-1.png", makeDemoPNG(t, 120, 80, color.RGBA{40, 120, 220, 255}, color.RGBA{20, 60, 140, 255}), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	att2, err := deskmedia.SaveImageAttachment(&h.app.App, "shot-2.png", makeDemoPNG(t, 120, 80, color.RGBA{220, 110, 60, 255}, color.RGBA{140, 40, 20, 255}), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	h.app.Composer.Attachments = append(h.app.Composer.Attachments, att1, att2)
	h.notifyAll()
	h.settle()

	tile1, ok := h.tester.Find("预览图片：shot-1.png")
	if !ok || tile1.W != 56 || tile1.H != 56 {
		t.Fatalf("输入框图片附件应为 56×56 正方形缩略图：ok=%v rect=%v", ok, tile1)
	}
	if err := h.tester.Click("预览图片：shot-1.png"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.Overlays.Lightbox == nil || h.app.Overlays.Lightbox.Index != 0 || !h.tester.HasText("1 / 2") {
		t.Fatalf("点击缩略图应打开全屏看图器并显示页码，画面上是 %q", h.tester.Texts())
	}
	if slices.Contains(h.tester.Texts(), "shot-1.png") {
		t.Fatalf("全屏看图器放大时不应显示图片名称，画面上是 %q", h.tester.Texts())
	}
	// #013 Q5：1× 正常预览态单击图片本体直接原位回飞关闭。
	h.tester.ClickAt(ui.Point{X: 620, Y: 380})
	h.settle()
	if h.app.Overlays.Lightbox != nil {
		t.Fatal("1× 正常预览态单击图片本体应直接关闭看图器")
	}
	// 重新打开并点下一张切到 2 / 2，随后 Esc 关闭看图器。
	if err := h.tester.Click("预览图片：shot-1.png"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if err := h.tester.Click("下一张"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.Overlays.Lightbox == nil || h.app.Overlays.Lightbox.Index != 1 || !h.tester.HasText("2 / 2") {
		t.Fatalf("点击下一张应切到第 2 张，画面上是 %q", h.tester.Texts())
	}
	if slices.Contains(h.tester.Texts(), "shot-2.png") {
		t.Fatalf("切换图片后全屏看图器仍不应显示图片名称，画面上是 %q", h.tester.Texts())
	}
	// 放大态下点击图片本体不误关，按 Esc 关闭看图器。
	h.tester.Key(0, ui.KeyEqual)
	h.settle()
	h.tester.ClickAt(ui.Point{X: 620, Y: 380})
	h.settle()
	if h.app.Overlays.Lightbox == nil {
		t.Fatal("放大态单击图片本体不应误关看图器")
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.Overlays.Lightbox != nil {
		t.Fatal("按 Esc 应关闭看图器")
	}
}

// TestChatVisualSnapshots 在设置 PLUME_DUMP_SCREENSHOTS=<dir> 时导出亮色/暗色关键交互状态的高清截图，用于视觉核验。
func TestChatVisualSnapshots(t *testing.T) {
	outDir := os.Getenv("PLUME_DUMP_SCREENSHOTS")

	renderScene := func(themeMode, prefix string) {
		h := newHarness(t)
		h.app.Prefs.Theme = themeMode
		h.app.Prefs.ShowThinking = true
		if themeMode == "dark" {
			h.replaceTester(func() *ui.Tester { return ui.NewTesterWith(h.app.view, 1240, 760, ui.TesterOptions{Dark: true}) })
		}
		h.app.setGateway(testGateway)
		chatmodelmenu.ChooseModel(&h.app.App, &h.app.chat.modelmenu, 0)
		flushSettle := func() {
			h.tester.Frame()
			h.settle()
		}
		now := time.Now().UnixMilli()

		// 准备真实 demo 图片附件落盘到会话媒体目录
		imgAtt1, err := deskmedia.SaveImageAttachment(&h.app.App, "design-mock.png", makeDemoPNG(t, 240, 160, color.RGBA{72, 132, 232, 255}, color.RGBA{28, 66, 152, 255}), "image/png")
		if err != nil {
			t.Fatal(err)
		}
		imgAtt2, err := deskmedia.SaveImageAttachment(&h.app.App, "compare-after.png", makeDemoPNG(t, 240, 160, color.RGBA{56, 178, 128, 255}, color.RGBA{22, 92, 74, 255}), "image/png")
		if err != nil {
			t.Fatal(err)
		}
		tmpFile := filepath.Join(t.TempDir(), "architecture-review-notes-2026.md")
		_ = os.WriteFile(tmpFile, []byte("# Notes\n"), 0o644)
		fileAtt, err := deskmedia.LoadFileAttachment(&h.app.App, tmpFile)
		if err != nil {
			t.Fatal(err)
		}

		readIn1, _ := json.Marshal(map[string]any{"path": "chat.go", "offset": 1, "limit": 120})
		readIn2, _ := json.Marshal(map[string]any{"path": "chat_tools.go"})
		editIn, _ := json.Marshal(map[string]any{
			"path":       "chat_tools.go",
			"old_string": "func oldRow() {\n\treturn\n}\n",
			"new_string": "func buildFlowRow() {\n\t// frameless flow header\n\trenderToolLabel()\n}\n",
		})
		bashIn, _ := json.Marshal(map[string]any{"command": "CGO_ENABLED=0 go test ./..."})

		var longLines []string
		for i := 1; i <= 16; i++ {
			longLines = append(longLines, fmt.Sprintf("%d. 检查对话列表第 %d 项视觉规范与间距对齐要求", i, i))
		}

		s := seedTestSession(t, h, "会话窗视觉对齐核验", []llm.Message{
			{
				Role: llm.RoleUser,
				Content: []llm.Content{
					{Type: "image", Path: imgAtt1.MediaPath, MediaType: "image/png", Name: "design-mock.png"},
					{Type: "text", Text: "帮我把会话窗样式完整对齐旧版 Plume，重点看思考块、工具组和左侧问题导航。"},
				},
				Timestamp: now - 900_000,
			},
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "thinking", Thinking: "先对比 `main` 分支中 `ThinkingBlock.tsx`、`ToolGroup.tsx` 与 `QuestionNav.tsx` 的布局层级：\n- 思考块与工具组均采用无框 24px 流水行\n- 左侧放大镜导航在 >= 520px 时贴左 12px 垂直居中"},
					{Type: "tool_use", ID: "r1", Name: "read", Input: readIn1},
					{Type: "tool_use", ID: "r2", Name: "read", Input: readIn2},
				},
				StopReason: llm.StopToolUse,
				Timestamp:  now - 880_000,
			},
			{
				Role: llm.RoleUser,
				Content: []llm.Content{
					{Type: "tool_result", ToolUseID: "r1", Result: "package main\n// chat.go"},
					{Type: "tool_result", ToolUseID: "r2", Result: "package main\n// chat_tools.go"},
				},
				Timestamp: now - 870_000,
			},
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "e1", Name: "edit", Input: editIn},
					{Type: "tool_use", ID: "b1", Name: "bash", Input: bashIn},
				},
				StopReason: llm.StopToolUse,
				Timestamp:  now - 860_000,
			},
			{
				Role: llm.RoleUser,
				Content: []llm.Content{
					{
						Type:      "tool_result",
						ToolUseID: "e1",
						Result:    "updated chat_tools.go",
						DiffPath:  "chat_tools.go",
						DiffOld:   "func oldRow() {\n\treturn\n}\n",
						DiffNew:   "func buildFlowRow() {\n\t// frameless flow header\n\trenderToolLabel()\n}\n",
					},
					{Type: "tool_result", ToolUseID: "b1", Result: "ok  \tplume\t1.42s"},
				},
				Timestamp: now - 850_000,
			},
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{{
					Type: "text",
					Text: "已完成核心组件对齐：\n\n| 模块 | 对齐方式 | 状态 |\n| --- | --- | --- |\n| 思考块 | 无框 24px 流水行 + 16k 尾巴裁剪 | 已完成 |\n| 工具组 | 连续 Step 聚合 + DiffBars 色条 + 词法着色 | 已完成 |\n| 表格与文件芯片 | 极简仅表头线 + 横滚切换 + 文件跳行 | 已完成 |\n\n- **思考块与工具组**：改为无框 24px 流水行，展开后才出现外框与内部分隔线。\n- **左侧问题导航**：移到会话列左侧垂直居中，支持 15 道放大镜刻痕与右侧单问预览。\n\n```go\nfunc buildFlowRow() {\n\t// 紧跟文字的折叠箭头，克制留白\n}\n```",
				}},
				StopReason: llm.StopDone,
				Timestamp:  now - 840_000,
				Usage:      &llm.Usage{Input: 18500, Output: 420, CacheRead: 12000, Total: 30920},
			},
			{
				Role:      llm.RoleUser,
				Content:   []llm.Content{{Type: "text", Text: "你好"}},
				Timestamp: now - 400_000,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "你好！短用户气泡应该紧贴文字宽度，不会撑满 75%。"}},
				StopReason: llm.StopDone,
				Timestamp:  now - 390_000,
			},
			{
				Role:      llm.RoleUser,
				Content:   []llm.Content{{Type: "text", Text: strings.Join(longLines, "\n")}},
				Timestamp: now - 100_000,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "长消息气泡会自动折叠为 10 行并带有底部 3 行柔化渐隐，同时下方操作按钮保持常驻对齐。"}},
				StopReason: llm.StopDone,
				Timestamp:  now - 90_000,
				Usage:      &llm.Usage{Input: 24000, Output: 280, CacheRead: 14000, Total: 38280},
			},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载视觉核验会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 8
		})
		v := h.app.CurrentView()
		v.Messages[1].ThinkingDurationMs = 4200
		h.settle()

		// 截图 1：主会话视图（底部，含短气泡 + 折叠长气泡 + 左侧 QuestionNav 悬停预览）
		if mark1, ok := h.tester.Find("跳转到第 1 个问题：帮我把会话窗样式完整对齐旧版 Plume，重点看思考块、工具组和左侧问题导航。"); ok {
			h.tester.MoveTo(ui.Point{X: mark1.X + mark1.W/2, Y: mark1.Y + mark1.H/2})
			h.tester.Frame()
			h.tester.Advance(250 * time.Millisecond)
			h.tester.Frame()
		}
		saveTesterPNG(t, outDir, prefix+"-01-main-qnav.png", h.tester)

		// 截图 2：滚到顶部，展开思考块与聚合工具组（含 DiffBars + CommandBox + Markdown 表格）+ 离底回底按钮（带未读点）
		h.tester.MoveTo(ui.Point{X: 600, Y: 300})
		v.ListEl.ScrollTo(0, style.Start)
		flushSettle()
		v.UnreadWhileAway = 2
		h.notifyAll()
		flushSettle()
		_ = h.tester.Click("思考过程：思考了 4 秒")
		flushSettle()
		_ = h.tester.Click("查看 2 个文件，修改 1 个文件，运行 1 个命令")
		flushSettle()
		_ = h.tester.Click("修改 chat_tools.go")
		flushSettle()
		_ = h.tester.Click("运行 CGO_ENABLED=0 go test ./...")
		flushSettle()
		saveTesterPNG(t, outDir, prefix+"-02-thinking-tools-diff.png", h.tester)

		// 截图 3：审批卡片（展开态）+ 队列 + 多条引文 + 图片/文件附件条
		v.ListEl.ScrollToEnd()
		v.UnreadWhileAway = 0
		chattools.EnqueueApproval(&h.app.App, agent.ApprovalRequest{
			ID:          "snap-ap-1",
			SessionID:   s.ID,
			ToolName:    "bash",
			Title:       "运行终端命令",
			Summary:     "git status && go test -race ./...",
			Reason:      "命令包含可能写入缓存或访问外部环境的步骤",
			Detail:      "git status && go test -race ./...",
			AllowAlways: true,
		}, make(chan agent.ApprovalDecision, 1), time.Now().Add(5*time.Minute))
		chattools.EnqueueApproval(&h.app.App, agent.ApprovalRequest{
			ID:        "snap-ap-2",
			SessionID: s.ID,
			ToolName:  "write",
			Title:     "写入文件",
			Summary:   "docs/chat.md",
		}, make(chan agent.ApprovalDecision, 1), time.Now().Add(5*time.Minute))
		v.Queue = []session.QueueItem{
			{ID: "q1", Text: "顺便检查暗色主题下的对比度"},
			{ID: "q2", Text: "确认移动端窄屏下的左右边距"},
		}
		h.app.sessions.AddQuote("思考块与工具组均采用无框 24px 流水行，展开后才出现外框。\n这是第二行引文内容用于检查 6 行预览弹窗效果。", "assistant")
		h.app.sessions.AddQuote("短用户气泡应该紧贴文字宽度", "user")
		h.app.Composer.Attachments = []state.PendingAttachment{imgAtt1, imgAtt2, fileAtt}
		h.notifyAll()
		flushSettle()
		saveTesterPNG(t, outDir, prefix+"-03-approval-queue-composer.png", h.tester)

		// 截图 4：点击行内引文芯片打开预览弹窗 + 收起审批卡片
		_ = h.tester.Click("收起确认卡片")
		flushSettle()
		if len(h.app.Composer.Quotes) > 0 {
			if qr := h.app.Composer.QuoteChipRect(h.app.Composer.Quotes[0].Id); qr.W > 0 {
				h.tester.ClickAt(ui.Point{X: qr.X + qr.W/2, Y: qr.Y + qr.H/2})
				flushSettle()
			}
		}
		saveTesterPNG(t, outDir, prefix+"-04-quote-popover-collapsed-approval.png", h.tester)

		// 截图 5：清空覆盖层，展示原地编辑 + 全屏看图器（仅亮色跑一次）
		if themeMode == "light" {
			h.app.Composer.QuotePreviewID = ""
			h.app.Overlays.Approvals = nil
			v.Queue = nil
			h.app.Composer.Quotes = nil
			h.app.Composer.Attachments = nil
			sessionops.BeginInlineEditFor(&h.app.App, "", v.Messages[len(v.Messages)-2])
			h.notifyAll()
			flushSettle()
			saveTesterPNG(t, outDir, prefix+"-05-inline-editor.png", h.tester)

			sessionops.CancelInlineEdit(v.Messages[len(v.Messages)-2])
			h.app.OpenImageLightbox([]state.LightboxImage{
				{Title: "design-mock.png", Path: imgAtt1.MediaPath},
				{Title: "compare-after.png", Path: imgAtt2.MediaPath},
			}, 0)
			flushSettle()
			saveTesterPNG(t, outDir, prefix+"-06-lightbox.png", h.tester)
		}
	}

	renderScene("light", "light")
	renderScene("dark", "dark")
}

func TestChatPhase1MarkdownHooksTableAndLightboxZoomSave(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	projDir := t.TempDir()
	goFile := filepath.Join(projDir, "demo.go")
	_ = os.WriteFile(goFile, []byte("package demo\n\nfunc hello() {\n\tprintln(\"hi\")\n}\n"), 0o644)
	imgFile := filepath.Join(projDir, "chart.png")
	_ = os.WriteFile(imgFile, makeDemoPNG(t, 80, 60, color.RGBA{60, 140, 220, 255}, color.RGBA{30, 80, 160, 255}), 0o644)
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, projDir)

	now := time.Now().UnixMilli()
	s := seedTestSession(t, h, "Markdown 钩子与表格", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查文件链接、图片与表格"}}, Timestamp: now - 5000},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{{
				Type: "text",
				Text: "请看 `demo.go:3` 和 [源码](demo.go#L4)。\n\n![示例图](chart.png)\n\n| 列名 | 说明 |\n| --- | --- |\n| alpha | 一段用于测试表格横滚与换行切换的较长文字内容 |\n",
			}},
			StopReason: llm.StopDone,
			Timestamp:  now - 2000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	sidebarproj.MoveSessionToProject(&h.app.App, &h.app.sidebar.projects, s.ID, h.app.Projects[0].ID)
	h.applyUntil("加载 Markdown 钩子会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()

	ref := chatfilelink.ParseWorkspaceFileRef(&h.app.App, &h.app.chat.filelink, projDir, "demo.go:3")
	if !ref.Ok || ref.Line != 3 || ref.AbsPath != goFile {
		t.Fatalf("工作区文件引用解析异常：%+v", ref)
	}
	h.app.Composer.Md.OnLink(chatfilelink.EncodeFileLinkDest(goFile, 3))
	h.settle()
	if !h.app.Panels.PanelOpen {
		t.Fatal("点击 Markdown 文件芯片应打开右侧文件预览面板")
	}

	src, err := h.app.Composer.Md.LoadImage("chart.png")
	if err != nil || src == nil {
		t.Fatalf("Markdown LoadImage 应成功解码本地图片：src=%v err=%v", src, err)
	}

	if !h.tester.HasText("列名") || !h.tester.HasText("alpha") {
		t.Fatalf("自定义 Markdown 表格未正常渲染，画面上是 %q", h.tester.Texts())
	}

	att, err := deskmedia.SaveImageAttachment(&h.app.App, "export-me.png", makeDemoPNG(t, 64, 64, color.RGBA{90, 180, 120, 255}, color.RGBA{40, 110, 80, 255}), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	savedDst := filepath.Join(t.TempDir(), "saved.png")
	h.app.Host.SaveFileDialog = func(_ mygo.SaveDialogOptions) (string, error) { return savedDst, nil }
	h.app.OpenImageLightbox([]state.LightboxImage{{Title: "export-me.png", Path: att.MediaPath}}, 0)
	h.settle()
	if !h.tester.HasText("100%") {
		t.Fatalf("看图器应显示初始缩放百分比 100%%，画面上是 %q", h.tester.Texts())
	}
	if err := h.tester.Click("放大"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("125%") {
		t.Fatalf("点击放大后应更新为 125%%，画面上是 %q", h.tester.Texts())
	}
	if err := h.tester.Click("另存为"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("等待图片另存为落盘", func() bool {
		_, statErr := os.Stat(savedDst)
		return statErr == nil
	})
	h.app.CloseImageLightbox()
}

func TestChatPhase1ReadOnlyShellStreamArgsAndRunningThinkingProgress(t *testing.T) {
	readOnlyCases := []string{
		"git log --oneline | head -n 5",
		"cd src && rg -n 'hello' .",
		"sed -n '1,20p' chat.go",
		"FOO=bar ls -la 2>/dev/null",
		"find . -name '*.go' | sort | uniq",
	}
	for _, cmd := range readOnlyCases {
		if !agent.IsReadOnlyShellCommand(cmd) {
			t.Errorf("应判定为只读命令：%q", cmd)
		}
	}
	writeCases := []string{
		"sed -i '' 's/a/b/g' chat.go",
		"find . -name '*.tmp' -delete",
		"echo hi > out.txt",
		"git status && rm -rf build",
		"sort -o sorted.txt raw.txt",
	}
	for _, cmd := range writeCases {
		if agent.IsReadOnlyShellCommand(cmd) {
			t.Errorf("不应判定为只读命令：%q", cmd)
		}
	}

	partial := `{"path":"src/new_file.go","content":"package main\nfunc a() {}\nfunc b() {}\n`
	if got := state.ExtractStreamedJSONString(partial, "path"); got != "src/new_file.go" {
		t.Fatalf("流式路径提取失败：got=%q", got)
	}
	if got := chattools.CountStreamedContentLines(partial); got != 4 {
		t.Fatalf("流式行数统计应为 4，got=%d", got)
	}

	code, startLine, note, ok := chattools.ParseReadToolOutput("10: package main\n11: func main() {}\n… 还有 42 行\n")
	if !ok || startLine != 10 || code != "package main\nfunc main() {}" || !strings.Contains(note, "42") {
		t.Fatalf("read 输出解析异常：ok=%v start=%d code=%q note=%q", ok, startLine, code, note)
	}

	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()
	s := seedTestSession(t, h, "思考与失败去重", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查思考态和失败去重"}}, Timestamp: now - 10_000},
		{
			Role:         llm.RoleAssistant,
			Content:      []llm.Content{{Type: "text", Text: ""}},
			StopReason:   llm.StopError,
			ErrorMessage: "401 Unauthorized: API Key 无效",
			Timestamp:    now - 5_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载失败会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()
	if !h.tester.HasText("401 Unauthorized") || !h.tester.HasText("前往设置") {
		t.Fatalf("401 失败卡应含错误原因与前往设置按钮，画面上是 %q", h.tester.Texts())
	}
	if h.tester.HasText("上次请求失败，进度已保留") {
		t.Fatal("有失败卡时不应再在下方重复渲染 ResumeRow")
	}

	v := h.app.CurrentView()
	m := v.Messages[1]
	m.Done = false
	m.Failed = ""
	m.Thinking = "正在逐步推导"
	m.ThinkingStartedAt = h.now()
	m.RunStartedAt = h.now()
	m.EnsureStream().Sync(m.Text, m.Thinking, m.Done, true)
	h.notifyAll()
	h.tester.Frame()
	for i := 0; i < 8; i++ {
		h.tester.Advance(2 * time.Second)
		m.Thinking += "，继续分析更多上下文细节与模块关系"
		m.EnsureStream().Sync(m.Text, m.Thinking, m.Done, true)
		h.notifyAll()
		h.tester.Frame()
	}
	if h.tester.HasText("静候回音") {
		t.Fatalf("模型持续思考期间不应误报「静候回音」，画面上是 %q", h.tester.Texts())
	}
	if !h.tester.HasText("tokens") {
		t.Fatalf("模型持续思考期间应实时估算并展示输出 token，画面上是 %q", h.tester.Texts())
	}
}

// 拖窗口或面板改变对话列宽时，回复正文和输入框在每个栏宽下都左右对齐：
// 栏宽小于正文上限加两侧 48 时（旧做法里输入框固定左右 24 会和正文错开 12～24px）也一样。
func TestChatTranscriptAndComposerAlignAtEveryColumnWidth(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()
	// 回复要长到折行，文字框才铺满正文列，左右边就是正文列的左右边。
	reply := strings.Repeat("这一段回复要足够长才能把正文列铺满，", 12)
	s := seedTestSession(t, h, "正文与输入框对齐", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "问一句"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: reply}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()

	// 覆盖正文列宽 < 912、912～936、936～960、≥ 960 四段，先一路变窄再变宽，和拖分隔条一样。
	for _, width := range []int{1500, 1300, 1240, 1220, 1100, 1240} {
		h.tester.Resize(float32(width), 760)
		// 留白按上一帧量到的列宽算：改完尺寸不等别的帧，量到的就得是最终位置，不能停在差一步的宽度上。
		settledReply, _ := h.tester.Find(reply)
		h.settle()
		replyRect, ok := h.tester.Find(reply)
		if settledReply != replyRect {
			t.Fatalf("窗口宽 %d：改完尺寸时正文在 %.1f～%.1f，之后又挪到 %.1f～%.1f", width,
				settledReply.X, settledReply.X+settledReply.W, replyRect.X, replyRect.X+replyRect.W)
		}
		if !ok {
			t.Fatalf("窗口宽 %d：找不到回复正文", width)
		}
		inputRect, ok := h.tester.Find("消息")
		if !ok {
			t.Fatalf("窗口宽 %d：找不到输入框", width)
		}
		// 单层极简输入框外缘与正文列左右严格对齐；内嵌文本域位于卡片 1px 描边内，左右各对称内缩 1px。
		leftGap := inputRect.X - replyRect.X
		rightGap := (replyRect.X + replyRect.W) - (inputRect.X + inputRect.W)
		if leftGap < 0 || leftGap > 2 || rightGap < 0 || rightGap > 2 || math.Abs(float64(leftGap-rightGap)) > 1 {
			t.Fatalf("窗口宽 %d：正文 %.1f～%.1f，输入框 %.1f～%.1f，左右未对称对齐（leftGap=%.1f rightGap=%.1f）", width,
				replyRect.X, replyRect.X+replyRect.W, inputRect.X, inputRect.X+inputRect.W, leftGap, rightGap)
		}
	}
}

func TestSelectionQuotePopoverAnchoringAndLifecycle(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})

	now := time.Now().UnixMilli()
	targetLine := "项目里已有结构说明，我先读它，并同时看入口和模块目录。"
	userLine := "帮我梳理这个项目的整体架构和核心入口"
	s := seedTestSession(t, h, "划词引用浮条定位", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: userLine}}, Timestamp: now - 10_000},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{{
				Type: "text",
				Text: "我来梳理这个项目，先看整体结构。\n\n" +
					"第一段背景说明用于把目标行推到对话区中下部。\n\n" +
					"第二段补充信息用来拉开和时间分隔线的距离。\n\n" +
					targetLine + "\n\n" +
					strings.Repeat("后续补充说明用于撑出滚动距离。\n\n", 36),
			}},
			StopReason: llm.StopDone,
			Timestamp:  now - 5_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载划词测试会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	// 回到消息区顶部，使时间分隔线、用户气泡与目标回复行都在视口内。
	v := h.app.CurrentView()
	v.ListEl.HoldPlace()
	v.ListEl.ScrollTo(0, style.Start)
	h.settle()

	targetRect, ok := h.tester.Find(targetLine)
	if !ok {
		t.Fatalf("找不到目标回复行，画面上是 %q", h.tester.Texts())
	}
	listRect := v.SelQuote.ListRect
	if targetRect.Y < listRect.Y+90 {
		t.Fatalf("目标行位置不够靠下，无法区分顶部硬编码和就近锚定：target=%+v list=%+v", targetRect, listRect)
	}

	// 1. 双击目标行：先经过防抖等待，再浮在目标行正上方而非消息区顶部。
	clickX := targetRect.X + 120
	clickY := targetRect.Y + targetRect.H/2
	h.tester.ClickAt(ui.Point{X: clickX, Y: clickY})
	h.tester.Advance(50 * time.Millisecond)
	h.tester.ClickCount(ui.Point{X: clickX, Y: clickY}, 2)
	h.tester.Advance(50 * time.Millisecond)
	h.tester.Frame()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("双击后在防抖窗口内不应立刻弹出浮条")
	}

	h.tester.Advance(chattranscript.SelectionDoubleClickWait + 40*time.Millisecond)
	h.tester.Frame()
	quoteBtn, ok := h.tester.Find("引用到输入框")
	if !ok {
		t.Fatalf("双击防抖结束后未弹出「引用到输入框」浮条，画面上是 %q", h.tester.Texts())
	}
	if outDir := os.Getenv("PLUME_SELQUOTE_SHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "01-double-click-reply.png", h.tester)
	}
	// 浮条必须紧贴目标行上方（不能跑到消息区顶边 Top(10)）。
	if quoteBtn.Y+quoteBtn.H > targetRect.Y+2 {
		t.Fatalf("浮条应位于目标行上方：quoteBtn=%+v target=%+v", quoteBtn, targetRect)
	}
	if targetRect.Y-(quoteBtn.Y+quoteBtn.H) > 36 {
		t.Fatalf("浮条距离目标行过远（疑似跑回顶部）：quoteBtn=%+v target=%+v list=%+v", quoteBtn, targetRect, listRect)
	}
	quoteCenterX := quoteBtn.X + quoteBtn.W/2
	if math.Abs(float64(quoteCenterX-clickX)) > 24 {
		t.Fatalf("浮条水平中心应靠近双击位置：quoteCenterX=%.1f clickX=%.1f quoteBtn=%+v", quoteCenterX, clickX, quoteBtn)
	}

	// 2. 滚动消息流：浮条随选区纵坐标同步移动，滚出视口时隐藏。
	beforeScrollY := kit.ScrollY(v.ScrollState)
	beforeBtnY := quoteBtn.Y
	h.tester.Scroll(ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}, 0, 60)
	h.tester.Frame()
	afterScrollY := kit.ScrollY(v.ScrollState)
	if afterScrollY <= beforeScrollY+10 {
		t.Fatalf("滚动消息流未生效：before=%.1f after=%.1f", beforeScrollY, afterScrollY)
	}
	movedBtn, ok := h.tester.Find("引用到输入框")
	if !ok {
		t.Fatal("小幅滚动后选区仍在视口内，浮条不应消失")
	}
	expectedY := beforeBtnY - (afterScrollY - beforeScrollY)
	if math.Abs(float64(movedBtn.Y-expectedY)) > 4 {
		t.Fatalf("滚动后浮条未跟随选区移动：got=%.1f want=%.1f (scrollDelta=%.1f)", movedBtn.Y, expectedY, afterScrollY-beforeScrollY)
	}
	// 大幅向下滚动使选区离开顶部视口，浮条应隐藏。
	h.tester.Scroll(ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}, 0, 600)
	h.settle()
	if h.tester.HasText("引用到输入框") {
		t.Fatalf("选区滚出视口后浮条应隐藏：scrollY=%.1f maxY=%.1f anchorTopDocY=%.1f", kit.ScrollY(v.ScrollState), kit.ScrollMaxY(v.ScrollState), v.SelQuote.AnchorTopDocY)
	}
	// 滚回顶部后点击浮条，应成功添加 assistant 引用并立刻收起且不再残留。
	v.ListEl.ScrollTo(0, style.Start)
	h.settle()
	if err := h.tester.Click("引用到输入框"); err != nil {
		t.Fatalf("点击「引用到输入框」失败：%v", err)
	}
	h.settle()
	if len(h.app.Composer.Quotes) != 1 || h.app.Composer.Quotes[0].From != "assistant" || strings.TrimSpace(h.app.Composer.Quotes[0].Text) == "" {
		t.Fatalf("点击浮条后引用状态异常：%+v", h.app.Composer.Quotes)
	}
	if h.tester.HasText("引用到输入框") {
		t.Fatal("点击「引用到输入框」后浮条应立刻收起且不残留")
	}

	// 3. 拖选用户气泡文字：按压拖动期间不弹出，松手立刻弹出（无需等双击防抖）且来源记为 user。
	userRect, ok := h.tester.Find(userLine)
	if !ok {
		t.Fatalf("找不到用户气泡行，画面上是 %q", h.tester.Texts())
	}
	dragY := userRect.Y + userRect.H/2
	h.tester.Press(ui.Point{X: userRect.X + 8, Y: dragY}, 0)
	h.tester.MoveTo(ui.Point{X: userRect.X + min(userRect.W-8, 120), Y: dragY})
	h.tester.Frame()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("拖拽划词尚未松开时不应弹出浮条")
	}
	h.tester.Release(ui.Point{X: userRect.X + min(userRect.W-8, 120), Y: dragY})
	h.tester.Frame()
	userBtn, ok := h.tester.Find("引用到输入框")
	if !ok {
		t.Fatalf("拖选用户气泡松手后应立刻弹出浮条：userRect=%+v selQuote=%+v scrollY=%.1f", userRect, v.SelQuote, kit.ScrollY(v.ScrollState))
	}
	h.settle()
	userBtn, _ = h.tester.Find("引用到输入框")
	if outDir := os.Getenv("PLUME_SELQUOTE_SHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "02-drag-user-bubble.png", h.tester)
	}
	// 不能跑出消息区顶部压进标题栏。
	if userBtn.Y < listRect.Y-2 {
		t.Fatalf("用户气泡靠近顶边时浮条不应压进标题栏：userBtn=%+v list=%+v", userBtn, listRect)
	}
	if err := h.tester.Click("引用到输入框"); err != nil {
		t.Fatalf("点击用户气泡划词浮条失败：%v", err)
	}
	h.settle()
	if len(h.app.Composer.Quotes) != 2 || h.app.Composer.Quotes[1].From != "user" {
		t.Fatalf("用户气泡划词引用应标记为 user：%+v", h.app.Composer.Quotes)
	}
	if h.tester.HasText("引用到输入框") {
		t.Fatal("二次引用后浮条应立即收起")
	}

	// 4. 选区滚到消息流顶边附近（上方放不下 30px 浮条 + 6px 间距，同时避开 MyGo 32px 边缘自动滚动区），
	// 浮条应自动翻到选区下方且不压进顶部标题栏。
	h.tester.Advance(500 * time.Millisecond)
	targetRect, _ = h.tester.Find(targetLine)
	scrollNeeded := targetRect.Y - listRect.Y - 22
	if scrollNeeded > 0 {
		h.tester.Scroll(ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}, 0, scrollNeeded)
		h.settle()
	}
	topTarget, ok := h.tester.Find(targetLine)
	if !ok {
		t.Fatalf("滚到顶边后找不到目标行")
	}
	topClickX := topTarget.X + 80
	topClickY := topTarget.Y + topTarget.H/2
	h.tester.ClickAt(ui.Point{X: topClickX, Y: topClickY})
	h.tester.Advance(50 * time.Millisecond)
	h.tester.ClickCount(ui.Point{X: topClickX, Y: topClickY}, 2)
	h.tester.Advance(chattranscript.SelectionDoubleClickWait + 40*time.Millisecond)
	h.settle()
	flippedBtn, ok := h.tester.Find("引用到输入框")
	if !ok {
		t.Fatalf("顶边双击后未弹出浮条")
	}
	if outDir := os.Getenv("PLUME_SELQUOTE_SHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "03-top-edge-flip.png", h.tester)
	}
	if flippedBtn.Y < topTarget.Y+topTarget.H-2 {
		t.Fatalf("选区贴近消息区顶边时浮条应翻到选区下方避免压进标题栏：flippedBtn=%+v topTarget=%+v list=%+v", flippedBtn, topTarget, listRect)
	}
	if flippedBtn.Y < listRect.Y {
		t.Fatalf("浮条越过消息区顶边压进标题栏：flippedBtn=%+v list=%+v", flippedBtn, listRect)
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("按 Escape 应关闭划词浮条")
	}

	// 5. 滚回后重新双击，再点击消息流外部（输入框），浮条立即收起且不残留。
	v.ListEl.ScrollTo(0, style.Start)
	h.settle()
	h.tester.Advance(500 * time.Millisecond)
	targetRect, _ = h.tester.Find(targetLine)
	h.tester.ClickAt(ui.Point{X: targetRect.X + 40, Y: targetRect.Y + targetRect.H/2})
	h.tester.Advance(50 * time.Millisecond)
	h.tester.ClickCount(ui.Point{X: targetRect.X + 40, Y: targetRect.Y + targetRect.H/2}, 2)
	h.tester.Advance(chattranscript.SelectionDoubleClickWait + 40*time.Millisecond)
	h.settle()
	if !h.tester.HasText("引用到输入框") {
		t.Fatal("再次双击目标行应弹出浮条")
	}
	if err := h.tester.Focus("消息"); err != nil {
		t.Fatalf("点击输入框失败：%v", err)
	}
	h.settle()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("点击消息流外部（输入框）后浮条应立即收起")
	}
}

func TestTranscriptRepeatedCollapseNoOverflow(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	now := time.Now().UnixMilli()
	readIn1, _ := json.Marshal(map[string]any{"path": "internal/agent/agent.go"})
	readIn2, _ := json.Marshal(map[string]any{"path": "internal/agent/extension.go"})
	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("%d: // sample line %02d in internal/agent/agent.go", i, i))
	}
	readOut := strings.Join(lines, "\n")

	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "帮我梳理这个项目的整体架构"}}, Timestamp: now - 120_000},
		{Role: llm.RoleAssistant, Content: []llm.Content{
			{Type: "text", Text: "核心逻辑集中在几个文件中，先读取 agent 循环。"},
			{Type: "tool_use", ID: "t-read-1", Name: "read", Input: readIn1},
			{Type: "tool_use", ID: "t-read-2", Name: "read", Input: readIn2},
		}, StopReason: llm.StopToolUse, Timestamp: now - 115_000},
		{Role: llm.RoleUser, Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "t-read-1", Result: readOut},
			{Type: "tool_result", ToolUseID: "t-read-2", Result: readOut},
		}, Timestamp: now - 114_000},
	}
	for k := 0; k < 12; k++ {
		msgs = append(msgs,
			llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{
				Type: "text",
				Text: fmt.Sprintf("第 %02d 段架构核实说明：这行文字在视口底部及下方，绝不能在反复展开折叠后越过消息区压到输入框上。", k+1),
			}}, StopReason: llm.StopDone, Timestamp: now - 100_000 + int64(k)*1000},
		)
	}

	s := seedTestSession(t, h, "collapse-overflow", msgs)
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("load session", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) > 5
	})
	h.settle()

	v := h.app.CurrentView()
	// 滚到靠近顶部但 Y > 0（复现录屏里靠上反复展开折叠的场景）。
	v.ListEl.ScrollTo(0, style.Start)
	h.settle()
	baseListRect := v.SelQuote.ListRect
	if baseListRect.H < 200 {
		t.Fatalf("初始消息区高度异常：%+v", baseListRect)
	}
	h.tester.Scroll(ui.Point{X: baseListRect.X + baseListRect.W/2, Y: baseListRect.Y + baseListRect.H/2}, 0, 40)
	h.settle()

	// 先点开工具组，再反复展开/折叠第一个 read 详情多次（每次间隔小于 900ms 锁定窗口）。
	if err := h.tester.Click("查看 2 个文件"); err != nil {
		t.Fatalf("展开工具组失败：%v", err)
	}
	for range 12 {
		h.tester.Frame()
		h.tester.Advance(30 * time.Millisecond)
	}

	outDir := os.Getenv("PLUME_COLLAPSE_SHOT_DIR")
	for round := 0; round < 5; round++ {
		// 展开
		if err := h.tester.Click("查看 agent.go"); err != nil {
			t.Fatalf("第 %d 轮展开失败：%v", round+1, err)
		}
		for range 12 {
			h.tester.Frame()
			h.tester.Advance(30 * time.Millisecond)
		}
		// 收起
		if err := h.tester.Click("查看 agent.go"); err != nil {
			t.Fatalf("第 %d 轮收起失败：%v", round+1, err)
		}
		for range 8 {
			h.tester.Frame()
			h.tester.Advance(25 * time.Millisecond)
		}
		curListRect := v.SelQuote.ListRect
		if curListRect.H > baseListRect.H+1 {
			if outDir != "" {
				saveTesterPNG(t, outDir, "overflow-fail.png", h.tester)
			}
			t.Fatalf("第 %d 轮收起后消息区列表高度撑破容器：got=%.1f base=%.1f slack=%.1f listRect=%+v",
				round+1, curListRect.H, baseListRect.H, v.Slack, curListRect)
		}
		if outDir != "" && round == 4 {
			saveTesterPNG(t, outDir, "after-repeated-collapse.png", h.tester)
		}
		composerRect, ok := h.tester.Find("消息")
		if !ok {
			t.Fatal("找不到输入框")
		}
		if curListRect.Y+curListRect.H > baseListRect.Y+baseListRect.H+1 || composerRect.Y < curListRect.Y {
			t.Fatalf("第 %d 轮收起后全高消息区越界或悬浮输入框位置异常：listBottom=%.1f baseBottom=%.1f composerTop=%.1f slack=%.1f",
				round+1, curListRect.Y+curListRect.H, baseListRect.Y+baseListRect.H, composerRect.Y, v.Slack)
		}
		if v.Slack > baseListRect.H+1 {
			t.Fatalf("第 %d 轮收起后末尾空白不应超过一屏视口高度：slack=%.1f viewH=%.1f",
				round+1, v.Slack, baseListRect.H)
		}
	}

	// 900ms 锁定结束后，视口下方原本就有足够正文，末尾空白应回落清零。
	h.tester.Advance(chattranscript.TranscriptHoldDuration + 100*time.Millisecond)
	h.settle()
	if v.Slack != 0 {
		t.Fatalf("锁定结束后末尾空白应归零，实际 slack=%.1f", v.Slack)
	}
}

func TestTranscriptBottomCollapseHoldsPlaceAndClearsSlack(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	now := time.Now().UnixMilli()
	readIn, _ := json.Marshal(map[string]any{"path": "desktop.go"})
	var lines []string
	for i := 1; i <= 80; i++ {
		lines = append(lines, fmt.Sprintf("%d: line_%02d := value", i, i))
	}
	readOut := strings.Join(lines, "\n")

	var msgs []llm.Message
	for k := 0; k < 6; k++ {
		msgs = append(msgs,
			llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("前期问题 %d", k+1)}}, Timestamp: now - 90_000 + int64(k)*2000},
			llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: strings.Repeat("较长的历史回答段落。", 12)}}, StopReason: llm.StopDone, Timestamp: now - 89_000 + int64(k)*2000},
		)
	}
	msgs = append(msgs,
		llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "看看最后一个文件"}}, Timestamp: now - 20_000},
		llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{
			{Type: "text", Text: "我读一下 desktop.go。"},
			{Type: "tool_use", ID: "t-bottom-read", Name: "read", Input: readIn},
		}, StopReason: llm.StopToolUse, Timestamp: now - 18_000},
		llm.Message{Role: llm.RoleUser, Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "t-bottom-read", Result: readOut},
		}, Timestamp: now - 17_000},
		llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "读完了。"}}, StopReason: llm.StopDone, Timestamp: now - 15_000},
	)

	s := seedTestSession(t, h, "bottom-collapse", msgs)
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("load bottom session", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) > 5
	})
	h.settle()

	v := h.app.CurrentView()
	baseListRect := v.SelQuote.ListRect

	// 在底部展开 read 工具，再滚到底部使展开后的文件框贴底展示。
	if err := h.tester.Click("查看 desktop.go"); err != nil {
		t.Fatalf("展开底部工具失败：%v（文本=%q）", err, h.tester.Texts())
	}
	for range 15 {
		h.tester.Frame()
		h.tester.Advance(30 * time.Millisecond)
	}
	v.ListEl.ScrollToEnd()
	h.settle()

	beforeHdr, ok := h.tester.Find("查看 desktop.go")
	if !ok {
		t.Fatal("贴底展开后找不到工具组标题")
	}

	// 收起它：标题应原地稳住不大幅下坠，且列表高度不撑破。
	if err := h.tester.Click("查看 desktop.go"); err != nil {
		t.Fatalf("收起底部工具失败：%v", err)
	}
	for range 14 {
		h.tester.Frame()
		h.tester.Advance(30 * time.Millisecond)
	}
	afterHdr, ok := h.tester.Find("查看 desktop.go")
	if !ok {
		t.Fatal("收起后找不到工具组标题")
	}
	if diff := math.Abs(float64(afterHdr.Y - beforeHdr.Y)); diff > 8 {
		t.Fatalf("贴底收起时标题应停在原处不往下掉：before=%.1f after=%.1f slack=%.1f", beforeHdr.Y, afterHdr.Y, v.Slack)
	}
	if v.SelQuote.ListRect.H > baseListRect.H+1 {
		t.Fatalf("贴底收起后列表高度撑破容器：got=%.1f base=%.1f", v.SelQuote.ListRect.H, baseListRect.H)
	}

	// 900ms 锁定结束后往上滚回顶部，末尾空白应彻底归零并恢复 FollowEnd。
	h.tester.Advance(chattranscript.TranscriptHoldDuration + 100*time.Millisecond)
	h.settle()
	v.ListEl.ScrollTo(0, style.Start)
	h.settle()
	if v.Slack != 0 {
		t.Fatalf("滚回顶部后末尾空白应清零，实际 slack=%.1f", v.Slack)
	}
	if h.now().Before(v.HoldUntil) {
		t.Fatal("滚回顶部且超过锁定窗口后 HoldUntil 应已结束")
	}
	v.ListEl.ScrollToEnd()
	h.settle()
	if v.ListEl == nil || !v.ListEl.AtEnd() {
		t.Fatal("末尾空白清零且锁定结束后应恢复 FollowEnd")
	}
}

func TestSwitchFromNewSessionNoFlicker(t *testing.T) {
	cloneImage := func(src image.Image) *image.RGBA {
		b := src.Bounds()
		dst := image.NewRGBA(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				dst.Set(x, y, src.At(x, y))
			}
		}
		return dst
	}
	diffPixels := func(a, b image.Image, x0, y0, x1, y1 int) int {
		changed := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				r1, g1, b1, _ := a.At(x, y).RGBA()
				r2, g2, b2, _ := b.At(x, y).RGBA()
				d := math.Abs(float64(r1>>8)-float64(r2>>8)) +
					math.Abs(float64(g1>>8)-float64(g2>>8)) +
					math.Abs(float64(b1>>8)-float64(b2>>8))
				if d > 6 {
					changed++
				}
			}
		}
		return changed
	}

	t.Run("TranscriptLayoutScrollAndFocusBorderStable", func(t *testing.T) {
		h := newHarness(t)
		h.app.Prefs.WideChat = true
		h.app.Prefs.SidebarWidth = 354
		h.app.Prefs.Theme = "dark"
		h.tester.SetDark(true)
		h.tester.Resize(1508, 946)
		h.notifyAll()
		h.tester.Frame()
		h.app.setGateway(testGateway)

		now := time.Now().UnixMilli()
		var msgs []llm.Message
		for i := 0; i < 4; i++ {
			msgs = append(msgs,
				llm.Message{
					Role:      llm.RoleUser,
					Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("第 %d 轮提问：请梳理整个项目的入口模块与状态同步机制。", i+1)}},
					Timestamp: now - int64(500-i*100)*1000,
				},
				llm.Message{
					Role:       llm.RoleAssistant,
					Content:    []llm.Content{{Type: "text", Text: strings.Repeat("这是一段较长的结构说明，用来撑开消息列表产生垂直滚动并验证换行宽度稳定。", 4)}},
					StopReason: llm.StopDone,
					Timestamp:  now - int64(480-i*100)*1000,
				},
			)
		}
		msgs = append(msgs,
			llm.Message{
				Role:      llm.RoleUser,
				Content:   []llm.Content{{Type: "text", Text: "最后总结一下配置项与架构取舍"}},
				Timestamp: now - 30_000,
			},
			llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "## 旁路：配置与状态\n\n| 数据 | 位置 | 更新方式 |\n| --- | --- | --- |\n| 会话 | `sessions/sessions.db` | 每次追加同步写 |\n| 偏好 | `preferences.json` | 内存快照后台顺序落盘 |\n\n需要我继续深入哪一块？"}},
				StopReason: llm.StopDone,
				Timestamp:  now - 10_000,
			},
		)

		s := seedTestSession(t, h, "项目架构梳理", msgs)
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == len(msgs)
		})
		h.settle()

		v := h.app.CurrentView()
		beforeHd, ok := h.tester.Find("旁路：配置与状态")
		if !ok {
			t.Fatalf("切换前找不到正文标题，画面上是 %q", h.tester.Texts())
		}
		beforeInp, ok := h.tester.Find("消息")
		if !ok {
			t.Fatal("切换前找不到输入框")
		}
		beforeY := kit.ScrollY(v.ScrollState)
		beforeImg := cloneImage(h.tester.Image())

		// 切到新对话再切回该会话，检查消息区位置、贴底状态与输入框边框色首帧即到位，无重排与边框过渡闪烁。
		h.app.sessions.OpenSession("")
		h.tester.Frame()
		h.settle()

		h.app.sessions.OpenSession(s.ID)
		h.tester.Frame()
		afterImg0 := cloneImage(h.tester.Image())

		afterHd, ok := h.tester.Find("旁路：配置与状态")
		if !ok {
			t.Fatal("切回后找不到正文标题")
		}
		afterInp, ok := h.tester.Find("消息")
		if !ok {
			t.Fatal("切回后找不到输入框")
		}
		if v.ListEl == nil || !v.ListEl.AtEnd() {
			t.Fatalf("切回会话后应保持贴底，实际 scrollY=%.1f/%.1f atEnd=false", kit.ScrollY(v.ScrollState), kit.ScrollMaxY(v.ScrollState))
		}
		if math.Abs(float64(kit.ScrollY(v.ScrollState)-beforeY)) > 0.5 {
			t.Fatalf("切回会话后滚动位置漂移：before=%.1f after=%.1f", beforeY, kit.ScrollY(v.ScrollState))
		}
		if math.Abs(float64(afterHd.X-beforeHd.X)) > 0.5 || math.Abs(float64(afterHd.Y-beforeHd.Y)) > 0.5 {
			t.Fatalf("切回会话后正文位置漂移：before=%+v after=%+v", beforeHd, afterHd)
		}
		if math.Abs(float64(afterInp.X-beforeInp.X)) > 0.5 || math.Abs(float64(afterInp.W-beforeInp.W)) > 0.5 {
			t.Fatalf("切回会话后输入框位置/宽度漂移：before=%+v after=%+v", beforeInp, afterInp)
		}
		if changed := diffPixels(beforeImg, afterImg0, 400, 45, 1495, 760); changed != 0 {
			t.Fatalf("切回会话后正文区域与切换前存在 %d px 差异，说明发生了重排或位置跳动", changed)
		}

		// 推进若干动画帧：输入框首帧即应处于聚焦态边框色，不应出现 HoverColors 边框过渡闪烁。
		prev := afterImg0
		for step := 1; step <= 4; step++ {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
			cur := cloneImage(h.tester.Image())
			if changed := diffPixels(prev, cur, 400, 760, 1495, 940); changed != 0 {
				t.Fatalf("切回后第 %d 帧输入框区域仍有 %d px 变化（边框聚焦过渡闪烁）", step, changed)
			}
			prev = cur
		}
	})

	t.Run("GitStatusCachedAcrossNewSession", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)

		repo := initTempGitRepo(t)
		if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, repo)
		h.applyUntil("加载 Git 状态", func() bool {
			return h.app.Workspace.GitStatus != nil && h.app.Workspace.GitStatus.IsRepo && len(h.app.Workspace.GitStatus.Changes) == 1
		})

		now := time.Now().UnixMilli()
		s := seedTestSession(t, h, "仓库会话", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "查看状态"}}, Timestamp: now - 5000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "好的"}}, StopReason: llm.StopDone, Timestamp: now - 2000},
		})
		sidebarproj.MoveSessionToProject(&h.app.App, &h.app.sidebar.projects, s.ID, h.app.Projects[0].ID)
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载仓库会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2 && h.app.Workspace.GitStatus != nil
		})
		h.settle()
		branch := h.app.Workspace.GitStatus.Branch
		if branch == "" {
			branch = "HEAD"
		}

		// 切到不绑定项目的新对话：工作区条不显示该仓库 Git 状态。
		h.app.sessions.OpenSession("")
		sidebarproj.SelectWorkspaceProject(&h.app.App, &h.app.sidebar.projects, "")
		h.tester.Frame()
		if h.app.Workspace.GitStatus != nil {
			t.Fatalf("新对话无工作目录时 gitStatus 应为空，实际 %+v", h.app.Workspace.GitStatus)
		}

		// 切回仓库会话：在后台 gitutil.Inspect 尚未回报前，首帧即应命中缓存立即显示分支与改动，不闪空。
		h.app.sessions.OpenSession(s.ID)
		h.tester.Frame()
		if h.app.Workspace.GitStatus == nil || !h.app.Workspace.GitStatus.IsRepo || h.app.Workspace.GitStatus.Branch != branch || len(h.app.Workspace.GitStatus.Changes) != 1 {
			t.Fatalf("切回已查过的仓库目录时应立即命中缓存 Git 状态（含分支 %q 与改动数 1），实际 %+v", branch, h.app.Workspace.GitStatus)
		}

		// 后台静默刷新仍应正常完成。
		h.applyUntil("后台刷新 Git 状态完成", func() bool {
			return !h.app.Workspace.GitStatusBusy && h.app.Workspace.GitStatus != nil && h.app.Workspace.GitStatus.IsRepo
		})
	})

	t.Run("ColdSessionLoadingKeepsComposerMounted", func(t *testing.T) {
		h := newHarness(t)
		h.app.Prefs.WideChat = true
		h.app.Prefs.SidebarWidth = 354
		h.tester.Resize(1508, 946)
		h.notifyAll()
		h.tester.Frame()
		h.app.setGateway(testGateway)

		now := time.Now().UnixMilli()
		s := seedTestSession(t, h, "冷会话", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "你好"}}, Timestamp: now - 5000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "你好，这是历史回复"}}, StopReason: llm.StopDone, Timestamp: now - 2000},
		})
		// 确保从新会话切入未缓存的冷会话。
		h.app.sessions.OpenSession("")
		h.tester.Frame()
		h.settle()

		h.app.sessions.OpenSession(s.ID)
		// 故意不先 drain h.updates，检查 view.loading == true 时的首帧。
		h.tester.Frame()
		v := h.app.CurrentView()
		if v == nil || !v.Loading {
			t.Fatalf("未处理后台加载回调前应处于 loading 状态，实际 view=%+v", v)
		}
		loadingInp, ok := h.tester.Find("消息")
		if !ok {
			t.Fatalf("冷会话加载中应保留底部输入框不闪失，画面上是 %q", h.tester.Texts())
		}

		// 加载中按 Enter 不应吞掉草稿。
		if err := h.tester.Focus("消息"); err != nil {
			t.Fatalf("加载中聚焦输入框失败：%v", err)
		}
		h.tester.Type("草稿内容")
		if h.app.Composer.Input != "草稿内容" {
			t.Fatalf("加载中输入草稿应写入输入框，实际 input=%q", h.app.Composer.Input)
		}
		h.tester.Key(0, ui.KeyEnter)
		if h.app.Composer.Input != "草稿内容" {
			t.Fatalf("会话加载中按 Enter 不应清空草稿，实际 input=%q", h.app.Composer.Input)
		}

		// 加载完成后输入框横向位置与宽度保持一致，不跳动。
		h.applyUntil("冷会话加载完成", func() bool {
			return !v.Loading && len(v.Messages) == 2
		})
		loadedInp, ok := h.tester.Find("消息")
		if !ok {
			t.Fatal("冷会话加载完成后找不到输入框")
		}
		if math.Abs(float64(loadedInp.X-loadingInp.X)) > 0.5 || math.Abs(float64(loadedInp.W-loadingInp.W)) > 0.5 {
			t.Fatalf("冷会话加载前后输入框发生跳动：loading=%+v loaded=%+v", loadingInp, loadedInp)
		}
	})
}

func TestToolOutputCopyButtonClearsScrollbarAndReadWraps(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()

	// 1. 准备超长命令输出（触发 300px 竖向滚动条）与带超长行的 read 文件输出。
	var outLines []string
	for i := 1; i <= 40; i++ {
		outLines = append(outLines, fmt.Sprintf("output line %02d: verifying copy button clears vertical scrollbar track cleanly", i))
	}
	longOut := strings.Join(outLines, "\n")

	var readLongLines []string
	for i := 1; i <= 30; i++ {
		readLongLines = append(readLongLines, fmt.Sprintf("%d: func sendTurn%02d(view *sessionView, text string, images []llm.Content, isContinue bool, model composerModel, extraContext string) error { return nil }", 1054+i, i))
	}
	readLongLines = append(readLongLines, "... (已显示第 1055–1084 行，共 2282 行)")
	readLongResult := strings.Join(readLongLines, "\n")

	readShortWideResult := strings.Join([]string{
		"1: " + strings.Repeat("wideTokenSegment_", 25),
		"2: " + strings.Repeat("anotherWideSegment_", 25),
		"3: " + strings.Repeat("thirdWideSegment_", 25),
	}, "\n")
	readShortCompactResult := "1: package main\n2: func main() {}\n"

	bashIn, _ := json.Marshal(map[string]any{"command": "echo long-output"})
	readLongIn, _ := json.Marshal(map[string]any{"path": "app.go", "offset": 1055, "limit": 30})
	readWideIn, _ := json.Marshal(map[string]any{"path": "minified.js"})
	readCompactIn, _ := json.Marshal(map[string]any{"path": "small.go"})

	s := seedTestSession(t, h, "工具框复制按钮与自动换行", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查工具详情框"}}, Timestamp: now - 20_000},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "t-bash", Name: "bash", Input: bashIn},
				{Type: "tool_use", ID: "t-read-long", Name: "read", Input: readLongIn},
				{Type: "tool_use", ID: "t-read-wide", Name: "read", Input: readWideIn},
				{Type: "tool_use", ID: "t-read-small", Name: "read", Input: readCompactIn},
			},
			StopReason: llm.StopToolUse,
			Timestamp:  now - 15_000,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "t-bash", Result: longOut},
				{Type: "tool_result", ToolUseID: "t-read-long", Result: readLongResult},
				{Type: "tool_result", ToolUseID: "t-read-wide", Result: readShortWideResult},
				{Type: "tool_result", ToolUseID: "t-read-small", Result: readShortCompactResult},
			},
			Timestamp: now - 12_000,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "检查完成。"}},
			StopReason: llm.StopDone,
			Timestamp:  now - 5_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载工具框会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 3
	})
	h.settle()

	v := h.app.CurrentView()
	if len(v.Messages[1].ToolCalls) != 4 {
		t.Fatalf("应有 4 条工具调用，实际 %d", len(v.Messages[1].ToolCalls))
	}
	// 展开工具组以及 bash / 三个 read 条目。
	const groupHeadline = "运行 1 个命令，查看 3 个文件"
	if err := h.tester.Click(groupHeadline); err != nil {
		t.Fatalf("展开工具组失败：%v（画面：%q）", err, h.tester.Texts())
	}
	h.settle()

	// 先展开 bash 条目（其余收起，避免撑出视口），验证命令框与输出框的复制按钮定位。
	v.Messages[1].ToolCalls[0].Expanded = true
	h.notifyAll()
	h.tester.Frame()
	h.settle()

	// 2. 验证一体化 bash 执行卡顶栏的复制命令 / 复制输出按钮与超长输出折叠切换（无内部滚动条遮挡）。
	dollarRect, ok := h.tester.Find("$")
	if !ok {
		t.Fatalf("找不到 bash 命令框 $ 前缀，画面上是 %q", h.tester.Texts())
	}
	cmdCopyRect, ok := h.tester.Find("复制命令")
	if !ok {
		t.Fatalf("一体化 bash 命令区顶栏应常驻「复制命令」按钮，画面上是 %q", h.tester.Texts())
	}
	outCopyRect, ok := h.tester.Find("复制输出")
	if !ok {
		t.Fatalf("一体化 bash 输出区顶栏应常驻「复制输出」按钮，画面上是 %q", h.tester.Texts())
	}
	if cmdCopyRect.Y >= dollarRect.Y || outCopyRect.Y <= dollarRect.Y {
		t.Fatalf("复制命令与复制输出按钮应分别位于各自顶栏且与正文零遮挡：dollar=%+v cmdCopy=%+v outCopy=%+v", dollarRect, cmdCopyRect, outCopyRect)
	}
	if err := h.tester.Click("复制输出"); err != nil {
		t.Fatalf("点击复制输出失败：%v", err)
	}
	h.tester.Frame()
	if h.tester.Clipboard() != longOut {
		t.Fatalf("点击复制输出应复制完整 40 行结果，实际长度=%d 期望=%d", len(h.tester.Clipboard()), len(longOut))
	}
	if !h.tester.HasText("展开全部（共 40 行）") {
		t.Fatalf("40 行 bash 输出默认应折叠预览并展示「展开全部（共 40 行）」，画面上是 %q", h.tester.Texts())
	}
	if err := h.tester.Click("展开全部（共 40 行）"); err != nil {
		t.Fatalf("点击展开全部失败：%v", err)
	}
	h.settle()
	if !h.tester.HasText("output line 40") || !h.tester.HasText("收起") {
		t.Fatalf("点击展开全部后应展示完整 40 行输出并切为「收起」，画面上是 %q", h.tester.Texts())
	}
	if outDir := os.Getenv("PLUME_TOOL_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "tool-output-copy.png", h.tester)
	}
	if err := h.tester.Click("收起"); err != nil {
		t.Fatalf("点击收起失败：%v", err)
	}
	h.settle()
	if h.tester.HasText("output line 40") || !h.tester.HasText("展开全部（共 40 行）") {
		t.Fatalf("点击收起后应恢复默认预览态，画面上是 %q", h.tester.Texts())
	}

	// 3. 切到 read 条目展开，验证均开启自动换行、长文件默认折叠切换、短文件无折叠栏。
	v.Messages[1].ToolCalls[0].Expanded = false
	v.Messages[1].ToolCalls[1].Expanded = true
	v.Messages[1].ToolCalls[2].Expanded = true
	v.Messages[1].ToolCalls[3].Expanded = true
	h.notifyAll()
	h.tester.Frame()
	h.settle()

	readLongTC := v.Messages[1].ToolCalls[1]
	readWideTC := v.Messages[1].ToolCalls[2]
	readSmallTC := v.Messages[1].ToolCalls[3]
	if readLongTC.ReadEdState == nil || !readLongTC.ReadEdState.SoftWrap {
		t.Fatalf("长文件 read 视图应开启 SoftWrap：state=%+v", readLongTC.ReadEdState)
	}
	if readWideTC.ReadEdState == nil || !readWideTC.ReadEdState.SoftWrap {
		t.Fatalf("超长单行 read 视图应开启 SoftWrap：state=%+v", readWideTC.ReadEdState)
	}
	if readSmallTC.ReadEdState == nil || !readSmallTC.ReadEdState.SoftWrap {
		t.Fatalf("短文件 read 视图应开启 SoftWrap：state=%+v", readSmallTC.ReadEdState)
	}
	if !h.tester.HasText("展开全部（共 30 行）") {
		t.Fatalf("30 行 read 文件默认应折叠预览并展示「展开全部（共 30 行）」，画面上是 %q", h.tester.Texts())
	}
	if h.tester.HasText("展开全部（共 2 行）") {
		t.Fatal("2 行短文件不应出现折叠切换栏")
	}

	// 只留长文件 app.go 展开以便稳妥停在主视口内，验证横向滚轮不会横向滚动且无横向滚动条。
	v.Messages[1].ToolCalls[2].Expanded = false
	v.Messages[1].ToolCalls[3].Expanded = false
	h.notifyAll()
	h.tester.Frame()
	h.settle()
	v.ListEl.ScrollTo(0, style.Start)
	h.settle()
	readPathRect, ok := h.tester.Find("打开文件：app.go")
	if !ok {
		t.Fatalf("找不到 app.go 路径按钮，画面上是 %q", h.tester.Texts())
	}
	edCenterX := readPathRect.X + 180
	edCenterY := max(v.SelQuote.ListRect.Y+60, readPathRect.Y+readPathRect.H+80)
	h.tester.MoveTo(ui.Point{X: edCenterX, Y: edCenterY})
	h.settle()
	if outDir := os.Getenv("PLUME_TOOL_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "tool-read-wrap.png", h.tester)
	}
	before := bytes.Clone(h.tester.Image().Pix)
	h.tester.Scroll(ui.Point{X: edCenterX, Y: edCenterY}, 240, 0)
	h.tester.Frame()
	after := h.tester.Image().Pix
	if !bytes.Equal(before, after) {
		t.Fatal("read 代码框开启自动换行后，横向滚轮不应引起内容横向滚动或画面变化")
	}
}

func TestToolCallDetailHasNoBackgroundFill(t *testing.T) {
	runCase := func(t *testing.T, themeMode string, dark bool) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		h.app.Prefs.Theme = themeMode
		h.tester.SetDark(dark)
		h.tester.Resize(1240, 860)
		h.notifyAll()
		h.tester.Frame()
		now := time.Now().UnixMilli()

		okCmdIn, _ := json.Marshal(map[string]any{"command": "echo ok"})
		errCmdIn, _ := json.Marshal(map[string]any{"command": "false"})
		readIn, _ := json.Marshal(map[string]any{"path": "small.go"})
		editIn, _ := json.Marshal(map[string]any{"path": "demo.go"})

		const okOutput = "normal-output-sample"
		const errOutput = "error-output-sample"
		s := seedTestSession(t, h, "工具结果无背景色-"+themeMode, []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查工具调用结果背景"}}, Timestamp: now - 20_000},
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "t-ok", Name: "bash", Input: okCmdIn},
					{Type: "tool_use", ID: "t-err", Name: "bash", Input: errCmdIn},
					{Type: "tool_use", ID: "t-read", Name: "read", Input: readIn},
					{Type: "tool_use", ID: "t-edit", Name: "edit", Input: editIn},
				},
				StopReason: llm.StopToolUse,
				Timestamp:  now - 15_000,
			},
			{
				Role: llm.RoleUser,
				Content: []llm.Content{
					{Type: "tool_result", ToolUseID: "t-ok", Result: okOutput},
					{Type: "tool_result", ToolUseID: "t-err", Result: errOutput, IsError: true},
					{Type: "tool_result", ToolUseID: "t-read", Result: "1: package main\n2: func main() {}\n"},
					{
						Type:      "tool_result",
						ToolUseID: "t-edit",
						Result:    "edited",
						DiffPath:  "demo.go",
						DiffOld:   "package main\n\nfunc demo() {\n\tprintln(\"old\")\n}\n",
						DiffNew:   "package main\n\nfunc demo() {\n\tprintln(\"new\")\n}\n",
					},
				},
				Timestamp: now - 12_000,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "完成。"}},
				StopReason: llm.StopDone,
				Timestamp:  now - 5_000,
			},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 3
		})
		h.settle()

		v := h.app.CurrentView()
		if err := h.tester.Click("运行 2 个命令（1 个失败），查看 1 个文件，修改 1 个文件"); err != nil {
			t.Fatalf("展开工具组失败：%v（画面：%q）", err, h.tester.Texts())
		}
		for _, tc := range v.Messages[1].ToolCalls {
			tc.Expanded = true
		}
		h.notifyAll()
		// 将指针移到窗口左上空白处，避免悬停底色干扰像素采样。
		h.tester.MoveTo(ui.Point{X: 2, Y: 2})
		h.tester.Frame()
		h.settle()

		if outDir := os.Getenv("PLUME_TOOL_SNAPSHOT_DIR"); outDir != "" {
			saveTesterPNG(t, outDir, "tool-detail-nobg-"+themeMode+".png", h.tester)
		}

		p := kit.PlumePalette(dark, style.Color{}, h.app.Prefs.ContrastValue())
		want := color.RGBA{R: p.Shell.R, G: p.Shell.G, B: p.Shell.B, A: 255}
		img := h.tester.Image()
		scaleX := float32(img.Bounds().Dx()) / 1240
		scaleY := float32(img.Bounds().Dy()) / 860
		assertShellPixel := func(label string, x, y float32) {
			t.Helper()
			px := int(math.Round(float64(x * scaleX)))
			py := int(math.Round(float64(y * scaleY)))
			got := img.RGBAAt(px, py)
			if got != want {
				t.Errorf("[%s] %s (%d,%d) 像素=%+v，期望与页面底色一致 %+v", themeMode, label, px, py, got, want)
			}
		}

		// 1. bash 命令框内部空白（$ 右侧远端空白处）应为页面底色，无灰底。
		dollarRect, ok := h.tester.Find("$")
		if !ok {
			t.Fatalf("找不到 bash 命令框 $ 前缀")
		}
		assertShellPixel("bash 命令框背景", dollarRect.X+260, dollarRect.Y+dollarRect.H/2)

		// 2. bash 正常输出空白处应为页面底色，且紧贴上方不应有独立边框线。
		okOutRect, ok := h.tester.Find(okOutput)
		if !ok {
			t.Fatalf("找不到 bash 正常输出文本")
		}
		assertShellPixel("bash 正常输出背景", okOutRect.X+260, okOutRect.Y+okOutRect.H/2)
		assertShellPixel("bash 正常输出无上边框", okOutRect.X+260, okOutRect.Y-2)

		// 3. bash 错误输出空白处应为页面底色（仅红字，无淡红背景）。
		errOutRect, ok := h.tester.Find(errOutput)
		if !ok {
			t.Fatalf("找不到 bash 错误输出文本")
		}
		assertShellPixel("bash 错误输出背景", errOutRect.X+260, errOutRect.Y+errOutRect.H/2)

		// 4. read 代码框空白处应为页面底色。
		readPathRect, ok := h.tester.Find("打开文件：small.go")
		if !ok {
			t.Fatalf("找不到 read 文件路径按钮")
		}
		assertShellPixel("read 代码框背景", readPathRect.X+260, readPathRect.Y+readPathRect.H+20)

		// 5. 先滚动到底部让 edit DiffView 完整暴露在底部输入框上方，再采样未改上下文行背景。
		scrollSt := kit.EnsureScroll(&v.ScrollState)
		scrollSt.ScrollTo(0, scrollSt.MaxY())
		h.tester.Frame()
		h.settle()
		img = h.tester.Image()
		editPathRect, ok := h.tester.Find("打开文件：demo.go")
		if !ok {
			t.Fatalf("找不到 edit 文件路径按钮")
		}
		assertShellPixel("edit diff 未改行背景", editPathRect.X+260, editPathRect.Y+editPathRect.H+16)
	}

	t.Run("light", func(t *testing.T) { runCase(t, "light", false) })
	t.Run("dark", func(t *testing.T) { runCase(t, "dark", true) })
}

// TestToolCallLabelAlignsLegacyPlume 验证工具调用文案对齐旧版 Plume call-words.ts：
// bash/glob/grep 带 description 时直接展示说明本身，不拼「运行 / 正在运行」等动作前缀；
// 未带 description 时才退回「运行 <命令>」「运行命令」等分时态兜底。
func TestToolCallLabelAlignsLegacyPlume(t *testing.T) {
	bashWithDesc, _ := json.Marshal(map[string]any{
		"command":     "sed -n '1,40p' app.go",
		"description": "查看会话表结构与模型工厂",
	})
	bashNoDesc, _ := json.Marshal(map[string]any{
		"command": "go test ./...",
	})
	globWithDesc, _ := json.Marshal(map[string]any{
		"pattern":     "**/*.go",
		"description": "查找所有 Go 源码文件",
	})
	grepWithDesc, _ := json.Marshal(map[string]any{
		"pattern":     "formatToolCallLabel",
		"description": "定位工具标签格式化函数",
	})

	cases := []struct {
		name    string
		tc      *state.ToolCallEntry
		running bool
		want    chattools.ToolCallLabel
	}{
		{
			name:    "bash_desc_done",
			tc:      &state.ToolCallEntry{Name: "bash", Input: bashWithDesc, Done: true},
			running: false,
			want:    chattools.ToolCallLabel{Verb: "查看会话表结构与模型工厂"},
		},
		{
			name:    "bash_desc_running",
			tc:      &state.ToolCallEntry{Name: "bash", Input: bashWithDesc},
			running: true,
			want:    chattools.ToolCallLabel{Verb: "查看会话表结构与模型工厂"},
		},
		{
			name:    "bash_desc_unclosed_stays_bare",
			tc:      &state.ToolCallEntry{Name: "bash", PartialInput: `{"command":"git status","description":"检查工作区改动"`, Pending: true},
			running: true,
			want:    chattools.ToolCallLabel{Verb: "正在运行命令"},
		},
		{
			name:    "write_streamed_path_and_lines",
			tc:      &state.ToolCallEntry{Name: "write", PartialInput: `{"path":"src/new_file.go","content":"a\nb\n`, Pending: true},
			running: true,
			want:    chattools.ToolCallLabel{Verb: "正在新建", Subject: "new_file.go", Note: "已写 3 行"},
		},
		{
			name:    "bash_cmd_done",
			tc:      &state.ToolCallEntry{Name: "bash", Input: bashNoDesc, Done: true},
			running: false,
			want:    chattools.ToolCallLabel{Verb: "运行", Subject: "go test ./..."},
		},
		{
			name:    "bash_cmd_running",
			tc:      &state.ToolCallEntry{Name: "bash", Input: bashNoDesc},
			running: true,
			want:    chattools.ToolCallLabel{Verb: "正在运行", Subject: "go test ./..."},
		},
		{
			name:    "bash_bare_running",
			tc:      &state.ToolCallEntry{Name: "bash", Pending: true},
			running: true,
			want:    chattools.ToolCallLabel{Verb: "正在运行命令"},
		},
		{
			name:    "bash_bare_done",
			tc:      &state.ToolCallEntry{Name: "bash", Done: true},
			running: false,
			want:    chattools.ToolCallLabel{Verb: "运行命令"},
		},
		{
			name:    "glob_desc",
			tc:      &state.ToolCallEntry{Name: "glob", Input: globWithDesc, Done: true},
			running: false,
			want:    chattools.ToolCallLabel{Verb: "查找所有 Go 源码文件"},
		},
		{
			name:    "grep_desc",
			tc:      &state.ToolCallEntry{Name: "grep", Input: grepWithDesc, Done: true},
			running: false,
			want:    chattools.ToolCallLabel{Verb: "定位工具标签格式化函数"},
		},
		{
			name:    "ls_pending_bare",
			tc:      &state.ToolCallEntry{Name: "ls", Pending: true},
			running: true,
			want:    chattools.ToolCallLabel{Verb: "正在浏览目录"},
		},
	}
	for _, tc := range cases {
		got := chattools.FormatToolCallLabel(tc.tc, tc.running, "/tmp/ws")
		if got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
	if got := chattools.DescribeRunningCalls([]*state.ToolCallEntry{{Name: "bash", Input: bashWithDesc}}, "/tmp/ws"); got != "查看会话表结构与模型工厂" {
		t.Fatalf("运行行单个带说明 bash 不应带「正在运行」前缀，实际=%q", got)
	}

	// 端到端 UI 验证：工具组展开行与单独一次调用均直接显示 description，不带「运行」前缀。
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()
	bashDesc2, _ := json.Marshal(map[string]any{
		"command":     "sed -n '1,60p' chat_tools.go",
		"description": "查看审批队列与 LLM 流式入口",
	})
	bashSingle, _ := json.Marshal(map[string]any{
		"command":     "sed -n '1,40p' app.go",
		"description": "读取 showSession 的历史装载",
	})
	s := seedTestSession(t, h, "工具说明展示对齐", []llm.Message{
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "检查工具调用显示"}},
			Timestamp: now - 30_000,
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "b1", Name: "bash", Input: bashWithDesc},
				{Type: "tool_use", ID: "b2", Name: "bash", Input: bashDesc2},
				{Type: "tool_use", ID: "b3", Name: "bash", Input: bashNoDesc},
			},
			StopReason: llm.StopToolUse,
			Timestamp:  now - 25_000,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "b1", Result: "ok 1"},
				{Type: "tool_result", ToolUseID: "b2", Result: "ok 2"},
				{Type: "tool_result", ToolUseID: "b3", Result: "PASS"},
			},
			Timestamp: now - 20_000,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "第一段检查完成。"}},
			StopReason: llm.StopDone,
			Timestamp:  now - 15_000,
		},
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "再看一条单独调用"}},
			Timestamp: now - 10_000,
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "b4", Name: "bash", Input: bashSingle},
			},
			StopReason: llm.StopToolUse,
			Timestamp:  now - 8_000,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "b4", Result: "ok 4"},
			},
			Timestamp: now - 6_000,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "全部完成。"}},
			StopReason: llm.StopDone,
			Timestamp:  now - 2_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载工具标签测试会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 6
	})
	h.settle()

	if err := h.tester.Click("运行 3 个命令"); err != nil {
		t.Fatalf("展开 3 个命令工具组失败：%v（画面：%q）", err, h.tester.Texts())
	}
	h.settle()

	if outDir := os.Getenv("PLUME_TOOL_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "tool-bash-desc.png", h.tester)
	}

	if !h.tester.HasText("查看会话表结构与模型工厂") || !h.tester.HasText("查看审批队列与 LLM 流式入口") {
		t.Fatalf("展开后的带说明 bash 行应直接显示说明，画面上是 %q", h.tester.Texts())
	}
	if h.tester.HasText("运行 查看会话表结构与模型工厂") || h.tester.HasText("运行 查看审批队列与 LLM 流式入口") {
		t.Fatalf("带说明的 bash 行前面不应再拼接「运行」，画面上是 %q", h.tester.Texts())
	}
	if !h.tester.HasText("运行 go test ./...") {
		t.Fatalf("未写说明的 bash 行仍应显示「运行 <命令>」，画面上是 %q", h.tester.Texts())
	}
	if !h.tester.HasText("读取 showSession 的历史装载") || h.tester.HasText("运行 读取 showSession 的历史装载") {
		t.Fatalf("单独一次带说明的 bash 调用标题应直接显示说明、不带「运行」，画面上是 %q", h.tester.Texts())
	}
	if err := h.tester.Click("查看会话表结构与模型工厂"); err != nil {
		t.Fatalf("点击带说明的 bash 行展开详情失败：%v", err)
	}
	h.settle()
	if !h.tester.HasText("$") || !h.tester.HasText("ok 1") {
		t.Fatalf("展开带说明的 bash 行后应看到命令与输出，画面上是 %q", h.tester.Texts())
	}
}

func TestMarkdownTableWidthAndWrapTogglePlacement(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()

	// 准备一张窄表（不溢出，复现「旁路：配置与状态」场景）和一张宽表（必然横向溢出）。
	md := strings.Join([]string{
		"**旁路：配置与状态**",
		"",
		"| 数据 | 位置 | 更新方式 |",
		"| --- | --- | --- |",
		"| 会话 | `sessions/sessions.db` | 每次追加/节流更新，同步写 |",
		"| 偏好 | `preferences.json` | 后台按序写临时文件再 rename |",
		"",
		"**宽表：横向溢出与换行切换**",
		"",
		"| 维度 | 旧实现路径 | 当前 MyGo 实现 | 补充说明 |",
		"| --- | --- | --- | --- |",
		"| 主进程与渲染 | `apps/desktop/src/main/index.ts` 与渲染进程 RPC | 单进程 goroutine 配合 `Window.Update` 回到主线程绘制 | 列宽超过阅读栏时应出现框内横滚并在表头右上角浮出换行开关 |",
		"| 持久化存储 | `~/.plume/sessions/sessions.db` 与 `settings.json` | `~/.plume-mygo/sessions/sessions.db` 与 `preferences.json` | 切换自动换行后表头与正文各列应保持垂直对齐且按钮留在表框内 |",
	}, "\n")

	s := seedTestSession(t, h, "Markdown 表格宽度与换行按钮定位", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "展示窄表与宽表"}}, Timestamp: now - 5_000},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: md}},
			StopReason: llm.StopDone,
			Timestamp:  now - 2_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载 Markdown 表格测试会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()

	findTables := func() []ui.AccessInfo {
		var out []ui.AccessInfo
		for _, a := range h.tester.AccessAll() {
			if a.Role == ui.RoleTable {
				out = append(out, a)
			}
		}
		return out
	}

	tables := findTables()
	if len(tables) != 2 {
		t.Fatalf("应渲染 2 张 Markdown 表格，实际找到 %d 张", len(tables))
	}
	narrowTbl, wideTbl := tables[0], tables[1]

	// 1. 窄表未溢出：应按栏宽铺满（不再缩成比阅读栏窄半截的盒子），且悬停时不应弹出「自动换行」按钮。
	if narrowTbl.Bounds.W < 600 {
		t.Fatalf("窄表应铺满阅读栏外框而非收缩到内容宽度，实际宽度=%.1f（bounds=%+v）", narrowTbl.Bounds.W, narrowTbl.Bounds)
	}
	h.tester.MoveTo(ui.Point{X: narrowTbl.Bounds.X + 40, Y: narrowTbl.Bounds.Y + 16})
	h.tester.Frame()
	// 溢出的另一张表保留可 Tab 到达的按钮；只检查窄表自身的区域。
	for _, btn := range h.tester.AccessAll() {
		if btn.Name == "自动换行" && narrowTbl.Bounds.Contains(ui.Point{X: btn.Bounds.X, Y: btn.Bounds.Y}) {
			t.Fatalf("未横向溢出的窄表悬停时不应显示「自动换行」按钮，却在 %+v 出现", btn.Bounds)
		}
	}
	if outDir := os.Getenv("PLUME_TABLE_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "md-table-narrow-hover.png", h.tester)
	}

	// 2. 宽表溢出：悬停时应显示「自动换行」按钮，且按钮严格落在表框可见右上角表头内（与窄表右缘对齐）。
	// MyGo 1.0 的 AccessInfo.Bounds 是经 ScrollView 裁剪后的可见矩形，真实溢出宽通过未裁剪的 Find(表头首末列) 跨度核验。
	visibleLeft := narrowTbl.Bounds.X
	visibleRight := narrowTbl.Bounds.X + narrowTbl.Bounds.W
	wideContentWidth := func() float32 {
		t.Helper()
		firstCol, ok1 := h.tester.Find("维度")
		lastCol, ok2 := h.tester.Find("补充说明")
		if !ok1 || !ok2 {
			t.Fatalf("未找到宽表首末列表头：ok1=%v ok2=%v", ok1, ok2)
		}
		return (lastCol.X + lastCol.W) - firstCol.X
	}
	if wideW := wideContentWidth(); wideW <= narrowTbl.Bounds.W+20 {
		t.Fatalf("宽表内容宽度应明显超出阅读栏以触发横滚：wideW=%.1f narrowW=%.1f", wideW, narrowTbl.Bounds.W)
	}
	h.tester.MoveTo(ui.Point{X: visibleLeft + 40, Y: wideTbl.Bounds.Y + 16})
	h.tester.Frame()
	wrapBtn, ok := h.tester.Find("自动换行")
	if !ok {
		t.Fatalf("悬停横向溢出的宽表后应显示「自动换行」按钮，画面上是 %q", h.tester.Texts())
	}
	if wrapBtn.X < visibleLeft || wrapBtn.X+wrapBtn.W > visibleRight+0.5 {
		t.Fatalf("「自动换行」按钮超出表格可见水平范围：btn=%+v visibleX=[%.1f, %.1f]", wrapBtn, visibleLeft, visibleRight)
	}
	if rightInset := visibleRight - (wrapBtn.X + wrapBtn.W); rightInset < 4 || rightInset > 12 {
		t.Fatalf("「自动换行」按钮应紧贴表框内侧右上角，实际距右缘=%.1f（btn=%+v visibleRight=%.1f）", rightInset, wrapBtn, visibleRight)
	}
	if wrapBtn.Y < wideTbl.Bounds.Y || wrapBtn.Y+wrapBtn.H > wideTbl.Bounds.Y+42 {
		t.Fatalf("「自动换行」按钮应位于表头高度内：btn=%+v tableY=%.1f", wrapBtn, wideTbl.Bounds.Y)
	}
	if outDir := os.Getenv("PLUME_TABLE_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "md-table-wide-hover.png", h.tester)
	}

	// 3. 点击切换为自动换行：按钮变为「横向滚动」并留在表框右上角，表宽收回栏宽且表头与正文列宽对齐。
	wideUnwrappedH := wideTbl.Bounds.H
	if err := h.tester.Click("自动换行"); err != nil {
		t.Fatalf("点击「自动换行」失败：%v", err)
	}
	h.settle()

	tables = findTables()
	if len(tables) != 2 {
		t.Fatalf("切换换行后应仍有 2 张表格，实际 %d", len(tables))
	}
	wideWrapped := tables[1]
	if diff := wideWrapped.Bounds.W - narrowTbl.Bounds.W; diff < -2 || diff > 2 {
		t.Fatalf("换行态宽表宽度应与栏宽一致：wrappedW=%.1f narrowW=%.1f", wideWrapped.Bounds.W, narrowTbl.Bounds.W)
	}
	if wideWrapped.Bounds.H <= wideUnwrappedH+10 {
		t.Fatalf("宽表切换自动换行后高度应增加：before=%.1f after=%.1f", wideUnwrappedH, wideWrapped.Bounds.H)
	}
	unWrapBtn, ok := h.tester.AccessByRole(ui.RoleButton, "横向滚动")
	if !ok {
		t.Fatalf("换行态下应常驻「横向滚动」切换按钮，画面上是 %q", h.tester.Texts())
	}
	if unWrapBtn.Bounds.X+unWrapBtn.Bounds.W > wideWrapped.Bounds.X+wideWrapped.Bounds.W+0.5 || unWrapBtn.Bounds.X < wideWrapped.Bounds.X {
		t.Fatalf("换行态「横向滚动」按钮越出表框：btn=%+v table=%+v", unWrapBtn.Bounds, wideWrapped.Bounds)
	}

	// 核验换行态下宽表表头 4 列与首行正文 4 列左右边界严格对齐。
	var wideHeadCells, wideBodyCells []ui.AccessInfo
	for _, a := range h.tester.AccessAll() {
		if a.Bounds.Y < wideWrapped.Bounds.Y-1 || a.Bounds.Y > wideWrapped.Bounds.Y+wideWrapped.Bounds.H+1 {
			continue
		}
		if a.Role == ui.RoleColumnHeader {
			wideHeadCells = append(wideHeadCells, a)
		} else if a.Role == ui.RoleCell && len(wideBodyCells) < 4 {
			wideBodyCells = append(wideBodyCells, a)
		}
	}
	if len(wideHeadCells) != 4 || len(wideBodyCells) != 4 {
		t.Fatalf("换行态宽表应有 4 个表头单元格和至少 4 个正文单元格：head=%d body=%d", len(wideHeadCells), len(wideBodyCells))
	}
	for i := range 4 {
		dx := wideHeadCells[i].Bounds.X - wideBodyCells[i].Bounds.X
		dw := wideHeadCells[i].Bounds.W - wideBodyCells[i].Bounds.W
		if dx < -1 || dx > 1 || dw < -1 || dw > 1 {
			t.Fatalf("换行态第 %d 列表头与正文未对齐：head=%+v body=%+v", i, wideHeadCells[i].Bounds, wideBodyCells[i].Bounds)
		}
	}
	if outDir := os.Getenv("PLUME_TABLE_SNAPSHOT_DIR"); outDir != "" {
		saveTesterPNG(t, outDir, "md-table-wide-wrapped.png", h.tester)
	}

	// 4. 切回横向滚动后高度与溢出宽度恢复。
	if err := h.tester.Click("横向滚动"); err != nil {
		t.Fatalf("点击「横向滚动」切回失败：%v", err)
	}
	h.settle()
	tables = findTables()
	if len(tables) != 2 || wideContentWidth() <= narrowTbl.Bounds.W+20 {
		t.Fatalf("切回横向滚动后宽表应恢复溢出宽度：wideW=%.1f narrowW=%.1f tables=%+v", wideContentWidth(), narrowTbl.Bounds.W, tables)
	}
}

func TestChatTranscriptWrapsWithinNarrowColumnWithWideContent(t *testing.T) {
	screenshotMD := strings.Join([]string{
		"### 旁路：配置与状态",
		"",
		"| 数据 | 位置 | 更新方式 |",
		"| --- | --- | --- |",
		"| 会话 | `sessions/sessions.db` | 每次追加/节流更新，同步写 |",
		"| 偏好 | `preferences.json` | 内存拍快照 → `preferenceWrites` channel |",
		"| 模型凭据 | `magpie/credentials.json` | Magpie 写，`watchGateway` 每秒轮询热更新 |",
		"| 项目权限 | `<cwd>/.plume/config.json` | 每次发送前实时重读，只收紧不放宽 |",
		"",
		"### 四、几个值得注意的架构取舍",
		"",
		"- **单进程但没有共享可变状态**：Agent 在 goroutine 里跑，界面状态被严格约束在主线程，这样 `-race` 干净，代价是回调转发比较啰嗦。",
		"- **UI 是纯函数式重建**：`a.view(c *ui.Context)` 每帧根据 `app` 状态重画；需要跨帧保持的状态（如滚动、拖拽）显式存在 `AnimateTo`/`ScrollState` 里，而不是散在组件内部。",
		"",
		"需要我继续深入哪一块？比如工具执行与权限决策的完整矩阵、SQLite 的表结构与分叉/截断逻辑、或者多窗口同步方式。",
	}, "\n")
	tailPara := "需要我继续深入哪一块？比如工具执行与权限决策的完整矩阵、SQLite 的表结构与分叉/截断逻辑、或者多窗口同步方式。"

	assertTextWithinColumn := func(t *testing.T, h *harness, target string) ui.Rect {
		t.Helper()
		listRect := h.app.CurrentView().SelQuote.ListRect
		padLeft, padRight := kit.ChatColumnInsets(listRect.W, h.app.ChatMaxWidth())
		colRight := listRect.X + listRect.W - padRight
		colW := min(h.app.ChatMaxWidth(), listRect.W-padLeft-padRight)
		rect, ok := h.tester.Find(target)
		if !ok {
			t.Fatalf("找不到正文 %q", target)
		}
		if rect.X+rect.W > colRight+1.5 {
			t.Fatalf("正文向右溢出对话列：text=%+v colRight=%.1f listRect=%+v", rect, colRight, listRect)
		}
		if rect.W > colW+1.5 {
			t.Fatalf("正文宽度超出对话列可用宽：textW=%.1f colW=%.1f listRect=%+v", rect.W, colW, listRect)
		}
		return rect
	}

	findTable := func(t *testing.T, h *harness) ui.AccessInfo {
		t.Helper()
		for _, a := range h.tester.AccessAll() {
			if a.Role == ui.RoleTable {
				return a
			}
		}
		t.Fatalf("找不到 Markdown 表格节点")
		return ui.AccessInfo{}
	}

	// 1. 窄窗首次打开含中宽表格（availColW < naturalW <= maxW）的回复：
	// 正文严格在栏宽内折行，表格正常进入横向滚动并在悬停时显示「自动换行」按钮。
	t.Run("narrow_initial_medium_table", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		h.tester.Resize(840, 760)
		h.tester.Frame()
		now := time.Now().UnixMilli()
		s := seedTestSession(t, h, "窄窗中宽表格", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "介绍一下架构"}}, Timestamp: now - 5_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: screenshotMD}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载窄窗表格会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.settle()

		paraRect := assertTextWithinColumn(t, h, tailPara)
		tbl := findTable(t, h)
		h.tester.MoveTo(ui.Point{X: tbl.Bounds.X + 40, Y: tbl.Bounds.Y + 16})
		h.tester.Frame()
		wrapBtn, ok := h.tester.Find("自动换行")
		if !ok {
			t.Fatalf("窄窗下溢出的中宽表格悬停时应显示「自动换行」按钮，tbl=%+v para=%+v", tbl.Bounds, paraRect)
		}
		if wrapBtn.X+wrapBtn.W > paraRect.X+paraRect.W+1 {
			t.Fatalf("「自动换行」按钮超出可见表框右缘：btn=%+v paraRight=%.1f", wrapBtn, paraRect.X+paraRect.W)
		}
		if outDir := os.Getenv("PLUME_TABLE_SNAPSHOT_DIR"); outDir != "" {
			saveTesterPNG(t, outDir, "narrow-chat-table-fixed.png", h.tester)
		}
	})

	// 2. 宽窗（不溢出）拖窄到 840（溢出）：正文和表格同步收窄，不卡死在非横滚态。
	t.Run("wide_to_narrow_medium_table", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		now := time.Now().UnixMilli()
		s := seedTestSession(t, h, "宽窗拖窄表格", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "介绍一下架构"}}, Timestamp: now - 5_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: screenshotMD}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载宽窗表格会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.settle()

		h.tester.Resize(840, 760)
		h.settle()

		paraRect := assertTextWithinColumn(t, h, tailPara)
		tbl := findTable(t, h)
		h.tester.MoveTo(ui.Point{X: tbl.Bounds.X + 40, Y: tbl.Bounds.Y + 16})
		h.tester.Frame()
		wrapBtn, ok := h.tester.Find("自动换行")
		if !ok {
			t.Fatalf("从宽窗拖窄后表格应切入横向滚动并悬停显示「自动换行」按钮，tbl=%+v", tbl.Bounds)
		}
		if wrapBtn.X+wrapBtn.W > paraRect.X+paraRect.W+1 {
			t.Fatalf("拖窄后「自动换行」按钮超出可见表框右缘：btn=%+v paraRight=%.1f", wrapBtn, paraRect.X+paraRect.W)
		}
	})

	// 3. 无表格、同消息含超长无断行标识符：后续普通段落不被撑宽到 maxW。
	t.Run("narrow_long_unbreakable_token", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		h.tester.Resize(840, 760)
		h.tester.Frame()
		now := time.Now().UnixMilli()
		longTokenMD := "超长标识符：`super_long_unbreakable_identifier_without_any_slash_or_space_1234567890_abcdefghijklmnopqrstuvwxyz_ABCDEFGHIJKLMNOPQRSTUVWXYZ`\n\n" + tailPara
		s := seedTestSession(t, h, "窄窗超长无断行词", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "发个长 token"}}, Timestamp: now - 5_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: longTokenMD}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载长词会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.settle()

		assertTextWithinColumn(t, h, tailPara)
	})

	// 4. 宽屏模式关闭（1120 -> 864）时 buildUnifiedFrame 自动补帧，位于两档之间的表格直接切入横向滚动。
	t.Run("widechat_toggle_refreshes_table_overflow", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		h.app.Prefs.WideChat = true
		h.tester.Resize(1450, 760)
		h.tester.Frame()
		now := time.Now().UnixMilli()
		wideBetweenMD := strings.Join([]string{
			"| 列一 | 列二 | 列三 | 列四 |",
			"| --- | --- | --- | --- |",
			"| 项目架构核心模块 | `internal/agent/agent.go` | 这里是一段长度约九百像素左右的表格单元格说明文字用于触发宽窄切换 | 额外状态字段说明 |",
		}, "\n")
		s := seedTestSession(t, h, "宽屏切回标准档", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "展示表格"}}, Timestamp: now - 5_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: wideBetweenMD}}, StopReason: llm.StopDone, Timestamp: now - 2_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载宽屏表格会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.settle()

		h.app.Prefs.WideChat = false
		h.notifyAll()
		h.settle()

		tbl := findTable(t, h)
		firstCol, ok1 := h.tester.Find("列一")
		lastCol, ok2 := h.tester.Find("列四")
		if !ok1 || !ok2 {
			t.Fatalf("未找到表格首末列表头：ok1=%v ok2=%v", ok1, ok2)
		}
		if contentW := (lastCol.X + lastCol.W) - firstCol.X; contentW <= kit.ContentMaxWidth {
			t.Fatalf("关闭宽屏后介于 864~1120 的表格应切入横向滚动保留自然宽，实际 contentW=%.1f (visibleW=%.1f)", contentW, tbl.Bounds.W)
		}
		h.tester.MoveTo(ui.Point{X: tbl.Bounds.X + 40, Y: tbl.Bounds.Y + 16})
		h.tester.Frame()
		if _, ok := h.tester.Find("自动换行"); !ok {
			t.Fatalf("关闭宽屏后溢出的表格悬停时应弹出「自动换行」按钮，tbl=%+v", tbl.Bounds)
		}
	})
}

func TestNestedScrollLockStateMachine(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	at := func(ms int) time.Time {
		return t0.Add(time.Duration(ms) * time.Millisecond)
	}
	ev := func(dy float32, precise, momentum bool) ui.ScrollEvent {
		return ui.ScrollEvent{
			DY:       dy,
			Precise:  precise,
			Momentum: momentum,
		}
	}

	// 1. 触控板一路滑到底：同波余量和惯性尾巴都拦截；惯性之后重新落指（Momentum=false）立即放行外层。
	var lock kit.NestedScrollLock
	if lock.HandleScroll(ev(60, true, false), at(0), 150, 200) {
		t.Fatal("内层尚未到底时不应拦截")
	}
	if !lock.HandleScroll(ev(40, true, false), at(16), 200, 200) {
		t.Fatal("同一波主动滑到底后的紧邻帧应锁在内层")
	}
	if !lock.HandleScroll(ev(25, true, true), at(32), 200, 200) {
		t.Fatal("滑到底后的惯性尾巴应锁在内层")
	}
	if !lock.HandleScroll(ev(12, true, true), at(48), 200, 200) {
		t.Fatal("后续惯性帧仍应锁在内层")
	}
	if lock.HandleScroll(ev(30, true, false), at(64), 200, 200) {
		t.Fatal("惯性阶段后再次主动滑动（Momentum=false）应立即放行给外层")
	}

	// 2. 无惯性慢慢推到底：停顿满阈值后再次主动滚才放行外层。
	lock = kit.NestedScrollLock{}
	if lock.HandleScroll(ev(50, true, false), at(0), 160, 200) {
		t.Fatal("内层还能滚时应放行给内层")
	}
	if !lock.HandleScroll(ev(20, true, false), at(20), 200, 200) {
		t.Fatal("刚推到底的连续帧应锁在内层")
	}
	if !lock.HandleScroll(ev(20, true, false), at(100), 200, 200) {
		t.Fatal("未达到停顿阈值时仍应锁在内层")
	}
	if lock.HandleScroll(ev(20, true, false), at(350), 200, 200) {
		t.Fatal("停顿超过阈值后再次主动滚应放行给外层")
	}

	// 3. 原本已在底/顶（未锁）直接主动滚或外层惯性路过：不拦截、不卡第一下。
	lock = kit.NestedScrollLock{}
	if lock.HandleScroll(ev(40, true, false), at(0), 200, 200) {
		t.Fatal("原本已在底部时首次主动向下滚应直接放行外层")
	}
	if lock.HandleScroll(ev(40, true, true), at(16), 200, 200) {
		t.Fatal("外层惯性路过本来就在底部的内层框时不应突然截断")
	}
	if lock.HandleScroll(ev(-40, true, false), at(32), 0, 200) {
		t.Fatal("原本已在顶部时首次主动向上滚应直接放行外层")
	}

	// 4. 撞底后立刻反方向往上滚：放行给内层并切换锁方向。
	lock = kit.NestedScrollLock{}
	_ = lock.HandleScroll(ev(60, true, false), at(0), 160, 200)
	if !lock.HandleScroll(ev(20, true, false), at(16), 200, 200) {
		t.Fatal("撞底同波向下帧应被拦截")
	}
	if lock.HandleScroll(ev(-30, true, false), at(32), 200, 200) {
		t.Fatal("反方向向上滚应立即放行给内层")
	}

	// 5. 鼠标滚轮平滑 glide 期间（150ms 内）连滚撞底：第二格提前识别已到底并拦截，停顿后放行。
	lock = kit.NestedScrollLock{}
	if lock.HandleScroll(ev(40, false, false), at(0), 180, 200) {
		t.Fatal("第一格滚轮把内层送向底部时应放行")
	}
	if !lock.HandleScroll(ev(40, false, false), at(40), 192, 200) {
		t.Fatal("第一格 glide 尚未播完但目标已到底时，紧跟的第二格不应提前穿透外层")
	}
	if lock.HandleScroll(ev(40, false, false), at(300), 200, 200) {
		t.Fatal("滚轮停顿超过阈值后再次滚动应放行外层")
	}

	// 6. 无竖向滚动条或 Shift 横向滚轮：始终不拦截。
	lock = kit.NestedScrollLock{}
	if lock.HandleScroll(ev(40, true, false), at(0), 0, 0) {
		t.Fatal("无竖向滚动空间时不应拦截")
	}
	shiftEv := ev(40, false, false)
	shiftEv.Mods = ui.Shift
	if lock.HandleScroll(shiftEv, at(0), 200, 200) {
		t.Fatal("Shift 横向滚轮不应纳入竖向边界锁")
	}

	// 7. editor 冒泡路径：子编辑器刚把位置推到底后，紧邻的冒泡帧与惯性帧应被拦截，再次主动滚放行。
	lock = kit.NestedScrollLock{}
	lock.ObservePosition(t0, 0)
	lock.ObservePosition(t0.Add(16*time.Millisecond), 180)
	if !lock.HandleBubbledScroll(ev(30, true, false), at(32), 200) {
		t.Fatal("editor 刚滚到底的紧邻冒泡帧应被拦截")
	}
	if !lock.HandleBubbledScroll(ev(20, true, true), at(48), 200) {
		t.Fatal("editor 撞底后的惯性冒泡帧应被拦截")
	}
	if lock.HandleBubbledScroll(ev(30, true, false), at(64), 200) {
		t.Fatal("editor 惯性后再次主动滚应放行给外层")
	}
}

func TestToolNestedScrollWaitsForSecondActiveScroll(t *testing.T) {
	var outLines []string
	for i := 1; i <= 40; i++ {
		outLines = append(outLines, fmt.Sprintf("nested-scroll-output-line-%02d: verifying boundary lock", i))
	}
	longOut := strings.Join(outLines, "\n")

	var edLines []string
	for i := 1; i <= 40; i++ {
		edLines = append(edLines, fmt.Sprintf("func nestedLine%02d() { println(%d) }", i, i))
	}
	edState := &editor.State{
		Buffer:          editor.NewBuffer(strings.Join(edLines, "\n")),
		ReadOnly:        true,
		SoftWrap:        true,
		LineNumbers:     editor.LineNumbersOn,
		NoFolding:       true,
		NoActiveLine:    true,
		NoScrollPastEnd: true,
		FitContent:      false,
		Font:            editor.Font{Family: "monospace", Size: 12},
		LineHeight:      1.5,
	}

	outerScroll := ui.NewScrollState()
	innerScroll := ui.NewScrollState()
	showEditor := ui.NewSignal(false)

	pal := theme.Compute(false, style.Hex("#339cff"), 0)
	pal.Reduced = true
	tester := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.ScrollView().Key("outer-scroll").Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(outerScroll).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(20), style.Gap(12)).Children(func() {
					for i := 0; i < 6; i++ {
						ui.Text("外层上方占位段落，用于提供充足的上下滚动空间。").Style(style.FontSize(14), style.LineHeight(1.6))
					}
					ui.Dynamic(func() {
						if !showEditor.Get() {
							anim.NativeScroll("inner-nested-scroll", innerScroll, anim.NativeScrollOptions{
								MaxHeight:   200,
								GuardNested: true,
								TopInset:    2,
								BottomInset: 2,
							}, func() {
								ui.Box().Style(style.Width(style.Fill), style.Padding(6)).Children(func() {
									ui.Text(longOut).Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.5))
								})
							})
						} else {
							box := ui.Box().Key("inner-ed-box").Style(style.Width(style.Fill), style.Height(200), style.Overflow(style.Clip))
							kit.GuardNestedEditorScroll(box, edState.ScrollY)
							box.Children(func() {
								editor.View(edState).Style(style.Width(style.Fill), style.Height(style.Fill))
							})
						}
					})
					for i := 0; i < 24; i++ {
						ui.Text("外层下方占位段落，用于确保外层列表有充足的向下滚动余量。").Style(style.FontSize(14), style.LineHeight(1.6))
					}
				})
			})
		})
	}, 760, 640)
	tester.Frame()

	if outerScroll.MaxY() < 200 {
		t.Fatalf("外层滚动余量不足：maxY=%.1f", outerScroll.MaxY())
	}

	// 1. 内层 anim.NativeScroll（GuardNested: true）：同一波连续 Scroll 滑到底并继续推，外层不能跟着滚。
	outRect, ok := tester.Find(longOut)
	if !ok {
		t.Fatalf("找不到内层滚动文本区域，画面上是 %q", tester.Texts())
	}
	sx, sy := outRect.X+80, outRect.Y+60
	outerBefore := outerScroll.Y()
	for range 20 {
		tester.Scroll(ui.Point{X: sx, Y: sy}, 0, 120)
		tester.Advance(16 * time.Millisecond)
	}
	if innerScroll.Y() <= 100 {
		t.Fatalf("内层应先滚动到底部，实际 innerScroll.Y=%.1f", innerScroll.Y())
	}
	if math.Abs(float64(outerScroll.Y()-outerBefore)) > 0.5 {
		t.Fatalf("内层同波连续滚到底时不应穿透滚动外层：before=%.1f after=%.1f", outerBefore, outerScroll.Y())
	}

	// 停顿后再次主动往下滚：此时外层应正常向下滚动。
	tester.Advance(300 * time.Millisecond)
	tester.Scroll(ui.Point{X: sx, Y: sy}, 0, 120)
	tester.Frame()
	if outerScroll.Y() <= outerBefore+20 {
		t.Fatalf("停顿后再次主动滚应开始滚动外层：before=%.1f after=%.1f", outerBefore, outerScroll.Y())
	}

	// 2. 鼠标滚轮（Wheel，带 glide）：复位后再连滚到底同样不得穿透外层，停顿后再次滚轮才滚外层。
	tester.Advance(300 * time.Millisecond)
	outerScroll.ScrollTo(0, 0)
	innerScroll.ScrollTo(0, 0)
	tester.Frame()
	outRect, ok = tester.Find(longOut)
	if !ok {
		t.Fatalf("复位后找不到内层滚动区域")
	}
	sx, sy = outRect.X+80, outRect.Y+60
	outerBefore = outerScroll.Y()
	for range 12 {
		tester.Wheel(ui.Point{X: sx, Y: sy}, 0, 120, false, 0)
		tester.Advance(30 * time.Millisecond)
	}
	tester.Advance(250 * time.Millisecond)
	if math.Abs(float64(outerScroll.Y()-outerBefore)) > 0.5 {
		t.Fatalf("鼠标滚轮连滚到底（含 glide）不应提前穿透外层：before=%.1f after=%.1f", outerBefore, outerScroll.Y())
	}
	tester.Wheel(ui.Point{X: sx, Y: sy}, 0, 120, false, 0)
	tester.Advance(250 * time.Millisecond)
	if outerScroll.Y() <= outerBefore+20 {
		t.Fatalf("鼠标滚轮停顿后再次滚动应滚动外层：before=%.1f after=%.1f", outerBefore, outerScroll.Y())
	}

	// 3. GuardNestedEditorScroll（editor.View）：同波连续滚到底不穿透外层，停顿后再次主动滚才滚外层。
	tester.Advance(300 * time.Millisecond)
	outerScroll.ScrollTo(0, 0)
	showEditor.Set(true)
	tester.Frame()
	rx, ry := float32(200), float32(260)
	outerBefore = outerScroll.Y()
	for range 20 {
		tester.Scroll(ui.Point{X: rx, Y: ry}, 0, 120)
		tester.Advance(16 * time.Millisecond)
	}
	if got := edState.ScrollY(); got <= 100 {
		t.Fatalf("editor.View 内层应先滚到底部，实际 ScrollY=%.1f", got)
	}
	if math.Abs(float64(outerScroll.Y()-outerBefore)) > 0.5 {
		t.Fatalf("editor.View 同波连续滚到底时不应穿透外层：before=%.1f after=%.1f", outerBefore, outerScroll.Y())
	}
	tester.Advance(300 * time.Millisecond)
	tester.Scroll(ui.Point{X: rx, Y: ry}, 0, 120)
	tester.Frame()
	if outerScroll.Y() <= outerBefore+20 {
		t.Fatalf("editor.View 停顿后再次主动滚应滚动外层：before=%.1f after=%.1f", outerBefore, outerScroll.Y())
	}
}

func TestReplyRevealAndTailHandoffNoVerticalJump(t *testing.T) {
	seedOverflowSession := func(title string) (*harness, *state.SessionView, *state.ChatMessage, *state.ChatMessage) {
		t.Helper()
		h := newHarness(t)
		h.app.setGateway(testGateway)
		base := time.Now().UnixMilli()
		var msgs []llm.Message
		for k := 0; k < 10; k++ {
			ts := base - int64((15-k)*60_000)
			msgs = append(msgs,
				llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("问题 %d：请问这是什么？", k)}}, Timestamp: ts},
				llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("回答 %d：用来撑满视口的历史消息。\n\n- 要点一\n- 要点二", k)}}, StopReason: llm.StopDone, Timestamp: ts + 2000},
			)
		}
		s := seedTestSession(t, h, title, msgs)
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == len(msgs)
		})
		v := h.app.CurrentView()
		h.replaceTester(func() *ui.Tester {
			return ui.NewTesterWith(func() {
				h.ctx = ui.Current()
				h.app.view()
			}, 1000, 560, ui.TesterOptions{Dark: true})
		})
		v.ListEl.ScrollToEnd()
		h.settle()
		h.tester.Advance(500 * time.Millisecond)

		now := h.now()
		userMsg := h.app.turns.NewMessage(true, "收到", now)
		userMsg.Done = true
		reply := h.app.turns.NewMessage(false, "", now)
		reply.Done = false
		reply.StartedAt = now
		v.Messages = append(v.Messages, userMsg, reply)
		v.Cancel = func() {}
		reply.EnsureStream().Sync(reply.Text, reply.Thinking, reply.Done, true)
		h.notifyAll()
		h.tester.Frame()
		v.ListEl.ScrollToEnd()
		h.tester.Frame()
		h.tester.Advance(500 * time.Millisecond)
		return h, v, userMsg, reply
	}

	// 1. 短回复：首包到达后立即结束，淡入收尾切换为真实操作栏时不得再把对话往上顶 30dp。
	t.Run("short_reply_no_jump_when_revealed", func(t *testing.T) {
		h, v, _, reply := seedOverflowSession("短回复不顶跳")
		reply.FirstWordAt = h.now()
		reply.Text = "好的！有需要随时说。"
		reply.EnsureStream().Sync(reply.Text, reply.Thinking, reply.Done, true)
		h.tester.Frame()
		h.tester.Advance(16 * time.Millisecond)

		reply.Done = true
		reply.FinishedAt = reply.StartedAt.Add(2600 * time.Millisecond)
		reply.OutputTokens = 10
		v.Cancel = nil
		reply.EnsureStream().Sync(reply.Text, reply.Thinking, reply.Done, true)
		h.notifyAll()
		h.tester.Frame()

		// 淡入期间页脚先占槽、不提前构建操作栏按钮；记录稳定后的用户气泡基准位置。
		h.tester.Advance(33 * time.Millisecond)
		if h.tester.HasText("重新生成") {
			t.Fatalf("淡入收尾期间不应提前构建最新回复操作栏，画面上是 %q", h.tester.Texts())
		}
		baseUser, ok := h.tester.Find("收到")
		if !ok {
			t.Fatalf("淡入期间找不到用户消息，画面上是 %q", h.tester.Texts())
		}

		// 推进穿过 streamPace 与 400ms 淡入及 FollowAnimation，确认页脚已切换出来且全程零上顶。
		sawActions := false
		for step := 0; step < 40; step++ {
			h.tester.Advance(33 * time.Millisecond)
			if h.tester.HasText("重新生成") {
				sawActions = true
			}
			curUser, ok := h.tester.Find("收到")
			if !ok {
				t.Fatalf("第 %d 帧找不到用户消息", step)
			}
			if math.Abs(float64(curUser.Y-baseUser.Y)) > 0.5 {
				t.Fatalf("第 %d 帧回复淡入/操作栏切换导致对话位移：baseY=%.1f curY=%.1f (delta=%.1f)",
					step, baseUser.Y, curUser.Y, curUser.Y-baseUser.Y)
			}
		}
		if !sawActions {
			t.Fatalf("淡入结束后应切换到真实操作栏，画面上是 %q", h.tester.Texts())
		}
	})

	// 2. 流式长回复：结束交接帧（itemTail 30dp → actions-slot 30dp）与淡入完成帧（actions-slot → actions）均不得上下跳动。
	t.Run("streaming_reply_zero_delta_handoff", func(t *testing.T) {
		h, v, _, reply := seedOverflowSession("流式长回复无缝交接")
		reply.FirstWordAt = h.now()
		reply.Text = "这是一段用于验证运行行与页脚零高度差交接的流式回复。"
		reply.EnsureStream().Sync(reply.Text, reply.Thinking, reply.Done, true)
		for range 12 {
			h.tester.Advance(33 * time.Millisecond)
		}
		// 等待流式出字和列表滑行完全落定后再结束本轮，单独测量交接瞬间与淡入结束时的位移。
		h.tester.Advance(600 * time.Millisecond)
		beforeFinish, ok := h.tester.Find("收到")
		if !ok {
			t.Fatalf("流式结束前找不到用户消息，画面上是 %q", h.tester.Texts())
		}

		// 再追加最后几个字并立刻结束，确保结束时仍处于淡入期（revealed=false）。
		reply.Text += "收尾。"
		reply.EnsureStream().Sync(reply.Text, reply.Thinking, reply.Done, true)
		h.tester.Frame()
		reply.Done = true
		reply.FinishedAt = reply.StartedAt.Add(2600 * time.Millisecond)
		reply.OutputTokens = 40
		v.Cancel = nil
		reply.EnsureStream().Sync(reply.Text, reply.Thinking, reply.Done, true)
		h.notifyAll()
		h.tester.Frame()

		sawActions := false
		for step := 0; step < 40; step++ {
			h.tester.Advance(33 * time.Millisecond)
			if h.tester.HasText("重新生成") {
				sawActions = true
			}
			curUser, ok := h.tester.Find("收到")
			if !ok {
				t.Fatalf("交接后第 %d 帧找不到用户消息", step)
			}
			if math.Abs(float64(curUser.Y-beforeFinish.Y)) > 0.5 {
				t.Fatalf("交接或淡入完成后第 %d 帧出现垂直跳动：beforeY=%.1f curY=%.1f (delta=%.1f)",
					step, beforeFinish.Y, curUser.Y, curUser.Y-beforeFinish.Y)
			}
		}
		if !sawActions {
			t.Fatalf("淡入结束后应切换到真实操作栏，画面上是 %q", h.tester.Texts())
		}
	})
}

func TestChatUserBubbleArriveAnimationAlignment(t *testing.T) {
	// 1. 曲线数学采样：对齐旧版 theme.css --plume-t-arrive (450ms) 与 --plume-e-overshoot (0.34, 1.3, 0.64, 1)。
	t.Run("overshoot_curve_samples", func(t *testing.T) {
		y0, s0, done0 := anim.UserBubbleArriveTransform(0)
		if done0 || math.Abs(float64(y0-6)) > 1e-4 || math.Abs(float64(s0-0.92)) > 1e-4 {
			t.Fatalf("t=0 采样异常：y=%v scale=%v done=%v", y0, s0, done0)
		}
		// 5% (22.5ms) 即应高速起步（ease≈0.1808，y≈4.915，scale≈0.9345）。
		yEarly, sEarly, doneEarly := anim.UserBubbleArriveTransform(22500 * time.Microsecond)
		if doneEarly || yEarly > 5.0 || sEarly < 0.933 {
			t.Fatalf("起步斜率偏缓：t=22.5ms y=%.3f scale=%.5f", yEarly, sEarly)
		}
		// 65% (292.5ms) 应超过目标产生微弹（ease≈1.0294，y≈-0.176，scale≈1.00235）。
		yPeak, sPeak, donePeak := anim.UserBubbleArriveTransform(292500 * time.Microsecond)
		if donePeak || yPeak >= -0.15 || sPeak <= 1.002 {
			t.Fatalf("过冲峰值缺失：t=292.5ms y=%.4f scale=%.5f", yPeak, sPeak)
		}
		yEnd, sEnd, doneEnd := anim.UserBubbleArriveTransform(anim.PlumeDurationArrive)
		if !doneEnd || yEnd != 0 || sEnd != 1 {
			t.Fatalf("终点未落定：y=%v scale=%v done=%v", yEnd, sEnd, doneEnd)
		}
	})

	// 2. 已有会话发送新消息：首帧即处 0.92x 起点，下一帧（+16ms）立刻推进无停滞，中段微弹，450ms 落定，切回不重播。
	t.Run("existing_session_zero_stall_overshoot_and_no_replay", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		now := time.Now().UnixMilli()
		s1 := seedTestSession(t, h, "气泡动画主会话", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第一句"}}, Timestamp: now - 30_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "收到第一句"}}, StopReason: llm.StopDone, Timestamp: now - 25_000},
		})
		s2 := seedTestSession(t, h, "气泡动画切换对照", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "另一会话"}}, Timestamp: now - 20_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "收到另一会话"}}, StopReason: llm.StopDone, Timestamp: now - 15_000},
		})
		h.app.sessions.OpenSession(s1.ID)
		h.applyUntil("加载 s1", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		// 先推进一帧（60Hz 单帧约 16.67ms），确保 isFreshMount 完成首次挂载帧进入实时到达态。
		h.tester.Advance(17 * time.Millisecond)
		h.tester.Frame()

		if err := h.tester.Focus("消息"); err != nil {
			t.Fatalf("聚焦输入框失败：%v", err)
		}
		h.sendByEnter("ok，我知道了")
		r0, ok := h.tester.Find("ok，我知道了")
		if !ok {
			t.Fatalf("发送首帧找不到新气泡，画面上是 %q", h.tester.Texts())
		}

		// 仅前进 1 个 60Hz 刷新周期（17ms）就应开始放大上移，不允许在起点停滞 2 帧。
		h.tester.Advance(17 * time.Millisecond)
		r16, ok := h.tester.Find("ok，我知道了")
		if !ok {
			t.Fatalf("17ms 找不到新气泡")
		}
		if r16.W <= r0.W+0.5 || r16.Y >= r0.Y-0.3 {
			t.Fatalf("第 1 帧未立即起步（疑似首帧停滞）：r0=%+v r16=%+v", r0, r16)
		}

		// 前进至过冲峰值附近（累计 292ms）。
		h.tester.Advance(275 * time.Millisecond)
		rPeak, ok := h.tester.Find("ok，我知道了")
		if !ok {
			t.Fatalf("峰值帧找不到新气泡")
		}

		// 落定（累计 > 450ms）。
		h.tester.Advance(220 * time.Millisecond)
		rEnd, ok := h.tester.Find("ok，我知道了")
		if !ok {
			t.Fatalf("落定帧找不到新气泡")
		}

		// 验证起点约为 0.92 倍、右缘近似锚定、峰值有微弹。
		scale0 := r0.W / rEnd.W
		if scale0 < 0.90 || scale0 > 0.94 {
			t.Fatalf("首帧缩放比例偏离 0.92：scale0=%.4f (r0.W=%.2f rEnd.W=%.2f)", scale0, r0.W, rEnd.W)
		}
		if r0.Y-rEnd.Y < 4.0 {
			t.Fatalf("首帧垂直下移偏小：r0.Y=%.2f rEnd.Y=%.2f", r0.Y, rEnd.Y)
		}
		if math.Abs(float64((r0.X+r0.W)-(rEnd.X+rEnd.W))) > 2.5 {
			t.Fatalf("变换原点未锚定右侧：r0Right=%.2f rEndRight=%.2f", r0.X+r0.W, rEnd.X+rEnd.W)
		}
		if rPeak.W <= rEnd.W || rPeak.Y >= rEnd.Y {
			t.Fatalf("未观察到 overshoot 微弹峰值：rPeak=%+v rEnd=%+v", rPeak, rEnd)
		}

		// 3 秒窗口内切到另一会话再切回，绝不重播入场动画。
		h.app.sessions.OpenSession(s2.ID)
		h.applyUntil("加载 s2", func() bool {
			v := h.app.CurrentView()
			return v != nil && v.Id == s2.ID && !v.Loading
		})
		h.app.sessions.OpenSession(s1.ID)
		h.tester.Frame()
		rBack, ok := h.tester.Find("ok，我知道了")
		if !ok {
			t.Fatalf("切回 s1 后找不到气泡")
		}
		if math.Abs(float64(rBack.W-rEnd.W)) > 0.5 || math.Abs(float64(rBack.Y-rEnd.Y)) > 0.5 {
			t.Fatalf("切回会话不应重播动画：rBack=%+v rEnd=%+v", rBack, rEnd)
		}
	})

	// 3. 欢迎页发出的新对话首句不播气泡动画，且 adoptDraft 拿到正式 ID 后列表不重建不重播。
	t.Run("welcome_first_turn_no_bubble_arrive_and_adopt_stable", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		h.tester.Frame()

		h.sendByEnter("新对话第一句")
		r0, ok := h.tester.Find("新对话第一句")
		if !ok {
			t.Fatalf("新对话首句未渲染，画面上是 %q", h.tester.Texts())
		}
		view := h.app.CurrentView()
		if view == nil {
			t.Fatal("新对话发出后 currentView 为空")
		}
		keyBefore := view.UiKey()

		// 等后台建库完成 adoptDraft 写入正式 id。
		h.applyUntil("新对话 adoptDraft", func() bool { return view.Id != "" })
		if keyAfter := view.UiKey(); keyAfter != keyBefore {
			t.Fatalf("adoptDraft 后 uiKey 发生变化会导致整树重建：before=%q after=%q", keyBefore, keyAfter)
		}
		rAfterAdopt, ok := h.tester.Find("新对话第一句")
		if !ok {
			t.Fatalf("adoptDraft 后找不到新对话首句")
		}

		h.tester.Advance(600 * time.Millisecond)
		rEnd, ok := h.tester.Find("新对话第一句")
		if !ok {
			t.Fatalf("落定后找不到新对话首句")
		}
		if math.Abs(float64(r0.W-rEnd.W)) > 0.5 || math.Abs(float64(r0.Y-rEnd.Y)) > 0.5 {
			t.Fatalf("欢迎页首句不应播气泡入场动画：r0=%+v rEnd=%+v", r0, rEnd)
		}
		if math.Abs(float64(rAfterAdopt.W-rEnd.W)) > 0.5 || math.Abs(float64(rAfterAdopt.Y-rEnd.Y)) > 0.5 {
			t.Fatalf("adoptDraft 后不应重播气泡动画：rAfterAdopt=%+v rEnd=%+v", rAfterAdopt, rEnd)
		}
	})

	// 4. 发送瞬间鼠标悬停在随发送消失的顶部附件缩略图上（同帧多 pass），气泡动画不得被吞掉。
	t.Run("same_frame_multipass_unhover_does_not_eat_animation", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		now := time.Now().UnixMilli()
		s := seedTestSession(t, h, "多 pass 防吞动画", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "前置问题"}}, Timestamp: now - 20_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "前置回答"}}, StopReason: llm.StopDone, Timestamp: now - 15_000},
		})
		h.app.sessions.OpenSession(s.ID)
		h.applyUntil("加载会话", func() bool {
			v := h.app.CurrentView()
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		h.app.Composer.Attachments = []state.PendingAttachment{
			{Id: "att-unhover", Name: "unhover.png", IsImage: true, MediaType: "image/png"},
		}
		h.notifyAll()
		h.tester.Advance(17 * time.Millisecond)
		h.tester.Frame()

		attRect, ok := h.tester.Find("预览图片：unhover.png")
		if !ok {
			t.Fatalf("找不到顶部图片附件缩略图，画面上是 %q", h.tester.Texts())
		}
		// 让指针停在顶部图片附件缩略图上，发送时附件条清空会触发 unhoverGone 同帧 Pass 2。
		if err := h.tester.Focus("消息"); err != nil {
			t.Fatalf("聚焦输入框失败：%v", err)
		}
		h.tester.MoveTo(ui.Point{X: attRect.X + attRect.W/2, Y: attRect.Y + attRect.H/2})
		h.tester.Frame()

		h.sendByEnter("带着图片发一句")
		r0, ok := h.tester.Find("带着图片发一句")
		if !ok {
			t.Fatalf("发送后找不到气泡")
		}
		h.tester.Advance(500 * time.Millisecond)
		rEnd, ok := h.tester.Find("带着图片发一句")
		if !ok {
			t.Fatalf("落定后找不到气泡")
		}
		if r0.W/rEnd.W > 0.95 {
			t.Fatalf("同帧多 pass 吞掉了气泡入场动画：r0=%+v rEnd=%+v", r0, rEnd)
		}
	})

	// 5. 三态 ReduceMotion：系统开启减少动态效果时，应用设为 "off" 仍应正常播气泡微弹；设为 "on"/"system" 则瞬切。
	t.Run("reduce_motion_three_state_override", func(t *testing.T) {
		runMode := func(sysReduce bool, appMode string, wantAnimate bool) {
			h := newHarness(t)
			h.app.setGateway(testGateway)
			h.app.Prefs.ReduceMotion = appMode
			h.tester.SetPreferences(ui.Preferences{ReduceMotion: sysReduce, TextScale: 1})
			now := time.Now().UnixMilli()
			s := seedTestSession(t, h, "减少动效三态", []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "旧问"}}, Timestamp: now - 20_000},
				{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "旧答"}}, StopReason: llm.StopDone, Timestamp: now - 15_000},
			})
			h.app.sessions.OpenSession(s.ID)
			h.applyUntil("加载会话", func() bool {
				v := h.app.CurrentView()
				return v != nil && !v.Loading && len(v.Messages) == 2
			})
			h.tester.Advance(17 * time.Millisecond)
			h.tester.Frame()

			if err := h.tester.Focus("消息"); err != nil {
				t.Fatalf("聚焦输入框失败：%v", err)
			}
			h.sendByEnter("检验减少动效行为")
			r0, ok := h.tester.Find("检验减少动效行为")
			if !ok {
				t.Fatalf("sys=%v mode=%s 首帧找不到气泡", sysReduce, appMode)
			}
			h.tester.Advance(500 * time.Millisecond)
			rEnd, ok := h.tester.Find("检验减少动效行为")
			if !ok {
				t.Fatalf("sys=%v mode=%s 终帧找不到气泡", sysReduce, appMode)
			}
			animated := r0.W/rEnd.W < 0.95
			if animated != wantAnimate {
				t.Fatalf("sys=%v mode=%s animated=%v, want=%v (r0=%+v rEnd=%+v)", sysReduce, appMode, animated, wantAnimate, r0, rEnd)
			}
		}

		runMode(true, "system", false)
		runMode(true, "off", true)
		runMode(false, "on", false)
	})

	// 6. 独立会话窗口：新开窗时已有刚发消息不重播，窗口内接着发出的新气泡照常播放微弹入场。
	t.Run("popout_session_window_bubble_arrive", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		now := time.Now().UnixMilli()
		s := seedTestSession(t, h, "独立窗口气泡动画", []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "历史问题"}}, Timestamp: now - 20_000},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "历史回答"}}, StopReason: llm.StopDone, Timestamp: now - 15_000},
		})
		h.app.sessions.ShowSession(s.ID)
		h.applyUntil("加载会话", func() bool {
			v := h.app.Views[s.ID]
			return v != nil && !v.Loading && len(v.Messages) == 2
		})
		// 模拟刚在主窗口发完 100ms 后打开独立窗口：独立窗口首帧不应对已有消息重播。
		h.app.Views[s.ID].Messages[0].SentAt = time.Now()
		sw := &state.SessionPopoutWindow{SessionID: s.ID}
		pop := ui.NewTester(func() { deskwin.BuildSessionWindowView(&h.app.App, &h.app.desktop.windows, sw) }, 780, 640)

		old0, ok := pop.Find("历史问题")
		if !ok {
			t.Fatalf("独立窗口找不到历史问题")
		}
		pop.Advance(500 * time.Millisecond)
		oldEnd, ok := pop.Find("历史问题")
		if !ok {
			t.Fatalf("独立窗口落定后找不到历史问题")
		}
		if math.Abs(float64(old0.W-oldEnd.W)) > 0.5 {
			t.Fatalf("独立窗口首次打开不应重播已有消息动画：old0=%+v oldEnd=%+v", old0, oldEnd)
		}

		// 在已打开的独立窗口里发送一条新消息，应按同样曲线入场。
		deskwin.SendToSession(&h.app.App, &h.app.desktop.windows, s.ID, "独立窗口新发消息")
		pop.Frame()
		new0, ok := pop.Find("独立窗口新发消息")
		if !ok {
			t.Fatalf("独立窗口找不到新发消息")
		}
		pop.Advance(500 * time.Millisecond)
		newEnd, ok := pop.Find("独立窗口新发消息")
		if !ok {
			t.Fatalf("独立窗口落定后找不到新发消息")
		}
		if scale0 := new0.W / newEnd.W; scale0 < 0.90 || scale0 > 0.94 {
			t.Fatalf("独立窗口新发消息未按 0.92 起步：scale0=%.4f (new0=%+v newEnd=%+v)", scale0, new0, newEnd)
		}
	})
}
