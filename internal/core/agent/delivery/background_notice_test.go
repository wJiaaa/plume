package delivery

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBusBackgroundNoticeDedupCoalesceRetractAndDrain(t *testing.T) {
	bus := NewBus()
	bus.SetBackgroundCoalesceWindow(25 * time.Millisecond)

	var mu sync.Mutex
	var flushed []string
	flushCh := make(chan string, 4)
	bus.SetBackgroundFlushHook(func(sid string) {
		mu.Lock()
		flushed = append(flushed, sid)
		mu.Unlock()
		select {
		case flushCh <- sid:
		default:
		}
	})

	// 1. 同一窗口内推送 4 条后台任务（其中 job-1 重复推送幂等去重）+ 撤回 job-2。
	bus.PushBackgroundNotice(SystemNotice{SessionID: "s1", SourceID: "job-1", Payload: `<background_job id="job-1" command="echo 1" status="exited">v1</background_job>`})
	bus.PushBackgroundNotice(SystemNotice{SessionID: "s1", SourceID: "job-1", Payload: `<background_job id="job-1" command="echo 1" status="exited">v2</background_job>`})
	bus.PushBackgroundNotice(SystemNotice{SessionID: "s1", SourceID: "job-2", Payload: `<background_job id="job-2" command="echo 2" status="exited">drop</background_job>`})
	bus.PushBackgroundNotice(SystemNotice{SessionID: "s1", SourceID: "job-3", Payload: `<background_job id="job-3" command="echo 3" status="exited">ok3</background_job>`})
	bus.PushBackgroundNotice(SystemNotice{SessionID: "s1", SourceID: "job-4", Payload: `<background_job id="job-4" command="echo 4" status="exited">ok4</background_job>`})

	if !bus.RetractBackgroundNotice("s1", "job-2") {
		t.Fatal("应成功撤回窗口内的 job-2")
	}
	// 撤回后乱序补发同 job-2 也必须被忽略防复活。
	bus.PushBackgroundNotice(SystemNotice{SessionID: "s1", SourceID: "job-2", Payload: `<background_job id="job-2" command="echo 2" status="exited">late</background_job>`})

	if got := bus.PendingBackgroundNoticeCount("s1"); got != 3 {
		t.Fatalf("去重并撤回 job-2 后待消费计数应为 3，got=%d", got)
	}

	select {
	case sid := <-flushCh:
		if sid != "s1" {
			t.Fatalf("unexpected flushed session %q", sid)
		}
	case <-time.After(time.Second):
		t.Fatal("聚合窗口到期应触发一次 onBgFlush")
	}

	drained := bus.DrainBackgroundNotices("s1")
	if len(drained) != 3 {
		t.Fatalf("DrainBackgroundNotices 应返回 3 条通知，got=%d (%+v)", len(drained), drained)
	}
	if !strings.Contains(drained[0].Payload, "v2") {
		t.Fatalf("同 sourceID 幂等去重应保留最新载荷 v2，got=%q", drained[0].Payload)
	}
	for _, n := range drained {
		if n.SourceID == "job-2" {
			t.Fatalf("已撤回的 job-2 不应出现在 Drain 结果中：%+v", drained)
		}
	}
	body, meta := FormatSystemNoticesBatch(drained)
	if meta == nil || meta.Kind != "bg_job" || !strings.Contains(body, DeliveredHeader) || strings.Contains(body, "job-2") {
		t.Fatalf("批量格式化结果异常：meta=%+v body=%q", meta, body)
	}

	// 2. 窗口未到期前直接 Drain（模拟 step boundary 消费）应立即取出并停掉定时器，不误触发 onBgFlush。
	bus.SetBackgroundCoalesceWindow(120 * time.Millisecond)
	bus.PushBackgroundNotice(SystemNotice{SessionID: "s2", Payload: `<background_job id="job-9" command="make test" status="exited">pass</background_job>`})
	gotEarly := bus.DrainBackgroundNotices("s2")
	if len(gotEarly) != 1 || gotEarly[0].SourceID != "job-9" || gotEarly[0].Kind != "bg_job" {
		t.Fatalf("步骤边界提前 Drain 应自动提取 sourceID=job-9 与 kind=bg_job，got=%+v", gotEarly)
	}
	select {
	case sid := <-flushCh:
		if sid == "s2" {
			t.Fatal("已提前 Drain 的 s2 不应再次触发 onBgFlush")
		}
	case <-time.After(180 * time.Millisecond):
	}
}

func TestIsAutomatedTextPrefixes(t *testing.T) {
	automated := []string{
		DeliveredHeader + "\n- task done",
		PeerLetterLead + "\nFrom Alpha:\nhi",
		SpawnedReportHead + "\n<session-report title=\"t\" status=\"done\">\nok\n</session-report>",
		`<session-report title="t" status="done">ok</session-report>`,
		`<background_job id="j1" status="exited">done</background_job>`,
		`<background_monitor id="m1" status="fired">hit</background_monitor>`,
		`<scheduled_wakeup id="w1">tick</scheduled_wakeup>`,
	}
	for _, text := range automated {
		if !IsAutomatedText(text) {
			t.Fatalf("IsAutomatedText 应识别自动化投递前缀：%q", text)
		}
	}

	human := []string{
		"",
		"请帮我修一下构建报错",
		`我在日志里看到了 <background_job id="j1">，这是什么意思？`,
		`引述一下 ` + PeerLetterLead,
	}
	for _, text := range human {
		if IsAutomatedText(text) {
			t.Fatalf("IsAutomatedText 不得误判普通人类输入：%q", text)
		}
	}
}

func TestBackgroundTagHelpers(t *testing.T) {
	raw := `<background_job id="j1" command="echo \"hi\""></background_job><scheduled_wakeup id="w1"></scheduled_wakeup>`
	if !ContainsBackgroundSystemTag(raw) || CountBackgroundSystemTags(raw) != 2 {
		t.Fatalf("标签计数异常：contains=%v count=%d", ContainsBackgroundSystemTag(raw), CountBackgroundSystemTags(raw))
	}
	if got := ExtractQuotedAttr(`id="j1" command="echo \"hi\""`, "command"); got != `echo "hi"` {
		t.Fatalf("ExtractQuotedAttr 转义解析异常：got=%q", got)
	}
}
