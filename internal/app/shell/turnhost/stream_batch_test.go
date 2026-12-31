// stream_batch_test.go 验证单轮流式回调的后台零唤醒、切入前台立即冲刷与只读 bash 跳过磁盘刷新。
package turnhost

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
)

func TestTurnCallbacksCoalescesVisibleAndSilencesBackgroundStreams(t *testing.T) {
	queue := make(chan func(), 256)
	var dispatchCount atomic.Int32
	enqueue := func(fn func()) {
		dispatchCount.Add(1)
		queue <- fn
	}
	drain := func() {
		for {
			select {
			case fn := <-queue:
				fn()
			default:
				return
			}
		}
	}

	reply := &statetranscript.ChatMessage{Id: 1, StartedAt: time.Now()}
	reply.EnsureStream()
	cur := reply
	bgView := &state.SessionView{Id: "sess-bg", Messages: []*statetranscript.ChatMessage{reply}}
	activeView := &state.SessionView{Id: "sess-active"}
	app := &state.App{
		CurrentID: "sess-active",
		Views: map[string]*state.SessionView{
			"sess-active": activeView,
			"sess-bg":     bgView,
		},
	}

	cb, finishStream := BuildTurnCallbacks(CallbackDeps{
		App:                app,
		View:               bgView,
		CurReply:           &cur,
		SessionID:          "sess-bg",
		CoalesceInterval:   15 * time.Millisecond,
		InitialVisible:     false,
		Update:             enqueue,
		UpdateAndNotify:    enqueue,
		MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
		RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
	})
	// 消费构造期的 bindToViewOnUI 回调，建立后台不可见基线。
	drain()
	dispatchesBefore := dispatchCount.Load()

	for i := range 120 {
		cb.OnThinking(fmt.Sprintf("k%d ", i))
		cb.OnText(fmt.Sprintf("v%d ", i))
	}
	time.Sleep(40 * time.Millisecond)
	if got := dispatchCount.Load() - dispatchesBefore; got != 0 {
		t.Fatalf("后台不可见会话流式阶段应产生 0 次 UI 调度，实际=%d", got)
	}
	if reply.Text != "" {
		t.Fatalf("后台未切入前台前不应提前回写正文，got=%q", reply.Text)
	}

	// 切换至该会话并触发 SyncRunningStreamVisibility：应立即同步冲刷全部积压内容。
	app.CommitActiveSession("sess-bg")
	app.SyncRunningStreamVisibility()
	if !strings.HasPrefix(reply.Text, "v0 v1 ") || !strings.HasSuffix(reply.Text, "v119 ") {
		t.Fatalf("切入可见会话后未同步冲刷全部后台正文，len=%d", len(reply.Text))
	}
	if !strings.HasPrefix(reply.Thinking, "k0 k1 ") || !strings.HasSuffix(reply.Thinking, "k119 ") {
		t.Fatalf("切入可见会话后未同步冲刷全部后台思考，len=%d", len(reply.Thinking))
	}

	// 再切回另一会话后，后续增量再次保持 0 次 UI 调度，直到回合结束经 finishStream 保序冲刷。
	app.CommitActiveSession("sess-active")
	app.SyncRunningStreamVisibility()
	dispatchesAfterHide := dispatchCount.Load()
	cb.OnText("tail-part")
	time.Sleep(35 * time.Millisecond)
	if got := dispatchCount.Load() - dispatchesAfterHide; got != 0 {
		t.Fatalf("切回后台后不应再产生定时 UI 调度，实际=%d", got)
	}
	finished := false
	finishStream(func(applyTailOnUI func()) {
		enqueue(func() {
			applyTailOnUI()
			finished = true
		})
	})
	drain()
	if !finished || !strings.HasSuffix(reply.Text, "tail-part") {
		t.Fatalf("回合收尾 finishStream 未保序冲刷尾部增量：finished=%v text=%q", finished, reply.Text)
	}
}

func TestToolDoneSkipsDiskRefreshForReadOnlyBash(t *testing.T) {
	readOnly := prepareToolDone(
		llm.Content{ID: "c1", Name: "bash", Input: []byte(`{"command":"git status && ls -la"}`)},
		llm.Content{},
	)
	if readOnly.shouldRefreshDisk {
		t.Fatal("纯只读 bash 命令不应触发工作区磁盘刷新")
	}

	mutating := prepareToolDone(
		llm.Content{ID: "c2", Name: "bash", Input: []byte(`{"command":"touch newfile.txt"}`)},
		llm.Content{},
	)
	if !mutating.shouldRefreshDisk {
		t.Fatal("可能写盘的 bash 命令必须触发工作区磁盘刷新")
	}

	withDiff := prepareToolDone(
		llm.Content{ID: "c3", Name: "edit", Input: []byte(`{"path":"a.go"}`)},
		llm.Content{DiffPath: "a.go", DiffOld: "a\nb\n", DiffNew: "a\nc\nd\n"},
	)
	if !withDiff.shouldRefreshDisk || withDiff.diffAdded != 2 || withDiff.diffRemoved != 1 {
		t.Fatalf("edit 工具预计算结果异常: %+v", withDiff)
	}
}
