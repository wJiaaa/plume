// reply_actions_hover_test.go 在真实壳下验证主对话最后一轮与拍档群聊最后一段回复的操作行均改为悬停才显示且下方内容零跳动；
// 设置 PLUME_DUMP_HOVER_SHOTS 时输出悬停前后关键帧 PNG（主对话浅色、拍档群聊深色）。
package shell

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/infra/locales"
	collabbots "plume/internal/plugin/builtin/collab/bots"
)

func actionRectInk(img image.Image, rect ui.Rect) int {
	ref := img.At(int(rect.X-12), int(rect.Y+rect.H/2))
	rr, rg, rb, _ := ref.RGBA()
	absInt := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	n := 0
	for y := int(rect.Y) + 2; y < int(rect.Y+rect.H)-2; y++ {
		for x := int(rect.X) + 2; x < int(rect.X+rect.W)-2; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			n += max(absInt(int(cr>>8)-int(rr>>8)), absInt(int(cg>>8)-int(rg>>8)), absInt(int(cb>>8)-int(rb>>8)))
		}
	}
	return n
}

func TestReplyActionsLastRoundHoverAndShots(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_HOVER_SHOTS"))

	t.Run("main-chat-light", func(t *testing.T) {
		h, _, m := setupParityMainChat(t, false)
		h.app.Prefs.SetReduceMotion("off")
		h.notifyAll()
		h.tester.MoveTo(ui.Point{X: 10, Y: 10})
		for range 16 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		copyRect, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			t.Fatal("主对话找不到最后一轮复制按钮")
		}
		replyRect, ok := h.tester.Find("正文走主对话的 Markdown")
		if !ok {
			t.Fatalf("找不到主对话最后一轮回复正文：%q", h.tester.Texts())
		}
		compTopBefore := h.app.ActivePane().EnsureComposer().ComposerHandle.Bounds().Y
		if ink := actionRectInk(h.tester.Image(), copyRect); ink != 0 {
			t.Fatalf("主对话最后一轮未悬停时操作行应隐藏，ink=%d", ink)
		}
		if shotDir != "" {
			dumpMenuShot(t, shotDir, "main-idle-light", h.tester)
		}

		h.tester.MoveTo(replyRect.Center())
		for range 16 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		if ink := actionRectInk(h.tester.Image(), copyRect); ink == 0 {
			t.Fatal("主对话最后一轮悬停后操作行应可见")
		}
		if compTopAfter := h.app.ActivePane().EnsureComposer().ComposerHandle.Bounds().Y; compTopAfter != compTopBefore {
			t.Fatalf("主对话最后一轮悬停前后输入框纵坐标不应变化：%.2f→%.2f", compTopBefore, compTopAfter)
		}
		if shotDir != "" {
			dumpMenuShot(t, shotDir, "main-hover-light", h.tester)
		}
	})

	t.Run("bots-group-dark", func(t *testing.T) {
		const groupName = "悬停群"
		h := newHarness(t)
		h.app.Prefs.SetReduceMotion("off")
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
		h.tester.SetDark(true)
		pluginRT := attachContractPluginsForCollabE2E(t, h)
		h.applyUntil("拍档插件就绪", func() bool {
			for _, e := range pluginRT.CatalogSnapshot() {
				if e.ID == botsPluginID {
					return e.Phase == "ready"
				}
			}
			return false
		})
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
					t.Fatalf("%s 解析失败：%v", method, err)
				}
			}
		}
		newBot := func(name, avatar string) string {
			var res struct {
				Bot struct {
					ID string `json:"id"`
				} `json:"bot"`
			}
			call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": "test/model", "memoryOff": true}, &res)
			return res.Bot.ID
		}
		foxID, catID := newBot("小狐", "fox"), newBot("小猫", "cat")
		var gRes struct {
			Group struct {
				ID string `json:"id"`
			} `json:"group"`
		}
		call("bots.groups.create", map[string]any{"name": groupName, "members": []string{foxID, catID}, "owner": foxID}, &gRes)
		gid := gRes.Group.ID

		at := time.Now().Add(-6 * time.Minute).UnixMilli()
		seedBotsGroupTimelineFile(t, h.app.DataDir, gid, []collabbots.GroupMessage{
			{Seq: 1, Author: collabbots.AuthorUser, Text: "@小狐 请看看登录页在哪", At: at},
			{Seq: 2, Author: foxID, Text: "登录页在 `internal/auth/login.go`，我顺便整理了入口。", At: at + 1000, Round: 1, ReplyTo: 1, By: collabbots.AuthorUser},
			{Seq: 3, Author: collabbots.AuthorUser, Text: "@小猫 好的，给出一段示例说明。", At: at + 2000},
			{Seq: 4, Author: catID, Text: botsShotReply, At: at + 3000, Round: 2, ReplyTo: 3, By: collabbots.AuthorUser},
		})
		h.applyUntil("群出现在侧栏", func() bool {
			h.tester.Frame()
			return h.tester.HasText(groupName)
		})
		if err := h.tester.Click(groupName); err != nil {
			t.Fatal(err)
		}
		h.applyUntil("群消息加载完成", func() bool {
			h.tester.Frame()
			return h.tester.HasText("正文走主对话的 Markdown")
		})
		h.tester.MoveTo(ui.Point{X: 10, Y: 10})
		for range 16 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		m := locales.In("zh-Hans")
		copyRect, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			t.Fatal("拍档群聊找不到最后一段回复的复制按钮")
		}
		replyRect, ok := h.tester.Find("正文走主对话的 Markdown")
		if !ok {
			t.Fatalf("找不到拍档群聊最后一段回复正文：%q", h.tester.Texts())
		}
		inputBefore, ok := h.tester.AccessByRole(ui.RoleTextField, m.BotsGroupPlaceholder(groupName))
		if !ok {
			t.Fatal("找不到群输入框")
		}
		if ink := actionRectInk(h.tester.Image(), copyRect); ink != 0 {
			t.Fatalf("拍档群聊最后一段未悬停时「复制」应隐藏，ink=%d", ink)
		}
		if shotDir != "" {
			dumpMenuShot(t, shotDir, "bots-idle-dark", h.tester)
		}

		h.tester.MoveTo(replyRect.Center())
		for range 16 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		if ink := actionRectInk(h.tester.Image(), copyRect); ink == 0 {
			t.Fatal("拍档群聊最后一段悬停后「复制」应可见")
		}
		if inputAfter, ok := h.tester.AccessByRole(ui.RoleTextField, m.BotsGroupPlaceholder(groupName)); !ok || inputAfter.Bounds.Y != inputBefore.Bounds.Y {
			t.Fatalf("拍档群聊最后一段悬停前后输入框纵坐标不应变化：%.2f→%.2f ok=%v", inputBefore.Bounds.Y, inputAfter.Bounds.Y, ok)
		}
		if shotDir != "" {
			dumpMenuShot(t, shotDir, "bots-hover-dark", h.tester)
		}
	})
}
