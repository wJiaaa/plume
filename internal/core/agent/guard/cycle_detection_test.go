// cycle_detection_test.go 验证 RepetitionWatch 双轨进度守卫：乒乓振荡拦截、报错动态噪声归一与正常多步编辑放行。
package guard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestRepetitionWatchDetectsPingPongCycleAcrossEdits(t *testing.T) {
	w := NewRepetitionWatch()
	editAB := json.RawMessage(`{"path":"a.go","old":"A","new":"B"}`)
	editBA := json.RawMessage(`{"path":"a.go","old":"B","new":"A"}`)
	testCmd := json.RawMessage(`{"command":"go test ./..."}`)

	var cycleNudgeCount int
	var stalled bool
	for round := 1; round <= CycleHaltRepeats; round++ {
		out1 := w.Record(fmt.Sprintf("e1-%d", round), "edit", "modify", editAB, "ok", nil, false)
		out2 := w.Record(fmt.Sprintf("t1-%d", round), "bash", "command", testCmd, fmt.Sprintf("FAIL 12:00:0%d 42ms pid=100%d", round, round), nil, true)
		out3 := w.Record(fmt.Sprintf("e2-%d", round), "edit", "modify", editBA, "ok", nil, false)
		out4 := w.Record(fmt.Sprintf("t2-%d", round), "bash", "command", testCmd, fmt.Sprintf("FAIL 12:00:1%d 99ms pid=200%d", round, round), nil, true)
		for _, out := range []RepeatOutcome{out1, out2, out3, out4} {
			if strings.Contains(out.Nudge, "tool sequence") {
				cycleNudgeCount++
			}
			if out.Stalled {
				stalled = true
			}
		}
	}
	if cycleNudgeCount != 1 {
		t.Fatalf("同一乒乓周期经移位归一化后应仅发送 1 次周期 Nudge，got=%d", cycleNudgeCount)
	}
	if !stalled {
		t.Fatal("乒乓循环达到阈值后必须触发 stalled")
	}
}

func TestRepetitionWatchAllowsAdvancingStatefulCycleAndResetsErrorOnSuccess(t *testing.T) {
	w := NewRepetitionWatch()
	emptyArg := json.RawMessage(`{}`)
	for i := 1; i <= CycleHaltRepeats+2; i++ {
		if out := w.Record(fmt.Sprintf("sc-%d", i), "browser_scroll", "action", emptyArg, fmt.Sprintf("viewport y=%d", i*400), nil, false); out.Stalled || out.Nudge != "" {
			t.Fatalf("参数相同但结果持续推进的第 %d 轮翻页不应误判停滞：%#v", i, out)
		}
		if out := w.Record(fmt.Sprintf("ss-%d", i), "browser_shot", "view", emptyArg, fmt.Sprintf("frame-%d", i), nil, false); out.Stalled || out.Nudge != "" {
			t.Fatalf("参数相同但截图推进的第 %d 轮不应误判停滞：%#v", i, out)
		}
	}

	// 同名同参报错 5 次后成功执行一次，应清零报错累计，后续再报 5 次不触发 RepeatHaltAt(10)。
	cmd := json.RawMessage(`{"command":"go test ./..."}`)
	for i := 1; i <= 5; i++ {
		w.Record(fmt.Sprintf("err1-%d", i), "bash", "command", cmd, "FAIL exit status 1", nil, true)
	}
	w.Record("ok-mid", "bash", "command", cmd, "PASS", nil, false)
	for i := 1; i <= 5; i++ {
		if out := w.Record(fmt.Sprintf("err2-%d", i), "bash", "command", cmd, "FAIL exit status 1", nil, true); out.Stalled {
			t.Fatalf("测试已恢复通过后不应累积旧子任务报错计数触发停滞（第 %d 次）：%#v", i, out)
		}
	}
}

func TestRepetitionWatchPreservesDistinctTmpProjectFiles(t *testing.T) {
	a := normalizeErrorFingerprintText("/tmp/proj/a.go:10: undefined: Foo")
	b := normalizeErrorFingerprintText("/tmp/proj/b.go:10: undefined: Foo")
	if a == b {
		t.Fatalf("/tmp/proj 下不同源码文件不应被折成同一报错指纹：%q", a)
	}
}

func TestRepetitionWatchNormalizesNoisyErrorsAcrossEdits(t *testing.T) {
	w := NewRepetitionWatch()
	cmd := json.RawMessage(`{"command":"go test ./pkg"}`)
	var nudged bool
	for i := 1; i <= RepeatNudgeAt; i++ {
		editArg := json.RawMessage(fmt.Sprintf(`{"path":"f%d.go","old":"x","new":"y"}`, i))
		w.Record(fmt.Sprintf("ed-%d", i), "edit", "modify", editArg, "ok", nil, false)
		errText := fmt.Sprintf("2026-12-30T10:00:0%dZ pid=%d failed in %dms at /tmp/build-%d/out.log: syntax error", i, 1000+i, 10+i, i)
		out := w.Record(fmt.Sprintf("sh-%d", i), "bash", "command", cmd, errText, nil, true)
		if out.Nudge != "" {
			nudged = true
		}
	}
	if !nudged {
		t.Fatal("穿插修改后反复报同一规范化错误应触发提醒")
	}
}

func TestRepetitionWatchAllowsLegitimateDistinctEditsWithPassingTests(t *testing.T) {
	w := NewRepetitionWatch()
	cmd := json.RawMessage(`{"command":"go test ./..."}`)
	for i := 1; i <= RepeatHaltAt+2; i++ {
		editArg := json.RawMessage(fmt.Sprintf(`{"path":"file_%d.go","old":"a","new":"b"}`, i))
		if out := w.Record(fmt.Sprintf("ed-%d", i), "edit", "modify", editArg, "ok", nil, false); out.Nudge != "" || out.Stalled {
			t.Fatalf("正常不同编辑第 %d 步不应误报：%#v", i, out)
		}
		if out := w.Record(fmt.Sprintf("ok-%d", i), "bash", "command", cmd, "PASS", nil, false); out.Nudge != "" || out.Stalled {
			t.Fatalf("正常编辑后测试通过第 %d 步不应误报：%#v", i, out)
		}
	}
}
