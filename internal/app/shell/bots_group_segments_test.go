// bots_group_segments_test.go 在真实壳下逐帧验证同一位拍档连发合并成一段：
// 段内间距等于单条消息内两段话间距（误差 <= 0.5pt）、淡色失败说明+重试成功同规则、
// 不同发言人间距不变、段末唯一操作行整段复制跳过淡色说明、悬停移入移出全帧零挪动与减少动效瞬切；
// 设置 PLUME_DUMP_BOTS_GROUP_SHOTS 时输出浅深色各两张截图（不悬停与悬停）。
package shell

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	collabbots "plume/internal/plugin/builtin/collab/bots"
)

func seedBotsGroupTimelineFile(t *testing.T, dataDir, gid string, msgs []collabbots.GroupMessage) {
	t.Helper()
	dir := filepath.Join(state.BotsHomeRoot(dataDir), "groups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	for _, msg := range msgs {
		line, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, gid+".jsonl"), []byte(buf.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBotsGroupSegmentsSpacingHoverAndShots(t *testing.T) {
	const groupName = "分段群"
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
	foxID, catID := newBot("大天才", "fox"), newBot("小猫", "cat")
	var gRes struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": groupName, "members": []string{foxID, catID}, "owner": foxID}, &gRes)
	gid := gRes.Group.ID

	at := time.Now().Add(-5 * time.Minute).UnixMilli()
	failNote := m.BotsFailError("鉴权失败（401）")
	h.app.Prefs.SetReduceMotion("off")
	seedBotsGroupTimelineFile(t, h.app.DataDir, gid, []collabbots.GroupMessage{
		{Seq: 1, Author: collabbots.AuthorUser, Text: "大家好，打个招呼", At: at},
		{Seq: 2, Author: foxID, Text: "", At: at + 1000, Round: 1, ReplyTo: 1, By: collabbots.AuthorUser, Status: collabbots.StatusFailed, Reason: "error", Error: "鉴权失败（401）"},
		{Seq: 3, Author: foxID, Text: "第一段话说明了当前进展。\n\n第二段话补齐了下一步安排。", At: at + 2000, Round: 1, ReplyTo: 1, By: collabbots.AuthorUser},
		{Seq: 4, Author: foxID, Text: "你好呀！今天想聊点啥？", At: at + 3000, Round: 1, ReplyTo: 1, By: collabbots.AuthorUser},
		{Seq: 5, Author: catID, Text: "收到，我随时准备配合。", At: at + 4000, Round: 1, ReplyTo: 1, By: collabbots.AuthorUser},
	})
	h.applyUntil("群出现在侧栏", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupName)
	})
	if err := h.tester.Click(groupName); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("分段消息加载完成", func() bool {
		h.tester.Frame()
		return h.tester.HasText("你好呀！今天想聊点啥？") && h.tester.HasText("收到，我随时准备配合。")
	})
	h.settle()

	mustFind := func(s string) ui.Rect {
		t.Helper()
		r, ok := h.tester.Find(s)
		if !ok {
			t.Fatalf("找不到 %q，texts=%q", s, h.tester.Texts())
		}
		return r
	}
	rFail := mustFind(failNote)
	rP1 := mustFind("第一段话说明了当前进展。")
	rP2 := mustFind("第二段话补齐了下一步安排。")
	rRetry := mustFind("你好呀！今天想聊点啥？")
	rCat := mustFind("收到，我随时准备配合。")

	// 1. 真实 Markdown 两段间距 vs 同一段内条与条间距（包含淡色失败说明 + 重试成功），误差 <= 0.5pt。
	intraGap := rP2.Y - (rP1.Y + rP1.H)
	failToNextGap := rP1.Y - (rFail.Y + rFail.H)
	msgToMsgGap := rRetry.Y - (rP2.Y + rP2.H)
	t.Logf("intra=%.2f failToNext=%.2f msgToMsg=%.2f", intraGap, failToNextGap, msgToMsgGap)
	if math.Abs(float64(failToNextGap-intraGap)) > 0.5 {
		t.Fatalf("淡色失败说明到重试成功间距不符：got=%.2f want=%.2f±0.5 (fail=%+v p1=%+v)", failToNextGap, intraGap, rFail, rP1)
	}
	if math.Abs(float64(msgToMsgGap-intraGap)) > 0.5 {
		t.Fatalf("同人相邻两条间距应等于单条内两段间距：got=%.2f want=%.2f±0.5 (p2=%+v retry=%+v)", msgToMsgGap, intraGap, rP2, rRetry)
	}

	// 2. 段内只留段末一个复制按钮；不同发言人之间间距保持 44px 左右。
	var copies []ui.Rect
	for _, info := range h.tester.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.CommonCopy() && info.Bounds.Y >= rRetry.Y+rRetry.H && info.Bounds.Y < rCat.Y {
			copies = append(copies, info.Bounds)
		}
		if info.Role == ui.RoleButton && info.Name == m.CommonCopy() && info.Bounds.Y >= rFail.Y && info.Bounds.Y < rRetry.Y {
			t.Fatalf("段内中间不应出现复制按钮：%+v", info)
		}
	}
	if len(copies) != 1 {
		t.Fatalf("大天才这一段末尾应恰好有一个复制按钮：%v", copies)
	}
	segCopy := copies[0]
	if diffGap := rCat.Y - (segCopy.Y + segCopy.H); diffGap < 43 || diffGap > 45 {
		t.Fatalf("不同发言人间距应保持在 44px 左右，实际 %.2f (segCopy=%+v cat=%+v)", diffGap, segCopy, rCat)
	}

	// 3. 逐帧悬停移入（落在淡色失败说明上）与移出：透明度单调变化，所有消息位置零挪动。
	// （先测未悬停和悬停动效，再点击复制，避免复制成功 1800ms 反馈与焦点让操作行保持显示。）
	imgInk := func(rect ui.Rect) int {
		img := h.tester.Image()
		ref := img.At(int(rect.X-12), int(rect.Y+rect.H/2))
		rr, rg, rb, _ := ref.RGBA()
		absInt := func(v int) int {
			if v < 0 {
				return -v
			}
			return v
		}
		n := 0
		for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
			for x := int(rect.X); x < int(rect.X+rect.W); x++ {
				cr, cg, cb, _ := img.At(x, y).RGBA()
				n += max(absInt(int(cr>>8)-int(rr>>8)), absInt(int(cg>>8)-int(rg>>8)), absInt(int(cb>>8)-int(rb>>8)))
			}
		}
		return n
	}
	baseYs := map[string]float32{
		failNote:        rFail.Y,
		"第一段话说明了当前进展。":  rP1.Y,
		"第二段话补齐了下一步安排。": rP2.Y,
		"你好呀！今天想聊点啥？":   rRetry.Y,
		"收到，我随时准备配合。":   rCat.Y,
	}
	checkPositions := func(phase string) {
		t.Helper()
		for label, wantY := range baseYs {
			if cur, _ := h.tester.Find(label); cur.Y != wantY {
				t.Fatalf("%s 期间 %q 发生了挪动：%.2f→%.2f", phase, label, wantY, cur.Y)
			}
		}
	}
	h.tester.MoveTo(ui.Point{X: 10, Y: 10})
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if ink := imgInk(segCopy); ink != 0 {
		t.Fatalf("未悬停时旧段操作行应隐藏，ink=%d", ink)
	}
	if shotDir != "" {
		dumpMenuShot(t, shotDir, "a2-segment-idle-light", h.tester)
	}
	h.tester.MoveTo(rFail.Center())
	prev := 0
	for range 10 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		checkPositions("hover-in")
		ink := imgInk(segCopy)
		if ink < prev {
			t.Fatalf("悬停淡色失败说明淡入应单调上升：%d→%d", prev, ink)
		}
		prev = ink
	}
	if prev == 0 {
		t.Fatal("悬停淡色失败说明后段末复制按钮应可见")
	}
	if shotDir != "" {
		dumpMenuShot(t, shotDir, "a2-segment-hover-light", h.tester)
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
		h.tester.SetDark(true)
		h.notifyAll()
		h.settle()
		dumpMenuShot(t, shotDir, "a2-segment-hover-dark", h.tester)
		h.tester.MoveTo(ui.Point{X: 10, Y: 10})
		for range 12 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		dumpMenuShot(t, shotDir, "a2-segment-idle-dark", h.tester)
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeLight)
		h.tester.SetDark(false)
		h.notifyAll()
		h.settle()
		h.tester.MoveTo(rFail.Center())
		for range 12 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
	}
	h.tester.MoveTo(ui.Point{X: 10, Y: 10})
	prev = imgInk(segCopy)
	for range 10 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		checkPositions("hover-out")
		ink := imgInk(segCopy)
		if ink > prev {
			t.Fatalf("移出悬停淡出应单调下降：%d→%d", prev, ink)
		}
		prev = ink
	}
	if prev != 0 {
		t.Fatalf("移出后操作行应完全隐藏，ink=%d", prev)
	}

	// 4. 减少动效时移入/移出首帧直接切换。
	h.app.Prefs.SetReduceMotion("on")
	h.app.Signals.Notify()
	h.settle()
	h.tester.MoveTo(rFail.Center())
	h.tester.Frame()
	if ink := imgInk(segCopy); ink == 0 {
		t.Fatal("减少动效悬停首帧应立即显示")
	}
	checkPositions("reduced-hover-in")
	h.tester.MoveTo(ui.Point{X: 10, Y: 10})
	h.tester.Frame()
	if ink := imgInk(segCopy); ink != 0 {
		t.Fatalf("减少动效移出首帧应立即隐藏，ink=%d", ink)
	}
	checkPositions("reduced-hover-out")

	// 5. 点击段末复制，应拼接两段正文并跳过淡色失败说明。
	h.tester.MoveTo(rFail.Center())
	h.tester.Frame()
	h.tester.ClickAt(segCopy.Center())
	h.settle()
	wantCopy := "第一段话说明了当前进展。\n\n第二段话补齐了下一步安排。\n\n你好呀！今天想聊点啥？"
	if got := h.tester.Clipboard(); got != wantCopy {
		t.Fatalf("整段复制内容不符：\ngot = %q\nwant= %q", got, wantCopy)
	}
}
