// chat_action_row_parity_test.go 用于 A2 改动前后主对话像素比对（证明抽取共享操作行后主对话外观零变化）
// 以及测量 A3 主对话稳态下最后一条消息（含占位操作行）底边到输入框顶边的真实净距。
package shell

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	appearancehost "plume/internal/app/shell/hosts/appearance"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

const parityShotReply = "## 验收说明\n\n- 正文走主对话的 Markdown\n- 代码块带复制按钮\n\n```go\nfunc hello() string {\n\treturn \"partners\"\n}\n```\n"

func setupParityMainChat(t *testing.T, dark bool) (*harness, session.Summary, locales.Messages) {
	t.Helper()
	h := newHarness(t)
	m := locales.In("zh-Hans")
	if dark {
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
		h.tester.SetDark(true)
	}
	sess, err := h.app.RT.Data.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.Title = "对照会话"
	base := h.now().Add(-10 * time.Minute)
	v := &state.SessionView{
		Id: sess.ID,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请看看登录页在哪", Done: true, CreatedAt: base},
			{Id: 2, Seq: 1, Mine: false, Text: "登录页在 `internal/auth/login.go`，我顺便整理了入口。", Done: true, CreatedAt: base.Add(time.Second)},
			{Id: 3, Seq: 2, Mine: false, Text: "另外表单校验已经抽成纯函数。", Done: true, CreatedAt: base.Add(2 * time.Second)},
			{Id: 4, Seq: 3, Mine: true, Text: "好的，给出一段示例说明。", Done: true, CreatedAt: base.Add(3 * time.Second)},
			{Id: 5, Seq: 4, Mine: false, Text: parityShotReply, Done: true, CreatedAt: base.Add(4 * time.Second)},
		},
	}
	h.app.ReplaceSessionList([]session.Summary{sess})
	attachTestSessionView(&h.app.App, sess.ID, v)
	h.app.CommitActiveSession(sess.ID)
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	return h, sess, m
}

func TestMainChatActionRowPixelParity(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_A2_PARITY_DIR"))
	mode := strings.TrimSpace(os.Getenv("PLUME_A2_PARITY_MODE")) // "save-before" 或 "compare-after"
	if dir == "" || mode == "" {
		t.Skip("设置 PLUME_A2_PARITY_DIR 和 PLUME_A2_PARITY_MODE 运行像素比对")
	}
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, m := setupParityMainChat(t, tc.dark)
			check := func(tag string) {
				t.Helper()
				path := filepath.Join(dir, "a2-"+tag+"-"+tc.name+".png")
				cur := h.tester.Image()
				if mode == "save-before" {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					f, err := os.Create(path)
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					if err := png.Encode(f, cur); err != nil {
						t.Fatal(err)
					}
					return
				}
				f, err := os.Open(path)
				if err != nil {
					t.Fatalf("打开基线图 %s 失败: %v", path, err)
				}
				defer f.Close()
				base, err := png.Decode(f)
				if err != nil {
					t.Fatalf("解码基线图失败: %v", err)
				}
				if d := slotDiff(base, cur, cur.Bounds()); d != 0 {
					t.Fatalf("主对话 %s (%s) 改动前后存在像素差异: %d 像素", tag, tc.name, d)
				}
			}

			// 默认态（最新回复操作行占位隐藏）。
			check("main-default")
			if mode == "compare-after" {
				dumpMenuShot(t, dir, "a2-after-main-default-"+tc.name, h.tester)
			}

			// 悬停旧回复，操作行淡入完。
			if oldRect, ok := h.tester.Find("另外表单校验已经抽成纯函数。"); ok {
				h.tester.MoveTo(oldRect.Center())
				h.tester.Advance(300 * time.Millisecond)
				h.tester.Frame()
				check("main-reply-hover")
			} else {
				t.Fatalf("找不到旧回复文本: %q", h.tester.Texts())
			}

			// 悬停最新用户消息，时间和复制操作行淡入完。
			if userRect, ok := h.tester.Find("好的，给出一段示例说明。"); ok {
				h.tester.MoveTo(userRect.Center())
				h.tester.Advance(300 * time.Millisecond)
				h.tester.Frame()
				check("main-user-hover")
			} else {
				t.Fatalf("找不到用户消息文本: %q", h.tester.Texts())
			}

			// 额外记录主对话稳态底部净距（仅在 save-before 或手动打印时）。
			h.tester.MoveTo(ui.Point{X: 10, Y: 10})
			h.tester.Advance(300 * time.Millisecond)
			h.tester.Frame()
			comp := h.app.ActivePane().Composer.InputHandle.Bounds()
			dockH := h.app.ActivePane().EnsureComposerDockH().Peek()
			winH := float32(h.tester.Image().Bounds().Dy())
			if copyBtn, ok := findMainLastCopy(h.tester, m.CommonCopy()); ok {
				t.Logf("A3 主对话(%s) copy底边=%.2f dockTop=%.2f(dockH=%.2f,winH=%.0f) 净距=%.2f inputTop=%.2f", tc.name, copyBtn.Y+copyBtn.H, winH-dockH, dockH, winH, (winH-dockH)-(copyBtn.Y+copyBtn.H), comp.Y)
			}
		})
	}
}

func findMainLastCopy(tt *ui.Tester, label string) (ui.Rect, bool) {
	var best ui.Rect
	found := false
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == label {
			if !found || info.Bounds.Y > best.Y {
				best, found = info.Bounds, true
			}
		}
	}
	return best, found
}

// TestMainChatBottomGapMeasured 实测主对话在长消息流滚到底稳态下的净距（含占位操作行底边到输入框卡片顶边）。
func TestMainChatBottomGapMeasured(t *testing.T) {
	h := newHarness(t)
	m := locales.In("zh-Hans")
	sess, err := h.app.RT.Data.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	base := h.now().Add(-20 * time.Minute)
	var msgs []*statetranscript.ChatMessage
	for i := range 24 {
		mine := i%2 == 0
		text := "这是一条用于撑满滚动区的长消息内容，确保滚到底时测得的是稳态真实净距。"
		if i == 23 {
			text = "最后一条回复，下面有占位操作行。"
		}
		msgs = append(msgs, &statetranscript.ChatMessage{
			Id: i + 1, Seq: i, Mine: mine, Text: text, Done: true, CreatedAt: base.Add(time.Duration(i) * time.Second),
		})
	}
	h.app.ReplaceSessionList([]session.Summary{sess})
	attachTestSessionView(&h.app.App, sess.ID, &state.SessionView{Id: sess.ID, Messages: msgs})
	h.app.CommitActiveSession(sess.ID)
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	for range 20 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	scroll := h.app.TranscriptViewportFor(h.app.ActivePane(), h.app.Views[sess.ID]).ScrollState
	if scroll.MaxY() <= 0 {
		t.Fatalf("长对话应撑出滚动区：maxY=%.2f", scroll.MaxY())
	}
	scroll.ScrollTo(0, scroll.MaxY())
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	measure := func(label string) {
		t.Helper()
		cp := h.app.ActivePane()
		dockH := cp.EnsureComposerDockH().Peek()
		winH := float32(h.tester.Image().Bounds().Dy())
		dockTop := winH - dockH
		cardTop := cp.EnsureComposer().ComposerHandle.Bounds().Y
		copyBtn, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			t.Fatalf("%s 找不到最后一条复制按钮", label)
		}
		t.Logf("%s: copyBot=%.2f dockTop=%.2f cardTop=%.2f copy→dockTop=%.2f copy→cardTop=%.2f dockH=%.2f maxY=%.2f y=%.2f",
			label, copyBtn.Y+copyBtn.H, dockTop, cardTop, dockTop-(copyBtn.Y+copyBtn.H), cardTop-(copyBtn.Y+copyBtn.H), dockH, scroll.MaxY(), scroll.Y())
	}
	measure("standard-1280x760")

	// 窄窗
	h.tester.Resize(520, 760)
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	scroll.ScrollTo(0, scroll.MaxY())
	for range 8 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	measure("narrow-520x760")

	// 输入框换行变高
	h.tester.Resize(1280, 760)
	h.app.ActivePane().EnsureComposer().Input = "第一行\n第二行\n第三行\n第四行"
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	for range 15 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	scroll.ScrollTo(0, scroll.MaxY())
	for range 8 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	measure("multiline-input")
}
