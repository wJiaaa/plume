package shell

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func TestUserBubbleTokensSkillChipInlineEditAndMarkdownCoexistence(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	h.app.Prefs.SetAutoTitle(prefs.BoolPtr(false))
	h.app.Prefs.SetReduceMotion("on")
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model {
		return staticEchoModel{reply: "处理完成。"}
	}

	wsDir := t.TempDir()
	skillDir := filepath.Join(wsDir, ".plume", "skills", "demo-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("---\nname: demo-skill\ndescription: 演示技能\n---\n# Demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsFile := filepath.Join(wsDir, "notes.txt")
	if err := os.WriteFile(wsFile, []byte("hello workspace"), 0o600); err != nil {
		t.Fatal(err)
	}
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, wsDir)
	h.app.Composer.Ac.Skills = []pane.LocalSkill{{
		Name:        "demo-skill",
		Description: "演示技能",
		Path:        skillPath,
		SourceKind:  "project",
	}}
	h.app.Composer.Ac.ExtCacheKey = wsDir + "\x00" + h.app.DataDir
	h.app.Composer.Ac.ExtCacheAt = time.Now()

	refTitle := "前序架构评审"
	refSess := seedTestSession(t, h, refTitle, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "看下接口分层"}}, Timestamp: time.Now().UnixMilli() - 4000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "结论已确认"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 3000},
	})

	// 1. 输入框通过 $ 自动补全选中技能应直接落位为原子技能芯片。
	h.app.sessions.OpenSession("")
	h.settle()
	if err := h.tester.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("$demo")
	h.tester.Frame()
	if err := h.tester.Click("$demo-skill"); err != nil {
		t.Fatalf("点击 $ 技能补全项失败：%v（画面=%q）", err, h.tester.Texts())
	}
	h.settle()
	if !strings.Contains(h.app.Composer.Input, "$demo-skill") {
		t.Fatalf("选中技能后草稿应包含 $demo-skill，got=%q", h.app.Composer.Input)
	}
	if ids := h.app.Composer.ComposerField.PresentChipIDs(); !slices.Contains(ids, pane.SkillChipID("demo-skill")) {
		t.Fatalf("输入框应落位技能原子芯片，ids=%v", ids)
	}

	// 2. 发送同时包含引用块、加粗、双 $skill、@工作区文件、@session:、@插件提及与行首 /review 的消息。
	rawSend := "/review 联合 $demo-skill，$demo-skill 检查 @notes.txt 与 @session:" + refSess.ID + " @reviewer **重点**\n\n> 被引用的一段话"
	h.app.Composer.Input = rawSend
	h.app.turns.SendFromComposer(rawSend)
	h.applyUntil("等待复合词元消息首轮完成", func() bool {
		v := h.app.CurrentView()
		return v != nil && v.Id != "" && v.Cancel == nil && len(v.Messages) >= 2 && v.Messages[1].Done
	})
	h.settle()

	v := h.app.CurrentView()
	userMsg := v.Messages[0]
	if !strings.Contains(userMsg.Text, "<referenced_skills>") || !strings.Contains(userMsg.Text, "<referenced_sessions>") {
		t.Fatalf("原始载荷应同时注入 referenced_skills 与 referenced_sessions，got=%q", userMsg.Text)
	}
	if strings.Contains(userMsg.DisplayText, "<referenced_skills>") || strings.Contains(userMsg.DisplayText, "<referenced_sessions>") {
		t.Fatalf("DisplayText 不应泄露系统注入块，got=%q", userMsg.DisplayText)
	}

	// 气泡内：$demo-skill、notes.txt 与历史会话均渲染为可交互芯片（RoleButton），且 Markdown 加粗与引用块未退化。
	if _, ok := h.tester.AccessByRole(ui.RoleButton, "$demo-skill"); !ok {
		t.Fatalf("用户气泡应把 $demo-skill 渲染为交互芯片而非纯文本，画面=%q", h.tester.Texts())
	}
	if _, ok := h.tester.AccessByRole(ui.RoleButton, "notes.txt"); !ok {
		t.Fatalf("用户气泡应把 @notes.txt 渲染为工作区文件芯片，画面=%q", h.tester.Texts())
	}
	if _, ok := h.tester.AccessByRole(ui.RoleButton, refTitle); !ok {
		t.Fatalf("用户气泡应把 @session: 渲染为会话标题芯片，画面=%q", h.tester.Texts())
	}
	joined := strings.Join(h.tester.Texts(), "\n")
	if strings.Contains(joined, "**重点**") || !strings.Contains(joined, "重点") || !strings.Contains(joined, "被引用的一段话") {
		t.Fatalf("带芯片的用户气泡应保留 Markdown 加粗与引用块排版，画面=%q", h.tester.Texts())
	}
	if strings.Contains(joined, "@session:"+refSess.ID) {
		t.Fatalf("用户气泡不得露出原始会话 UUID，画面=%q", h.tester.Texts())
	}

	// 3. 排队预览与撤回确认摘要均应解码 @session: 为可读标题且不泄出注入块。
	sessionops.OpenRevertConfirmFor(&h.app.App, v.Id, userMsg)
	if h.app.MainWindow().Confirms.PeekRevert() == nil ||
		strings.Contains(h.app.MainWindow().Confirms.PeekRevert().Preview, refSess.ID) ||
		!strings.Contains(h.app.MainWindow().Confirms.PeekRevert().Preview, refTitle) {
		t.Fatalf("撤回确认预览应解码 @session: 标题，got=%+v", h.app.MainWindow().Confirms.PeekRevert())
	}
	h.app.MainWindow().Confirms.SetRevert(nil)

	// 4. 点开气泡原地编辑应挂载富文本芯片（不露出裸 UUID），编辑并提交后应重新展开 $demo-skill。
	sessionops.BeginInlineEditFor(&h.app.App, v.Id, userMsg)
	h.settle()
	editJoined := strings.Join(h.tester.Texts(), "\n")
	if strings.Contains(editJoined, "@session:"+refSess.ID) {
		t.Fatalf("原地编辑框应将 @session: 渲染为芯片而非露出裸 UUID，画面=%q", h.tester.Texts())
	}
	userMsg.InlineEditDraft = "重发检查 $demo-skill"
	h.app.chat.transcript.SubmitInlineEdit(h.app.ActivePane(), userMsg)
	h.applyUntil("等待原地编辑重发完成", func() bool {
		cur := h.app.CurrentView()
		return cur != nil && cur.Cancel == nil && len(cur.Messages) >= 2 && cur.Messages[1].Done && strings.Contains(cur.Messages[0].DisplayText, "重发检查")
	})
	if !strings.Contains(h.app.CurrentView().Messages[0].Text, "<referenced_skills>") {
		t.Fatalf("原地编辑提交含 $demo-skill 应重新展开并注入 referenced_skills，got=%q", h.app.CurrentView().Messages[0].Text)
	}

	// 5. 剪贴板图文混排 HTML 导出应将 @session:<id> 解析为可读会话标题。
	imgPath := filepath.Join(wsDir, "sample.png")
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 0x33, G: 0x9c, B: 0xff, A: 0xff})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	clipData, ok := h.app.chat.composer.BuildMessageClipboardData(
		"【图片 1】对照 @session:"+refSess.ID,
		[]llm.Content{{Type: "image", Name: "sample.png", Label: "图片 1", Path: imgPath, SourcePath: imgPath}},
		nil,
		rawSend,
		locales.In("zh-Hans"),
	)
	if !ok {
		t.Fatal("构造图文剪贴板数据失败")
	}
	htmlBytes, err := clipData.Items()[0].Read(transfer.HTML)
	if err != nil {
		t.Fatalf("读取剪贴板 HTML 失败：%v", err)
	}
	if strings.Contains(string(htmlBytes), refSess.ID) || !strings.Contains(string(htmlBytes), "@"+refTitle) {
		t.Fatalf("剪贴板 HTML 应把 @session:<id> 转为可读标题，got=%q", string(htmlBytes))
	}

	// 6. 拍档群聊气泡 Markdown（bubble=true）应识别 @成员 与行首 /命令而不崩溃。
	groupTester := ui.NewTester(func() {
		chattranscript.BuildSessionMarkdown(&h.app.App, &h.app.chat.transcript, "bots-bubble-test", v.Id, wsDir, "/review 请 @拍档A 和 @所有人 看下", nil, nil, nil, true)
	}, 480, 120)
	groupTester.Frame()
	if !groupTester.HasText("@拍档A") || !groupTester.HasText("@所有人") {
		t.Fatalf("群聊用户气泡应正常渲染 @成员 与 @所有人，画面=%q", groupTester.Texts())
	}

	// 7. 子窗格（侧边聊天 ModeChild）提交含 $demo-skill 的消息同样执行展开并注入 <referenced_skills>。
	var capturedChildText string
	childPane := pane.NewChatPane("sidechat-test", pane.ModeChild)
	childPane.SessionID = v.Id
	childPane.Composer.Input = "$demo-skill 侧聊检查"
	childPane.Composer.Ac.Skills = h.app.Composer.Ac.Skills
	childPane.Composer.Ac.ExtCacheKey = h.app.Composer.Ac.ExtCacheKey
	childPane.Composer.Ac.ExtCacheAt = h.app.Composer.Ac.ExtCacheAt
	childHost := h.app.chat.composer
	childHost.SendMessageToViewWithDelivery = func(_ *state.SessionView, _ bool, rawText string, _ []pane.PendingAttachment, _ []pane.DraftQuote, _ commands.Delivery, _ bool) bool {
		capturedChildText = rawText
		return true
	}
	childTester := ui.NewTester(func() {
		chatcomposer.BuildComposerFor(&h.app.App, &childHost, childPane)
	}, 520, 140)
	childTester.Frame()
	if err := childTester.Click("发送"); err != nil {
		t.Fatalf("侧聊提交失败：%v（画面=%q）", err, childTester.Texts())
	}
	childTester.Frame()
	if !strings.Contains(capturedChildText, "<referenced_skills>") {
		t.Fatalf("侧边聊天提交 $demo-skill 应展开并注入 referenced_skills，got=%q", capturedChildText)
	}
}
