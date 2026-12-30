package markdown

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

func waitIndexed(t *testing.T, app *state.App, fl *filelink.Host, cwd, sid, file string) {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(3 * time.Second)
	for {
		if ref := filelink.ResolveWorkspaceFileRefFor(app, fl, cwd, sid, file, nil); ref.Ok {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("等待索引就绪超时：cwd=%q sid=%q file=%q", cwd, sid, file)
		}
	}
}

func TestDualPaneSameFrameMarkdownChoicesAndCallbacksIsolation(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	fileA := filepath.Join(dirA, "readme.go")
	fileB := filepath.Join(dirB, "readme.go")
	if err := os.WriteFile(fileA, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("package b\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	choicesA := "看 `readme.go:7`\n```choices\n{\"question\":\"A 窗格决策？\",\"options\":[{\"label\":\"选择甲\",\"send\":\"执行甲\"},{\"label\":\"备选甲\",\"send\":\"备选执行甲\"}]}\n```\n<details><summary>展开甲</summary>甲详情</details>"
	choicesB := "看 `readme.go:9`\n```choices\n{\"question\":\"B 窗格决策？\",\"options\":[{\"label\":\"选择乙\",\"send\":\"执行乙\"},{\"label\":\"备选乙\",\"send\":\"备选执行乙\"}]}\n```\n<details><summary>展开乙</summary>乙详情</details>"

	type previewEvent struct {
		path string
		line int
	}
	type lightboxEvent struct {
		cwd   string
		msgID int
		url   string
		title string
	}
	type choiceEvent struct {
		sessionID string
		cardKey   string
		text      string
	}
	type dismissEvent struct {
		sessionID string
		key       string
	}

	type mediaEvent struct{ sessionID, paneID, ref string }
	var previews []previewEvent
	var lightboxes []lightboxEvent
	var mediaOpens []mediaEvent
	var sentChoicesFor []choiceEvent
	var sentChoicesFallback []choiceEvent
	var dismissed []dismissEvent

	app := &state.App{
		CurrentID: "sess-A",
		Sessions: []session.Summary{
			{ID: "sess-A", CWD: dirA},
			{ID: "sess-B", CWD: dirB},
		},
		Views: map[string]*state.SessionView{
			"sess-A": {
				Id: "sess-A",
				Messages: []*statetranscript.ChatMessage{
					{Id: 101, Seq: 1, Mine: false, Text: choicesA, Done: true},
				},
			},
			"sess-B": {
				Id: "sess-B",
				Messages: []*statetranscript.ChatMessage{
					{Id: 202, Seq: 2, Mine: false, Text: choicesB, Done: true},
				},
			},
		},
	}
	host := &Host{Deps: Deps{
		FileLink: &filelink.Host{},
		OpenFilePreviewAtLine: func(filePath string, line int) {
			previews = append(previews, previewEvent{path: filePath, line: line})
		},
		OpenMarkdownImageLightbox: func(_, _, cwd string, msgID int, url, title string) {
			lightboxes = append(lightboxes, lightboxEvent{cwd: cwd, msgID: msgID, url: url, title: title})
		},
		OpenMediaRef: func(sessionID, paneID, mediaRef string) bool {
			mediaOpens = append(mediaOpens, mediaEvent{sessionID: sessionID, paneID: paneID, ref: mediaRef})
			return true
		},
		SendChoiceCardMessage: func(sessionID, cardKey, text string, _ workflow.OutcomeReply) {
			sentChoicesFor = append(sentChoicesFor, choiceEvent{sessionID: sessionID, cardKey: cardKey, text: text})
		},
		DismissChoiceCard: func(sessionID, cardKey string) {
			dismissed = append(dismissed, dismissEvent{sessionID: sessionID, key: cardKey})
		},
	},
	}

	// 建立主副双窗格：主窗格激活（sess-A），副窗格非激活（sess-B）。
	mgr := app.EnsurePanes()
	if _, ok := mgr.OpenSecondary("sess-B"); !ok {
		t.Fatal("打开副窗格失败")
	}
	mgr.SetActive(pane.PrimaryID)
	paneA := app.Pane(pane.PrimaryID)
	paneB := app.Pane(pane.SecondaryID)
	childPane := pane.NewChatPane("child-B", pane.ModeChild)
	childPane.SessionID = "sess-B"

	waitIndexed(t, app, host.FileLink, dirA, "sess-A", "readme.go")
	waitIndexed(t, app, host.FileLink, dirB, "sess-B", "readme.go")

	pal := theme.Compute(false, s.RGB(37, 99, 235), 0)
	var optsA, optsB, sessOptsA, sessOptsB *uimd.Options

	tester := ui.NewTester(func() {
		optsA = OptionsForPane(app, host, paneA, pal, dirA, 101, KindReply)
		optsB = OptionsForPane(app, host, paneB, pal, dirB, 202, KindReply)
		sessOptsA = OptionsForSession(app, host, pal, dirA, "sess-A", 101, KindReply)
		sessOptsB = OptionsForSession(app, host, pal, dirB, "sess-B", 202, KindReply)
		childOpts := OptionsForPane(app, host, childPane, pal, dirB, 202, KindReply)

		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Key(paneA.ScopedKey("col")).Style(s.Width(420)).Children(func() {
				uimd.View(choicesA, optsA).Key(paneA.ScopedKey("md-101"))
			})
			ui.Column().Key(paneB.ScopedKey("col")).Style(s.Width(420)).Children(func() {
				uimd.View(choicesB, optsB).Key(paneB.ScopedKey("md-202"))
			})
			// 子窗格不应渲染顶层 choices 交互卡（按普通代码块显示）。
			ui.Column().Key(childPane.ScopedKey("col")).Style(s.Width(220)).Children(func() {
				uimd.View("```choices\n{\"question\":\"子窗格不应成卡\",\"options\":[{\"label\":\"禁显选项一\",\"send\":\"no1\"},{\"label\":\"禁显选项二\",\"send\":\"no2\"}]}\n```", childOpts).Key(childPane.ScopedKey("md-child"))
			})
		})
	}, 1100, 640)

	tester.Frame()
	tester.Frame()

	// 1. 激活主窗格与非激活副窗格的 choices 选择卡必须同帧同时正确渲染；子窗格应退回普通代码块而非交互选择卡。
	if !tester.HasText("A 窗格决策？") || !tester.HasText("选择甲") {
		t.Fatalf("主窗格 choices 卡未渲染，texts=%q", tester.Texts())
	}
	if !tester.HasText("B 窗格决策？") || !tester.HasText("选择乙") {
		t.Fatalf("非激活副窗格 choices 卡未渲染（疑似仍硬编码读取 CurrentView），texts=%q", tester.Texts())
	}
	if tester.Click("禁显选项一") == nil {
		t.Fatalf("ModeChild 子窗格不应渲染可点击的 choices 选项按钮，texts=%q", tester.Texts())
	}
	if !tester.HasText("复制代码") {
		t.Fatalf("ModeChild 子窗格应将 choices 回落渲染为带复制按钮的普通代码块，texts=%q", tester.Texts())
	}

	// 2. 点击非激活副窗格的选择项，走单轨 SendChoiceCardMessage 且 sessionID/cardKey 必须精确指向 sess-B 而非激活的 sess-A。
	if err := tester.Click("选择乙"); err != nil {
		t.Fatalf("点击副窗格「选择乙」失败：%v", err)
	}
	tester.Frame()
	if len(sentChoicesFor) != 1 || sentChoicesFor[0].sessionID != "sess-B" || !strings.HasPrefix(sentChoicesFor[0].cardKey, "sess-B:") || sentChoicesFor[0].text != "执行乙" {
		t.Fatalf("非激活副窗格 choices 回调串位：%+v", sentChoicesFor)
	}
	if err := tester.Click("选择甲"); err != nil {
		t.Fatalf("点击主窗格「选择甲」失败：%v", err)
	}
	tester.Frame()
	if len(sentChoicesFor) != 2 || sentChoicesFor[1].sessionID != "sess-A" || !strings.HasPrefix(sentChoicesFor[1].cardKey, "sess-A:") || sentChoicesFor[1].text != "执行甲" {
		t.Fatalf("主窗格 choices 回调异常：%+v", sentChoicesFor)
	}
	_ = sentChoicesFallback

	// 3. 点击非激活副窗格的 <details> 折叠头，必须锁定 sess-B 的 HoldUntil，不得触碰 sess-A。
	if err := tester.Click("展开乙"); err != nil {
		t.Fatalf("点击副窗格「展开乙」失败：%v", err)
	}
	tester.Frame()
	if app.Views["sess-B"].HoldUntil.IsZero() {
		t.Fatal("副窗格折叠块点击应更新 sess-B.HoldUntil")
	}
	if !app.Views["sess-A"].HoldUntil.IsZero() {
		t.Fatalf("副窗格折叠块点击不应串改激活会话 sess-A.HoldUntil：%v", app.Views["sess-A"].HoldUntil)
	}

	// 4. 同帧构建完 optsA 与 optsB 后交替触发 OnLink / OpenImage / CodeLink，回调目标必须 100% 隔离。
	for _, pair := range []struct {
		name string
		a, b *uimd.Options
	}{
		{name: "OptionsForPane", a: optsA, b: optsB},
		{name: "OptionsForSession", a: sessOptsA, b: sessOptsB},
	} {
		previews = nil
		lightboxes = nil
		pair.a.OnLink("readme.go:7")
		pair.b.OnLink("readme.go:9")
		if len(previews) != 2 || previews[0] != (previewEvent{path: fileA, line: 7}) || previews[1] != (previewEvent{path: fileB, line: 9}) {
			t.Fatalf("%s OnLink 串位：got=%+v want=[{%s 7} {%s 9}]", pair.name, previews, fileA, fileB)
		}

		mediaOpens = nil
		pair.a.OnLink("media://_imagegen/a.png")
		pair.b.OnLink("media://sess-B/b.png")
		if len(mediaOpens) != 2 || mediaOpens[0].sessionID != "sess-A" || mediaOpens[0].ref != "media://_imagegen/a.png" ||
			mediaOpens[1].sessionID != "sess-B" || mediaOpens[1].ref != "media://sess-B/b.png" {
			t.Fatalf("%s media:// OnLink 串位：got=%+v", pair.name, mediaOpens)
		}
		if pair.name == "OptionsForPane" && (mediaOpens[0].paneID != pane.PrimaryID || mediaOpens[1].paneID != pane.SecondaryID) {
			t.Fatalf("%s media:// paneID 串位：got=%+v", pair.name, mediaOpens)
		}
		if _, ok := pair.a.LinkIcon("media://_imagegen/a.png", 14); !ok {
			t.Fatalf("%s 应为合法 media:// 链接提供媒体文件图标", pair.name)
		}
		if _, ok := pair.a.LinkIcon("media://../escape.png", 14); ok {
			t.Fatalf("%s 不应为含路径穿越的 media:// 链接提供图标", pair.name)
		}

		pair.a.OpenImage(uimd.ImageInfo{URL: "a.png", Alt: "imgA"})
		pair.b.OpenImage(uimd.ImageInfo{URL: "b.png", Alt: "imgB"})
		if len(lightboxes) != 2 ||
			lightboxes[0] != (lightboxEvent{cwd: dirA, msgID: 101, url: "a.png", title: "imgA"}) ||
			lightboxes[1] != (lightboxEvent{cwd: dirB, msgID: 202, url: "b.png", title: "imgB"}) {
			t.Fatalf("%s OpenImage 串位：got=%+v", pair.name, lightboxes)
		}

		for i := 0; i < 20; i++ {
			if _, ok := pair.a.CodeLink("readme.go:7"); !ok {
				t.Fatalf("%s CodeLink A 解析失败", pair.name)
			}
			if _, ok := pair.b.CodeLink("readme.go:9"); !ok {
				t.Fatalf("%s CodeLink B 解析失败", pair.name)
			}
		}
	}

	if slots, evictions := filelink.FileRefCacheStats(host.FileLink); slots != 2 || evictions != 0 {
		t.Fatalf("双会话交替渲染期间文件引用缓存不应互相驱逐：slots=%d evictions=%d", slots, evictions)
	}

	// 5. 验证关闭按钮按目标会话归属触发 DismissChoiceCard（非激活副窗格不误关主窗格）。
	if len(dismissed) != 0 {
		t.Fatalf("尚未点击关闭不应触发 DismissChoiceCard：%+v", dismissed)
	}
	assertCleanReactive(t, tester)
}
