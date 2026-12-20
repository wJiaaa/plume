// bots_group_shots_test.go 在真实壳里打开拍档群聊：建两个拍档和一个群，@ 其中一个发消息，脚本模型回一段带标题、列表和 Go 代码块的 Markdown。
// 断言正文走主对话的 Markdown 渲染（标题不带井号、代码块有主对话的「复制代码」）、消息流里没有重试和停止按钮；
// 设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时另存浅色与深色截图，供交付验收。
package shell

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/infra/locales"
)

const (
	botsPluginID    = "plume.bots"
	botsPageSurface = "ext:plume.bots:bots"
	botsShotReply   = "## 验收说明\n\n- 正文走主对话的 Markdown\n- 代码块带复制按钮\n\n```go\nfunc hello() string {\n\treturn \"partners\"\n}\n```\n"
)

func TestBotsGroupChatRendersLikeMainChat(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	m := locales.In("zh-Hans")
	h := newHarness(t)
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	h.applyUntil("拍档插件就绪", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == botsPluginID {
				return e.Phase == "ready"
			}
		}
		return false
	})
	// 成员会话经测试网关取模型，h.app.NewModel 再把它换成脚本模型。
	setproviders.SetGateway(&h.app.App, &h.app.settings.providers, testGateway)
	h.settle()
	active, ok := h.app.ActiveModel()
	if !ok {
		t.Fatal("测试网关没给出可用的文本模型")
	}
	modelID := active.Id
	waitUI := func(what string, cond func() bool) {
		t.Helper()
		h.applyUntil(what, func() bool {
			h.tester.Frame()
			return cond()
		})
	}

	// 群输入框选附件时，假对话框给一张真图片和一份文档，验证经 shell 复用的首页附件条。
	picked := botsShotAttachments(t)
	h.app.Host.OpenFileDialog = func(mygo.OpenDialogOptions) ([]string, error) { return picked, nil }
	h.app.actions.OpenRailPage(botsPageSurface)
	h.notifyAll()
	env := &roundTripEnv{t: t, h: h, pluginRT: pluginRT}
	var instGen string
	var mountSeq uint64
	if err := env.runPumped("拍档页挂载", func(ctx context.Context) error {
		var wErr error
		instGen, mountSeq, _, wErr = h.app.pluginUIMgr.WaitSurfaceIdentity(ctx, botsPluginID, botsPageSurface)
		return wErr
	}); err != nil {
		t.Fatalf("拍档页没挂上：%v", err)
	}
	call := func(method string, args any, out any) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		res, err := env.invokeMountedRPC(botsPluginID, instGen, mountSeq, pluginapi.UIRPCRequest{SurfaceID: botsPageSurface, Method: method, Args: raw})
		if err != nil {
			t.Fatalf("%s 失败：%v", method, err)
		}
		if out != nil {
			if err := json.Unmarshal(res, out); err != nil {
				t.Fatalf("%s 返回解析失败：%v %s", method, err, res)
			}
		}
	}
	type botRes struct {
		Bot struct {
			ID string `json:"id"`
		} `json:"bot"`
	}
	memoryOff := true
	newBot := func(name, avatar string) string {
		var res botRes
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": memoryOff}, &res)
		if res.Bot.ID == "" {
			t.Fatalf("建拍档 %s 没拿到 ID", name)
		}
		return res.Bot.ID
	}
	fox, cat := newBot("小狐", "fox"), newBot("小猫", "cat")
	var groupRes struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "验收群", "members": []string{fox, cat}, "owner": fox}, &groupRes)
	if groupRes.Group.ID == "" {
		t.Fatal("建群没拿到 ID")
	}
	waitUI("群出现在侧栏", func() bool { return h.tester.HasText("验收群") })
	if err := h.tester.Click("验收群"); err != nil {
		t.Fatal(err)
	}

	// 脚本模型一次写完整段 Markdown 后收尾；只 @ 小猫，不经群主分派。
	h.model = &scriptedModel{next: make(chan string, 1)}
	h.model.next <- botsShotReply
	close(h.model.next)
	call("bots.group.send", map[string]any{"id": groupRes.Group.ID, "text": "@小猫 写一段验收说明"}, nil)
	deadline := time.Now().Add(8 * time.Second)
	// 回复中的那一行也会流式显示正文，所以要等这一轮结束（「回复中」消失）再断言消息流里没有停止按钮。
	waitUI("小猫回复完、正文渲染出来", func() bool {
		if time.Now().After(deadline) {
			var msgs json.RawMessage
			call("bots.group.messages", map[string]any{"id": groupRes.Group.ID}, &msgs)
			t.Fatalf("等不到小猫回复完、正文渲染出来：群消息=%s，界面文字=%q", msgs, h.tester.Texts())
		}
		return h.tester.HasText("验收说明") && h.tester.HasText("return \"partners\"") && !h.tester.HasText(m.BotsJobRunning())
	})
	h.settle()

	if h.tester.HasText("## 验收说明") || !h.tester.HasText(m.MdCopyCode()) {
		t.Fatalf("回复正文应走主对话的 Markdown 渲染（标题不带井号、代码块有复制按钮），texts=%q", h.tester.Texts())
	}
	if h.tester.HasText(m.CommonRetry()) || h.tester.HasText(m.CommonStop()) {
		t.Fatalf("消息流里不应有重试和停止按钮，texts=%q", h.tester.Texts())
	}
	attach, ok := h.tester.AccessByRole(ui.RoleButton, m.AppAttachDialogTitle())
	if !ok {
		t.Fatalf("群输入框应有添加附件按钮，texts=%q", h.tester.Texts())
	}
	h.tester.ClickAt(attach.Bounds.Center())
	waitUI("附件条出现", func() bool { return h.tester.HasText("需求.md") })
	if _, ok := h.tester.AccessByRole(ui.RoleButton, m.ChatPreviewImageLabel("设计稿.png")); !ok {
		t.Fatalf("图片附件应出首页同款的缩略图格，texts=%q", h.tester.Texts())
	}
	h.settle()
	if shotDir == "" {
		return
	}
	dumpMenuShot(t, shotDir, "bots-group-light", h.tester)
	h.app.Prefs.Theme = "dark"
	h.tester.SetDark(true)
	h.notifyAll()
	h.settle()
	dumpMenuShot(t, shotDir, "bots-group-dark", h.tester)

	// 配置在弹窗里：点头部的配置按钮，深色、浅色各存一张。
	gear, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
	if !ok {
		t.Fatalf("群页头部应有配置按钮，texts=%q", h.tester.Texts())
	}
	h.tester.ClickAt(gear.Bounds.Center())
	waitUI("配置弹窗出现", func() bool { return h.tester.HasText(m.CommonDone()) })
	h.tester.Advance(2 * time.Second)
	h.settle()
	dumpMenuShot(t, shotDir, "bots-group-config-dark", h.tester)
	h.app.Prefs.Theme = "light"
	h.tester.SetDark(false)
	h.notifyAll()
	h.settle()
	dumpMenuShot(t, shotDir, "bots-group-config-light", h.tester)
}

// botsShotAttachments 在临时目录写一张小图和一份文档，作为群输入框要添加的附件。
func botsShotAttachments(t *testing.T) []string {
	t.Helper()
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 96, 96))
	for y := range 96 {
		for x := range 96 {
			img.Set(x, y, color.RGBA{R: uint8(80 + x), G: uint8(120 + y), B: 220, A: 255})
		}
	}
	pngPath, docPath := filepath.Join(dir, "设计稿.png"), filepath.Join(dir, "需求.md")
	f, err := os.Create(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docPath, []byte("# 需求\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{pngPath, docPath}
}

// TestBotsGroupHoverActionRowShots 在真实壳群聊里补拍悬停旧回复与悬停你的消息操作行淡入截图（浅深色各一张，产品代码不改）。
func TestBotsGroupHoverActionRowShots(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if shotDir == "" {
		t.Skip("未设置 PLUME_DUMP_BOTS_GROUP_SHOTS")
	}
	const groupName = "悬停验收群"
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, groupName)
	sendScriptedTurn(t, h, m, call, gid, "@小狐 第一轮帮我看下登录问题", "第一轮回复：令牌刷新已定位到竞态。", waitUI, "第一轮回复")
	sendScriptedTurn(t, h, m, call, gid, "@小猫 第二轮补下测试", "第二轮回复：回归测试已补全并全部通过。", waitUI, "第二轮回复")

	for _, mode := range []string{"light", "dark"} {
		h.app.Prefs.Theme = mode
		h.tester.SetDark(mode == "dark")
		h.notifyAll()
		h.settle()
		h.tester.Advance(300 * time.Millisecond)
		h.tester.Frame()

		// 悬停旧回复（第一轮），推进 240ms 让操作行完整淡入。
		if err := h.tester.Hover("第一轮回复：令牌刷新已定位到竞态。"); err != nil {
			t.Fatalf("悬停旧回复失败：%v", err)
		}
		h.tester.Advance(240 * time.Millisecond)
		h.tester.Frame()
		dumpMenuShot(t, shotDir, "a1-shell-hover-old-reply-"+mode, h.tester)

		// 悬停你的消息（第一轮提问），推进 240ms 让时间与复制按钮完整淡入。
		if err := h.tester.Hover("@小狐 第一轮帮我看下登录问题"); err != nil {
			t.Fatalf("悬停你的消息失败：%v", err)
		}
		h.tester.Advance(240 * time.Millisecond)
		h.tester.Frame()
		dumpMenuShot(t, shotDir, "a1-shell-hover-user-msg-"+mode, h.tester)
	}
}
