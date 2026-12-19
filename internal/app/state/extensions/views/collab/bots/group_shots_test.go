// group_shots_test.go 在设置 PLUME_DUMP_BOTS_GROUP_SHOTS 时，把群聊页（消息流、待发附件、输入框）按浅色与深色各存一张图，供人工目检。
// 这里的宿主是测试替身：正文不经主对话渲染，只看页面布局与输入框；不设环境变量时跳过。
package bots

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

func TestDumpGroupPageShots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_BOTS_GROUP_SHOTS")
	}
	m := locales.In("zh-Hans")
	for _, mode := range []string{"light", "dark"} {
		bridge, host := newFakeBridge(twoBots()...), newFakeHost()
		gf := newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
		at := testNow.Add(-10 * time.Minute).UnixMilli()
		gf.msgs["g000000000001"] = []groupMessage{
			{Seq: 1, Author: authorUser, Text: "@小狐 帮我看下登录页的报错", At: at, Attachments: []string{"/tmp/shots/报错截图.png"}},
			{Seq: 2, Author: "b000000000001", Text: "看了，原因是 **token 过期** 后没有刷新：\n\n- 先补刷新逻辑\n- 再加重试\n\n```go\nif expired(tok) {\n\ttok = refresh(tok)\n}\n```\n\n@小猫 你来补一下测试", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
			{Seq: 3, Author: "b000000000002", Text: "好的，测试已补上。", At: at + 2000, Round: 1, ReplyTo: 2, By: "b000000000001"},
		}
		bridge.groups = gf
		host.picks = []string{"/tmp/shots/需求.md"}
		e := newBotsEnv(t, bridge, host)
		if mode == "dark" {
			e.tt.SetDark(true)
		}
		e.click("攻关小组")
		e.clickAccess(ui.RoleButton, m.AppAttachDialogTitle())
		e.settle()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, "bots-group-"+mode+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, e.tt.Image()); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
}
