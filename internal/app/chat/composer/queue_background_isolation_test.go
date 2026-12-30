package composer

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestComposerQueueStripHidesBackgroundNoticesAndPreservesHumanQueueOps(t *testing.T) {
	sv := &state.SessionView{
		Id:     "s-q-iso",
		Cancel: func() {},
		Queue: []session.QueueItem{
			{ID: "bg-1", Origin: "background", Text: `<background_job id="job-1" command="make check" status="exited">ok</background_job>`},
			{ID: "bg-2", Origin: "", Text: `<background_job id="job-2" command="go test" status="exited">ok</background_job>`},
			{ID: "bg-3", Origin: "", Delivery: &session.RecordDeliveryMeta{Kind: "bg_job", Summary: "job-3"}, Text: `<background_job id="job-3" command="npm build" status="exited">ok</background_job>`},
			{ID: "bg-4", Origin: "background", Text: `<background_monitor id="mon-1" command="tail -f">line</background_monitor>`},
		},
	}
	a := &state.App{
		CurrentID: "s-q-iso",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Views:     map[string]*state.SessionView{"s-q-iso": sv},
	}
	a.ReplaceModels([]pane.ComposerModel{{Id: "m1", Name: "Claude", Provider: "Anthropic", ContextTokens: 200000}})

	var promotedID, sentNowID, editedID, removedID, movedID string
	var movedDelta int
	v := newView(a, &Host{
		TurnQueueHost: TurnQueueHost{
			PromoteQueueItemToSteer: func(_ *state.SessionView, id string) { promotedID = id },
			SendQueueItemNow:        func(_ *state.SessionView, id string) { sentNowID = id },
			EditQueueItem:           func(_ *state.SessionView, id string) { editedID = id },
			RemoveQueueItem:         func(_ *state.SessionView, id string) { removedID = id },
			MoveQueueItem:           func(_ *state.SessionView, id string, delta int) { movedID, movedDelta = id, delta },
		},
	})
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-q-iso"
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Column().Style(s.Width(720), s.Background(p.Shell)).Children(func() {
			v.buildComposerFor(PersistentOptions{}, cp)
		})
	}, 760, 360)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 仅存在 4 条后台任务项时，用户「排队消息」卡片严禁出现，画面不得裸露任何 <background_job XML。
	m := locales.In("zh-Hans")
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, "<background_job") || strings.Contains(joined, "<background_monitor") || strings.Contains(joined, m.ChatQueueListLabel()) {
		t.Fatalf("后台系统通知绝不能进入人类排队消息卡片，实际文本=%q", joined)
	}

	// 2. 人类通过 ⌘/Ctrl+Enter 加入 2 条真实排队消息，卡片精确计数为 2，且仍完全隐藏 4 条后台项。
	sv.Queue = append(sv.Queue,
		session.QueueItem{ID: "u-1", Text: "第一条人类排队消息"},
		session.QueueItem{ID: "u-2", Text: "第二条人类排队消息"},
	)
	cp.EnsureComposer().ComposerSignals().BumpDraft()
	a.ViewSignal(sv.Id, sv).BumpQueue()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	joined = strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, "<background_job") {
		t.Fatalf("混有后台项时排队卡片严禁渲染后台 XML，实际文本=%q", joined)
	}
	if !tt.HasText("第一条人类排队消息") || !tt.HasText("第二条人类排队消息") {
		t.Fatalf("人类排队消息应正常渲染，texts=%q", tt.Texts())
	}
	wantHead := fmt.Sprintf("%s (%d)", m.ChatQueueListLabel(), 2)
	if _, ok := tt.AccessByRole(ui.RoleButton, wantHead); !ok {
		t.Fatalf("排队卡片标题计数应严格等于 2（不含 4 条后台项），want=%q access=%+v", wantHead, tt.AccessAll())
	}

	// 3. 验证拖拽排序（从第 1 条人类消息拖到第 2 条人类消息）准确触发 MoveQueueItem("u-1", +1)。
	r1, ok1 := tt.Find("第一条人类排队消息")
	r2, ok2 := tt.Find("第二条人类排队消息")
	if !ok1 || !ok2 {
		t.Fatalf("未找到两条人类排队消息边界：ok1=%v ok2=%v", ok1, ok2)
	}
	tt.Drag(r1.Center(), r2.Center())
	tt.Frame()
	if movedID != "u-1" || movedDelta != 1 {
		t.Fatalf("拖拽排序应精确映射到真实人类位移 delta=+1，got id=%q delta=%d", movedID, movedDelta)
	}

	// 4. 验证插话、立即发送、编辑与删除四项人类按钮全部正常触发。
	if err := tt.Click(m.QueuePromoteSteer()); err != nil {
		t.Fatalf("点击插话按钮失败: %v", err)
	}
	if promotedID != "u-1" {
		t.Fatalf("期望插话回调命中 u-1，got=%q", promotedID)
	}
	if err := tt.Click(m.ChatQueueSendNow()); err != nil {
		t.Fatalf("点击立即发送按钮失败: %v", err)
	}
	if sentNowID != "u-1" {
		t.Fatalf("期望立即发送回调命中 u-1，got=%q", sentNowID)
	}
	if err := tt.Click(m.ChatEditMessageLabel()); err != nil {
		t.Fatalf("点击编辑按钮失败: %v", err)
	}
	if editedID != "u-1" {
		t.Fatalf("期望编辑回调命中 u-1，got=%q", editedID)
	}
	if err := tt.Click(m.ChatQueueDeleteItem()); err != nil {
		t.Fatalf("点击删除按钮失败: %v", err)
	}
	if removedID != "u-1" {
		t.Fatalf("期望删除回调命中 u-1，got=%q", removedID)
	}
	assertCleanReactive(t, tt)
}
