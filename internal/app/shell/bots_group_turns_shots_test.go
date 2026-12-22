// bots_group_turns_shots_test.go 在真实壳与真实 plume.bots 插件下脚本化两位拍档轮流发言与相互接力，
// 验证发言顺序、固定位置、排队折叠与滚动不弹悬停操作行；设置 PLUME_DUMP_BOTS_GROUP_SHOTS 时输出关键帧截图。
package shell

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/core/llm"
)

func TestBotsGroupTurnsFlowAndShots(t *testing.T) {
	const (
		groupName = "值班聊天室"
		bgUser    = "@小狐 帮我整理一份周末出行备忘"
		bgReply   = "好的，周末出行备忘先列这几项：\n\n1. 交通：查好早班地铁和返程末班车。\n2. 饮水：带保温杯装热茶，再备一瓶矿泉水。\n3. 衣物：山顶风大，记得多带一件防风外套。\n4. 食品：备点橘子、坚果和轻便干粮。\n5. 安全：手机满电并带上充电宝，天黑前下撤。"
		turnUser  = "@小狐 @小猫 聊两句周末安排"
		foxPart1  = "周六我想去西山爬一圈，顺便带壶热茶。"
		foxTail1  = "\n\n@小猫 你那边怎么安排？"
		catPart2  = "本来打算补个觉，看你这么起劲我也想去了。"
		catTail2  = "\n\n要是出发的话咱早点走，@小狐 你定集合时间吧。"
		foxPart3  = "那就八点半在北门地铁口碰头，@小猫 你顺路带点零食。"
		catPart4  = "行，我带橘子和坚果，再顺路买两杯热美式，周六见！"
	)
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, groupName)
	h.tester.Resize(1080, 760)
	h.settle()

	setMode := func(mode string) {
		src := mygo.ThemeLight
		if mode == "dark" {
			src = mygo.ThemeDark
		}
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, src)
		h.tester.SetDark(mode == "dark")
		h.notifyAll()
		h.settle()
		h.tester.Advance(300 * time.Millisecond)
		h.tester.Frame()
	}
	setMode("light")

	// 先补一轮稍长的背景消息，保证第 5 张有足够内容滚动。
	sendScriptedTurn(t, h, m, call, gid, bgUser, bgReply, waitUI, "天黑前下撤")

	// 准备 1 -> 2 -> 3 -> 4 四步脚本化流式模型；前 3 步先发正文再停在 gate 上供逐帧核验与截图。
	gate1 := make(chan struct{})
	gate2 := make(chan struct{})
	gate3 := make(chan struct{})
	installStep := func(head string, gate chan struct{}, tail string) {
		next := make(chan string, 2)
		next <- head
		if gate == nil {
			if tail != "" {
				next <- tail
			}
			close(next)
		} else {
			go func() {
				<-gate
				if tail != "" {
					next <- tail
				}
				close(next)
			}()
		}
		h.model = &scriptedModel{next: next, onStream: func([]llm.Message) {}}
	}

	// 1. 第一人（小狐）正在说，第二人（小猫）「等着接话」。
	installStep(foxPart1, gate1, foxTail1)
	call("bots.group.send", map[string]any{"id": gid, "text": turnUser}, nil)
	waitUI("小狐开始说且小猫等着接话", func() bool {
		return h.tester.HasText(foxPart1) && h.tester.HasText(m.BotsJobRunning()) && h.tester.HasText(m.BotsWaitingToReply())
	})
	h.settle()
	dumpShotIfSet(t, shotDir, "01-first-speaking-second-waiting-light", h.tester)
	setMode("dark")
	dumpShotIfSet(t, shotDir, "01-first-speaking-second-waiting-dark", h.tester)
	setMode("light")

	// 记录小猫还在排队时的名字坐标，放行小狐后核对小猫原地变成「回复中」且位置不跳。
	waitCat, ok := findTimelineAccess(h.tester, "小猫")
	if !ok {
		t.Fatal("排队阶段找不到小猫名字节点")
	}
	// 2. 放行小狐，第二人（小猫）刚开口。
	installStep(catPart2, gate2, catTail2)
	close(gate1)
	waitUI("小狐说完且小猫刚开口", func() bool {
		return h.tester.HasText("你那边怎么安排") && h.tester.HasText(catPart2) && !h.tester.HasText(m.BotsWaitingToReply())
	})
	h.settle()
	liveCat, ok := findTimelineAccess(h.tester, "小猫")
	if !ok {
		t.Fatal("回复阶段找不到小猫名字节点")
	}
	if dx := liveCat.Bounds.X - waitCat.Bounds.X; dx < -0.5 || dx > 0.5 {
		t.Fatalf("小猫从排队升为回复中时横坐标偏移：wait=%.2f live=%.2f", waitCat.Bounds.X, liveCat.Bounds.X)
	}
	dumpShotIfSet(t, shotDir, "02-first-done-second-started-light", h.tester)
	setMode("dark")
	dumpShotIfSet(t, shotDir, "02-first-done-second-started-dark", h.tester)
	setMode("light")

	// 3. 放行小猫（末尾 @小狐），接力回到小狐（带「接力自 小猫」）。
	installStep(foxPart3, gate3, "")
	close(gate2)
	waitUI("接力回到小狐", func() bool {
		return h.tester.HasText(foxPart3) && h.tester.HasText(m.BotsRelayFrom("小猫"))
	})
	h.settle()
	dumpShotIfSet(t, shotDir, "03-relay-back-to-first-light", h.tester)

	// 4. 放行小狐（末尾 @小猫），再接力回小猫收尾，全部结束。
	installStep(catPart4, nil, "")
	close(gate3)
	waitUI("全部结束", func() bool {
		return h.tester.HasText(catPart4) && !h.tester.HasText(m.BotsJobRunning()) && !h.tester.HasText(m.BotsWaitingToReply())
	})
	h.settle()
	dumpShotIfSet(t, shotDir, "04-all-done-light", h.tester)

	// 5. 鼠标停在消息上、内容正在滚动：验证滚动过去停在鼠标下的消息不弹出操作行按钮。
	tlPoint := ui.Point{X: 540, Y: 260}
	h.tester.MoveTo(ui.Point{X: 10, Y: 10})
	h.tester.Advance(250 * time.Millisecond)
	h.tester.Frame()
	// 先把鼠标真实移到消息区（此时停在底部最新消息或某条回复上），再把鼠标保持静止并滚动内容。
	h.tester.MoveTo(tlPoint)
	h.tester.Advance(250 * time.Millisecond)
	h.tester.Frame()
	// 向上滚让早先的回复滚到鼠标下面，鼠标不动。
	h.tester.Scroll(tlPoint, 0, -520)
	h.tester.Advance(250 * time.Millisecond)
	h.tester.Frame()
	// 找当前视口靠近 tlPoint 的回复正文并验证其下方「复制」操作行没有因滚动弹出。
	hoverReply, ok := h.tester.Find("周六我想去西山爬一圈")
	if ok {
		bg := h.tester.Image().At(int(tlPoint.X), int(hoverReply.Y-16))
		for _, acc := range h.tester.AccessAll() {
			if acc.Role == ui.RoleButton && acc.Name == m.CommonCopy() && acc.Bounds.Y > hoverReply.Y && acc.Bounds.Y < hoverReply.Y+200 {
				if ink := turnShotInkDiff(h.tester, bg, acc.Bounds); ink != 0 {
					t.Fatalf("鼠标未移动仅滚动内容时，滚到鼠标下的复制按钮不应弹出，ink=%d", ink)
				}
				break
			}
		}
	}
	dumpShotIfSet(t, shotDir, "05-hover-still-while-scrolling-light", h.tester)
}

func turnShotInkDiff(tt *ui.Tester, bg any, r ui.Rect) int {
	img := tt.Image()
	cbg, ok := bg.(interface {
		RGBA() (uint32, uint32, uint32, uint32)
	})
	if !ok {
		return 0
	}
	br, bgc, bb, _ := cbg.RGBA()
	x0, y0 := max(0, int(r.X)), max(0, int(r.Y))
	x1, y1 := min(img.Bounds().Max.X, int(r.X+r.W)), min(img.Bounds().Max.Y, int(r.Y+r.H))
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			d := max(editStyleAbsInt(int(cr>>8)-int(br>>8)), editStyleAbsInt(int(cg>>8)-int(bgc>>8)), editStyleAbsInt(int(cb>>8)-int(bb>>8)))
			if d > 2 {
				n += d
			}
		}
	}
	return n
}

func findTimelineAccess(tt *ui.Tester, name string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Name == name && info.Bounds.X > 260 {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}
