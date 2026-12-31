// offer_answer_test.go 验证询问答复的投递：用户点出来的立即送达且不占自动开轮次数，记录里能认出已送达的答复。
package delivery

import (
	"strings"
	"testing"
	"time"
)

func answerItem(offerID, status string, byPerson bool) ReportItem {
	return ReportItem{
		ID: OfferAnswerReportID(offerID), SessionID: "p", Title: "写文档", Summary: "The person wants it here.",
		Kind: OfferAnswerKind, Status: status, Durable: true, ByPerson: byPerson,
	}
}

func TestPersonAnswerIsDeliveredAtOnceAndNotCountedAsAutomatic(t *testing.T) {
	wakes := 0
	coord, clk := newReportCoordinator(t, NewTaskLedger(), CollabHubCallbacks{OnWake: func(string, ReadyKind) { wakes++ }})
	hub := coord.Hub()
	hub.EnqueueReport(answerItem("expired", "expired", false))
	if wakes != 0 || hub.HasReadyFromPerson("p") {
		t.Fatal("没人在场的过期应和其他自动投递一样先等合并窗口")
	}
	hub.EnqueueReport(answerItem("picked", "offer_declined", true))
	if wakes != 1 || hub.ReadyCount("p") != 2 || !hub.HasReadyFromPerson("p") {
		t.Fatalf("用户点了以后应立即送达：wakes=%d ready=%d", wakes, hub.ReadyCount("p"))
	}
	clk.Advance(BackgroundCoalesceWindow)
	if wakes != 1 {
		t.Fatalf("合并窗口到期不应再唤醒一次：wakes=%d", wakes)
	}
	for i := range AutoWakeLimit + 1 {
		if _, ok := hub.Claim("p", ClaimWake, InboundPolicyModeParity, "auto"); !ok {
			t.Fatalf("第 %d 次用户操作不应被自动开轮上限拦下", i+1)
		}
		hub.EnqueueReport(answerItem("again"+string(rune('a'+i)), "offer_declined", true))
	}
}

func TestOfferAnswerRecordCarriesStatusAndLead(t *testing.T) {
	task := reportOf(finishedTask("mine", "p", 1))
	answer := answerItem("offer-1", "offer_accepted", true)
	alone := Batch{SessionID: "p", Items: []ReadyItem{{Kind: ReadyOther, Report: &answer}}}
	rec := alone.Record(false, time.UnixMilli(1))
	if rec.Delivery == nil || rec.Delivery.Kind != OfferAnswerKind || rec.Delivery.Summary != "写文档" || rec.Origin != "background" {
		t.Fatalf("单独送达时应标为询问答复：%+v", rec)
	}
	text := rec.Message.Text()
	if !strings.HasPrefix(text, OfferAnswerLead) || strings.Contains(text, DeliveredHeader) || !IsAutomatedText(text) {
		t.Fatalf("答复要有自己的抬头，且不能被当成用户输入：%q", text)
	}
	if !alone.WakeCause().IsHuman() {
		t.Fatalf("用户点出来的答复应按用户发起：%+v", alone.WakeCause())
	}

	mixed := Batch{SessionID: "p", Items: []ReadyItem{{Kind: ReadyOther, Report: &task}, {Kind: ReadyOther, Report: &answer}}}
	rec = mixed.Record(true, time.UnixMilli(1))
	if rec.Delivery.Kind != "subagent" || RecordOfferAnswers(rec)["offer-1"] != "offer_accepted" {
		t.Fatalf("和子智能体结果同批时两者都要留下：%+v answers=%v", rec.Delivery, RecordOfferAnswers(rec))
	}
	if got := recordInjectKeys(rec); len(got) != 2 {
		t.Fatalf("两条都应能在重启后认出来：%v", got)
	}
	if a, b := strings.Index(rec.Message.Text(), OfferAnswerLead), strings.Index(rec.Message.Text(), DeliveredHeader); a != 0 || b < a {
		t.Fatalf("用户的答复应排在最前：%q", rec.Message.Text())
	}
}
