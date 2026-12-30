// text_repetition_live_flow_test.go 通过本地 OpenAI Chat 模拟服务与无头真实界面验证正文复读自动截停、短句前缀保留、重载一致与点击继续完整闭环。
package shell

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/llm/ops"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type mockChatPayload struct {
	Model    string `json:"model"`
	Tools    []any  `json:"tools"`
	Messages []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	} `json:"messages"`
}

func writeOpenAISSEChunk(w http.ResponseWriter, flusher http.Flusher, content, finishReason string) bool {
	delta := map[string]any{}
	if content != "" {
		delta["content"] = content
	}
	var fin any
	if finishReason != "" {
		fin = finishReason
	}
	payload, err := json.Marshal(map[string]any{
		"id":      "chatcmpl-text-loop",
		"object":  "chat.completion.chunk",
		"created": time.Now().Unix(),
		"model":   "grok-4.7",
		"choices": []map[string]any{{
			"index":         0,
			"delta":         delta,
			"finish_reason": fin,
		}},
	})
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func TestTextRepeatAutoStopAndContinueLiveFlow(t *testing.T) {
	t.Run("long_prefix", func(t *testing.T) {
		runTextRepeatLiveFlowCase(t,
			"开始整理三个文件的改动清单，先核对受影响模块与接口边界：\n",
			true,
		)
	})
	t.Run("short_sentences_prefix", func(t *testing.T) {
		runTextRepeatLiveFlowCase(t,
			"我先看一下代码。发现三处问题。第一处在登录页。第二处在设置页。第三处在导出。下面开始改。\n",
			false,
		)
	})
}

func runTextRepeatLiveFlowCase(t *testing.T, normalPrefix string, captureShots bool) {
	t.Helper()
	phrases := []string{
		"好。", "执行。", "写。", "调用。",
		"现在。", "并行。", "三个。", "开始写三个文件改动。",
	}
	const userPrompt = "请帮我修改三个文件并整理说明"
	const secondReply = "已继续完成三个文件的改动说明与验证清单。"

	var (
		mu                 sync.Mutex
		reqCount           int
		titleReqCount      int
		reqBodies          [][]byte
		firstThreeRepeat   []string
		repeatSegmentsSent int
		repeatElapsed      time.Duration
		disconnectDelay    time.Duration
		firstHitRecorded   bool
		hitEstimateAt      time.Time
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}

		// 首条消息会并行触发自动起标题请求（调用无 tools 的 Stream）；主对话请求始终携带 tools 或多轮消息。
		var parsed mockChatPayload
		_ = json.Unmarshal(body, &parsed)
		isMainChat := len(parsed.Tools) > 0 || len(parsed.Messages) > 2
		if !isMainChat {
			mu.Lock()
			titleReqCount++
			mu.Unlock()
			_ = writeOpenAISSEChunk(w, flusher, "三文件改动说明", "")
			_ = writeOpenAISSEChunk(w, flusher, "", "stop")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}

		mu.Lock()
		reqCount++
		turnNo := reqCount
		reqBodies = append(reqBodies, body)
		mu.Unlock()

		if turnNo == 1 {
			if !writeOpenAISSEChunk(w, flusher, normalPrefix, "") {
				return
			}
			rng := rand.New(rand.NewSource(42))
			repeatStart := time.Now()
			sent := 0
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for sent < 2000 {
				select {
				case <-r.Context().Done():
					mu.Lock()
					repeatSegmentsSent = sent
					repeatElapsed = time.Since(repeatStart)
					if firstHitRecorded {
						disconnectDelay = time.Since(hitEstimateAt)
					}
					mu.Unlock()
					return
				case <-ticker.C:
					phrase := phrases[rng.Intn(len(phrases))]
					if sent < 3 {
						mu.Lock()
						firstThreeRepeat = append(firstThreeRepeat, phrase)
						mu.Unlock()
					}
					if !writeOpenAISSEChunk(w, flusher, phrase+"\n", "") {
						mu.Lock()
						repeatSegmentsSent = sent
						repeatElapsed = time.Since(repeatStart)
						if firstHitRecorded {
							disconnectDelay = time.Since(hitEstimateAt)
						}
						mu.Unlock()
						return
					}
					sent++
					if sent == 400 && !firstHitRecorded {
						firstHitRecorded = true
						hitEstimateAt = time.Now()
					}
				}
			}
			mu.Lock()
			repeatSegmentsSent = sent
			repeatElapsed = time.Since(repeatStart)
			mu.Unlock()
			return
		}

		_ = writeOpenAISSEChunk(w, flusher, secondReply, "")
		_ = writeOpenAISSEChunk(w, flusher, "", "stop")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	h := newHarness(t)
	h.app.Prefs.SetTheme("light")
	h.app.Prefs.SetReduceMotion("on")
	h.app.NewProviderModel = func(cm pane.ComposerModel) agent.Model {
		return ops.NewProviderClient(llm.ProviderConfig{
			ID:      "mock-openai",
			API:     llm.APIOpenAIChat,
			BaseURL: srv.URL,
			APIKey:  "test-key",
		}, "grok-4.7", 4096, srv.Client())
	}
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	chatmodelmenu.ChooseModel(&h.app.App, &h.app.chat.modelmenu, 0)
	h.tester.Frame()

	// ① 发一条消息，模拟服务先回正常正文再无限输出 1.1 复读内容。
	h.sendByEnter(userPrompt)

	// ② 等待自动停下，核对停止原因、界面提示文案和「继续」按钮。
	h.applyUntil("正文复读自动停下", func() bool {
		v := h.app.CurrentView()
		return v != nil && v.Cancel == nil && v.LastStop != nil
	})
	h.settle()

	view := h.app.CurrentView()
	if view == nil {
		t.Fatal("当前会话视图为空")
	}
	if view.LastStop == nil || view.LastStop.Reason != session.StopReasonStalled {
		t.Fatalf("停止原因应为 stalled，got=%+v", view.LastStop)
	}
	wantNotice := locales.LoopTextRepeated()
	if view.LastStop.Error != wantNotice {
		t.Fatalf("停机提示应为 %q，got=%q", wantNotice, view.LastStop.Error)
	}
	if !h.tester.HasText(wantNotice) {
		t.Fatalf("真实界面未显示复读提示 %q，texts=%q", wantNotice, h.tester.Texts())
	}
	if _, ok := h.tester.Find("继续"); !ok {
		t.Fatalf("真实界面未显示「继续」按钮，texts=%q", h.tester.Texts())
	}
	if len(view.Messages) < 2 {
		t.Fatalf("消息数量不足，got=%d", len(view.Messages))
	}

	mu.Lock()
	gotFirstThree := append([]string(nil), firstThreeRepeat...)
	gotSent := repeatSegmentsSent
	gotElapsed := repeatElapsed
	gotDisconnect := disconnectDelay
	mu.Unlock()

	if len(gotFirstThree) != 3 {
		t.Fatalf("应记录前 3 段复读，got=%v", gotFirstThree)
	}
	wantTruncated := normalPrefix + gotFirstThree[0] + "\n" + gotFirstThree[1] + "\n" + gotFirstThree[2]
	stoppedText := view.Messages[len(view.Messages)-1].Text
	if stoppedText != wantTruncated {
		t.Fatalf("刚停下时界面正文应逐字节保留前缀并恰留 3 段复读：\ngot =%q\nwant=%q", stoppedText, wantTruncated)
	}

	t.Logf("LIVE_METRICS repeat_segments_sent=%d repeat_elapsed_ms=%d disconnect_after_400_ms=%d truncated_bytes=%d",
		gotSent, gotElapsed.Milliseconds(), gotDisconnect.Milliseconds(), len(stoppedText))
	if gotSent == 0 || gotSent > 600 {
		t.Fatalf("服务端发出的复读段数应在 (0, 600] 区间，got=%d", gotSent)
	}
	if gotDisconnect > time.Second {
		t.Fatalf("命中复读后连接断开耗时超过 1 秒：got=%v", gotDisconnect)
	}

	// 可选导出浅色与深色两张「自动停下后的消息（提示+继续）」无头截图供核验。
	if captureShots {
		if shotDir := os.Getenv("PLUME_TEXT_LOOP_SHOTS_DIR"); shotDir != "" {
			h.settle()
			saveTesterPNG(t, shotDir, "text-loop-stopped-light.png", h.tester)

			h.app.Prefs.SetTheme("dark")
			h.tester.SetDark(true)
			h.notifyAll()
			h.settle()
			saveTesterPNG(t, shotDir, "text-loop-stopped-dark.png", h.tester)

			h.app.Prefs.SetTheme("light")
			h.tester.SetDark(false)
			h.notifyAll()
			h.settle()
		}
	}

	// ③ 重新加载会话，核对落盘正文与刚停下时界面完全一致。
	sid := view.Id
	delete(h.app.Views, sid)
	h.app.sessions.ShowSession(sid)
	h.applyUntil("重新加载会话完成", func() bool {
		v := h.app.Views[sid]
		return v != nil && !v.Loading && len(v.Messages) >= 2
	})
	h.settle()

	reloaded := h.app.Views[sid]
	reloadedText := reloaded.Messages[len(reloaded.Messages)-1].Text
	if reloadedText != stoppedText {
		t.Fatalf("重开会话正文与刚停下时不一致：\nreloaded=%q\nstopped =%q", reloadedText, stoppedText)
	}
	if reloaded.LastStop == nil || reloaded.LastStop.Reason != session.StopReasonStalled || reloaded.LastStop.Error != wantNotice {
		t.Fatalf("重开会话停机原因与提示未保持一致：got=%+v", reloaded.LastStop)
	}
	if !h.tester.HasText(wantNotice) {
		t.Fatalf("重开会话界面未显示复读提示 %q", wantNotice)
	}

	// ④ 点击真实「继续」按钮，第二次请求正常回答并正常收尾。
	if err := h.tester.Click("继续"); err != nil {
		t.Fatalf("点击界面「继续」按钮失败：%v", err)
	}
	h.applyUntil("点击继续后第二轮正常完成", func() bool {
		v := h.app.Views[sid]
		return v != nil && v.Cancel == nil && len(v.Messages) >= 3 && v.Messages[len(v.Messages)-1].Done
	})
	h.settle()

	finalView := h.app.Views[sid]
	if finalView.LastStop != nil {
		t.Fatalf("第二轮正常完成后 LastStop 应清空，got=%+v", finalView.LastStop)
	}
	if !h.tester.HasText(secondReply) {
		t.Fatalf("第二轮正常回答未呈现在界面上，texts=%q", h.tester.Texts())
	}

	// ⑤ 核对服务端记录：共 2 次请求（无自动重试），第 2 次请求历史中只含截短正文、无成片复读。
	mu.Lock()
	gotReqCount := reqCount
	gotTitleCount := titleReqCount
	var req2Raw []byte
	if len(reqBodies) >= 2 {
		req2Raw = reqBodies[1]
	}
	mu.Unlock()
	if gotReqCount != 2 {
		t.Fatalf("服务端应恰好收到 2 次请求（不自动重试），got=%d", gotReqCount)
	}
	var req2 mockChatPayload
	if err := json.Unmarshal(req2Raw, &req2); err != nil {
		t.Fatalf("解析第 2 次请求体失败：%v", err)
	}
	var assistantHistory string
	for _, m := range req2.Messages {
		if m.Role == "assistant" {
			if s, ok := m.Content.(string); ok {
				assistantHistory = s
			}
		}
	}
	if assistantHistory != stoppedText {
		t.Fatalf("第 2 次请求历史中的助手正文应与截短后正文一致：\ngot =%q\nwant=%q", assistantHistory, stoppedText)
	}
	t.Logf("LIVE_METRICS req_count=%d title_req_count=%d req2_assistant_bytes=%d req2_body_bytes=%d",
		gotReqCount, gotTitleCount, len(assistantHistory), len(req2Raw))
}
