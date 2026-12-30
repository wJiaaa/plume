// running_metrics_cache_test.go 验证运行指标隐藏判定、原地速率样本裁剪与快照等值比较语义。
package running

import (
	statetranscript "plume/internal/app/state/interaction/transcript"
	"strings"
	"testing"
	"time"

	"plume/internal/app/state/anim"
)

func TestRunningMetricsAndSnapEqualSemantics(t *testing.T) {
	// 1. RunningRowShouldHide 覆盖空白、换行、150 字阈值与跨步工具存在性。
	toolStep := &statetranscript.ChatMessage{Id: 1, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "t1", Name: "read", Done: true}}}
	shortReply := &statetranscript.ChatMessage{Id: 2, Text: strings.Repeat("文", runningAnswerChars)}
	if RunningRowShouldHide([]*statetranscript.ChatMessage{toolStep, shortReply}, shortReply) {
		t.Fatal("前置步骤存在工具且当前单行正文未超过 150 字时不应隐藏运行行")
	}
	if !RunningRowShouldHide([]*statetranscript.ChatMessage{shortReply}, shortReply) {
		t.Fatal("首步无工具且已有非空正文时应隐藏运行行")
	}
	longReply := &statetranscript.ChatMessage{Id: 3, Text: strings.Repeat("文", runningAnswerChars+1)}
	if !RunningRowShouldHide([]*statetranscript.ChatMessage{toolStep, longReply}, longReply) {
		t.Fatal("正文超过 150 字时应隐藏运行行")
	}
	multiline := &statetranscript.ChatMessage{Id: 4, Text: "  line1\nline2  "}
	if !RunningRowShouldHide([]*statetranscript.ChatMessage{toolStep, multiline}, multiline) {
		t.Fatal("去首尾空白后含换行时应隐藏运行行")
	}
	paddedSingle := &statetranscript.ChatMessage{Id: 5, Text: "\n\n  short  \n"}
	if RunningRowShouldHide([]*statetranscript.ChatMessage{toolStep, paddedSingle}, paddedSingle) {
		t.Fatal("仅首尾空白含换行时不应误判为多行正文")
	}

	// 2. runningViewSnapEqual 在隐藏态忽略无关变化，在运行态按展示精度精确比较。
	a := runningViewSnap{mode: 1, turnKey: 7, nextWake: 2 * time.Second}
	b := runningViewSnap{mode: 1, turnKey: 7, nextWake: 1200 * time.Millisecond}
	if !runningViewSnapEqual(a, b) {
		t.Fatal("隐藏态仅 nextWake 变化时快照应判等")
	}
	now := time.Unix(1_700_000_000, 0)
	arr := anim.AppendTextArrival(nil, now, 20)
	r1 := runningViewSnap{
		mode: 2, turnKey: 7, waitStyle: "brand", mood: "breathing",
		factKey: "idle", idleText: "Thinking…", tokens: 42,
		showRate: true, liveRate: 12.34,
		showTrace: true, arrivals: arr,
		elapsed: 5200 * time.Millisecond,
	}
	r2 := r1
	r2.elapsed = 5800 * time.Millisecond
	r2.liveRate = 12.31
	if !runningViewSnapEqual(r1, r2) {
		t.Fatal("同整秒且保留一位小数速率相同时应判等")
	}
	r3 := r1
	r3.elapsed = 6100 * time.Millisecond
	if runningViewSnapEqual(r1, r3) {
		t.Fatal("整秒递增时快照不得判等")
	}
	r4 := r1
	r4.liveRate = 12.5
	if runningViewSnapEqual(r1, r4) {
		t.Fatal("速率保留一位小数变化时快照不得判等")
	}
	r5 := r1
	r5.arrivals = anim.AppendTextArrival(arr, now.Add(200*time.Millisecond), 30)
	if runningViewSnapEqual(r1, r5) {
		t.Fatal("showTrace 开启且 arrivals 变化时快照不得判等")
	}
}

func TestPushRateSampleInPlaceCompaction(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	var samples []statetranscript.RateSample
	for i := range 600 {
		samples = PushRateSample(samples, t0.Add(time.Duration(i)*50*time.Millisecond), (i+1)*10)
	}
	if len(samples) < 2 || len(samples) > 100 {
		t.Fatalf("4s 滑动窗口内样本数异常：%d", len(samples))
	}
	if cap(samples) > maxRateSampleCap {
		t.Fatalf("原地压缩后切片容量应保持有界：cap=%d max=%d", cap(samples), maxRateSampleCap)
	}
	if !rateTrustworthy(samples) {
		t.Fatalf("持续输出后速率样本应可信：len=%d rate=%.2f", len(samples), rateFrom(samples))
	}
}
