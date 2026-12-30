// delivery_test.go 验证对话流子智能体后台回报交付行 BuildDeliveryRow：
// 单条紧凑行、多条叠堆头像行、通用非子智能体回退行、<subagent_result> 解析、点击跳转及双语热切。
package subagentcards

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestSubagentDeliverySingleMultiGenericAndLocaleSwitch(t *testing.T) {
	var opened []OpenTaskReq
	host := Host{
		OpenTask: func(req OpenTaskReq) {
			opened = append(opened, req)
		},
	}

	singleSpec := DeliverySpec{
		DeliveryRowSnapshot: collabdata.DeliveryRowSnapshot{
			SessionID:     "sess-parent",
			SourceSession: "sess-child-1",
			DeliveryKind:  "subagent",
			Body:          "<subagent_result id=\"sa-1\" agent=\"explore\" status=\"done\">\nDescription: 扫描配置目录\nDone.\n</subagent_result>",
		},
		PaneID:     "main",
		MessageSeq: 10,
	}

	batchDetails, _ := json.Marshal(map[string]any{
		"reports": []collabdata.DeliveryEntry{
			{TaskID: "sa-2", SessionID: "sess-c2", Agent: "review", Description: "审阅接口", State: delivery.TaskDone},
			{TaskID: "sa-3", SessionID: "sess-c3", Agent: "verify", Description: "执行单测", State: delivery.TaskFailed},
		},
	})
	multiSpec := DeliverySpec{
		DeliveryRowSnapshot: collabdata.DeliveryRowSnapshot{
			SessionID:    "sess-parent",
			DeliveryKind: "subagent",
		},
		PaneID:     "main",
		Details:    batchDetails,
		MessageSeq: 11,
	}

	genericSpec := DeliverySpec{
		DeliveryRowSnapshot: collabdata.DeliveryRowSnapshot{
			SessionID:    "sess-parent",
			DeliveryKind: "peer",
			Summary:      "来自协作会话的常规回报",
		},
		PaneID:     "main",
		MessageSeq: 12,
	}

	palSig := ui.NewSignal(newSubagentCardPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildDeliveryRow(singleSpec, host)
		BuildDeliveryRow(multiSpec, host)
		BuildDeliveryRow(genericSpec, host)
	}, 720, 300)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	assertCleanSubagentCardReactive(t, tt)

	mZH := locales.In("zh-Hans")
	for _, want := range []string{
		mZH.SubagentsDeliveryFromOne("explore"),
		"扫描配置目录",
		mZH.SubagentsDeliveryFromMany(2),
		"@review · @verify",
		mZH.SubagentsDeliveryFailedCount(1),
		"来自协作会话的常规回报",
	} {
		if !tt.HasText(want) {
			t.Fatalf("中文渲染缺少期望文案 %q，实际=%v", want, tt.Texts())
		}
	}

	// 点击单条回报行应路由至对应子任务 sa-1 / sess-child-1。
	if err := tt.Click(mZH.SubagentsDeliveryFromOne("explore")); err != nil {
		t.Fatalf("点击单条交付行失败：%v", err)
	}
	tt.Frame()
	if len(opened) != 1 || opened[0].TaskID != "sa-1" || opened[0].ChildSessionID != "sess-child-1" {
		t.Fatalf("点击单条交付行路由异常：%+v", opened)
	}

	// 点击多条合并回报行应聚焦首条任务 sa-2。
	if err := tt.Click(mZH.SubagentsDeliveryFromMany(2)); err != nil {
		t.Fatalf("点击多条交付行失败：%v", err)
	}
	tt.Frame()
	if len(opened) != 2 || opened[1].TaskID != "sa-2" || opened[1].Agent != "review" {
		t.Fatalf("点击多条交付行路由异常：%+v", opened)
	}

	// 切换英文与暗色主题后无重建告警且文案正确切换。
	palSig.Set(newSubagentCardPalette(true))
	tt.SetLocale("en")
	tt.Frame()
	assertCleanSubagentCardReactive(t, tt)

	mEN := locales.In("en")
	joinedEN := strings.Join(tt.Texts(), " ")
	if !strings.Contains(joinedEN, mEN.SubagentsDeliveryFromOne("explore")) ||
		!strings.Contains(joinedEN, mEN.SubagentsDeliveryFromMany(2)) {
		t.Fatalf("切英文后交付行文案未切换：%q", joinedEN)
	}
}
