// bots_group_lightbox_test.go 在真实壳里验收群消息里看大图能左右翻：拍档的回复里有两张本机图片，点开第一张后大图里列着
// 这条回复的两张图；按右键翻到第二张、左键翻回第一张，逐帧断言当前是第几张和计数文字，与主对话回复里看大图一致。
package shell

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

func TestBotsGroupReplyImagesPageInLightbox(t *testing.T) {
	h := newHarness(t)
	call, modelID := openBotsShell(t, h)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.png"), filepath.Join(dir, "second.png")
	writeBotsTestPNG(t, first, color.RGBA{R: 220, G: 90, B: 60, A: 255})
	writeBotsTestPNG(t, second, color.RGBA{R: 60, G: 140, B: 220, A: 255})
	newBot := func(name, avatar string) string {
		var res struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true}, &res)
		if res.Bot.ID == "" {
			t.Fatalf("建拍档 %s 没拿到 ID", name)
		}
		return res.Bot.ID
	}
	fox, cat := newBot("小狐", "fox"), newBot("小猫", "cat")
	var created struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "看图群", "members": []string{fox, cat}, "owner": fox}, &created)
	if created.Group.ID == "" {
		t.Fatal("建群没拿到 ID")
	}
	waitUI := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		h.applyUntil(what, func() bool {
			h.tester.Frame()
			if time.Now().After(deadline) {
				t.Fatalf("等不到%s，界面文字=%q", what, h.tester.Texts())
			}
			return cond()
		})
	}
	waitUI("群出现在侧栏", func() bool { return h.tester.HasText("看图群") })
	if err := h.tester.Click("看图群"); err != nil {
		t.Fatal(err)
	}

	h.model = &scriptedModel{next: make(chan string, 1)}
	h.model.next <- "两张图：\n\n![第一张](" + first + ")\n\n![第二张](" + second + ")\n"
	close(h.model.next)
	call("bots.group.send", map[string]any{"id": created.Group.ID, "text": "@小猫 发两张图"}, nil)
	waitUI("回复里的两张图都显示出来", func() bool {
		_, a := h.tester.AccessByRole(ui.RoleImage, "第一张")
		_, b := h.tester.AccessByRole(ui.RoleImage, "第二张")
		return a && b
	})

	img, _ := h.tester.AccessByRole(ui.RoleImage, "第一张")
	h.tester.ClickAt(img.Bounds.Center())
	h.tester.Frame()
	lb := h.app.MainWindow().Lightbox.PeekActive()
	if lb == nil || len(lb.Images) != 2 || lb.Index != 0 || !samePath(lb.Images[1].Path, second) || !h.tester.HasText("1 / 2") {
		t.Fatalf("点开第一张，大图里应列着这条回复的两张图、停在第一张：%+v，界面文字=%q", lb, h.tester.Texts())
	}

	h.tester.Key(0, ui.KeyRight)
	h.tester.Frame()
	if lb = h.app.MainWindow().Lightbox.PeekActive(); lb == nil || lb.Index != 1 || !h.tester.HasText("2 / 2") {
		t.Fatalf("按右键应翻到第二张：%+v，界面文字=%q", lb, h.tester.Texts())
	}
	h.tester.Key(0, ui.KeyLeft)
	h.tester.Frame()
	if lb = h.app.MainWindow().Lightbox.PeekActive(); lb == nil || lb.Index != 0 || !h.tester.HasText("1 / 2") {
		t.Fatalf("按左键应翻回第一张：%+v，界面文字=%q", lb, h.tester.Texts())
	}
	if dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS")); dir != "" {
		// 大图在后台解码，等「加载中」消失再拍。
		waitUI("大图解码完成", func() bool { return !h.tester.HasText(locales.In("zh-Hans").CommonLoading()) })
		dumpBotsLightDark(t, h, dir, "bots-lightbox")
	}
}

// writeBotsTestPNG 写一张纯色小图，作为拍档回复里引用的本机图片。
func writeBotsTestPNG(t *testing.T, path string, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			img.Set(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
