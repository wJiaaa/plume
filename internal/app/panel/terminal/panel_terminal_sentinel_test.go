// panel_terminal_sentinel_test.go 验证终端在哨兵热轮询时跳过全量 scrollback 导出，并在换行、上滚与退出边界正确回退。
package terminal

import (
	"context"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	mygoterm "github.com/egoist/mygo/plugins/terminal"

	"plume/internal/core/agent/runtime/bgjobs"
)

func (f *fakePTYTerm) CursorRow() (int, bool) {
	vp := f.Viewport()
	return max(0, vp.Total-1), vp.Alt
}

func (f *fakePTYTerm) Viewport() mygoterm.Viewport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.vp
}

func (f *fakePTYTerm) RowText(y int) string {
	f.rowTextCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if y < 0 || y >= len(f.rows) {
		return ""
	}
	row := f.rows[y]
	return row + strings.Repeat(" ", max(0, f.vp.Cols-len(row)))
}

func (f *fakePTYTerm) SetViewportRows(vp mygoterm.Viewport, rows []string) {
	f.mu.Lock()
	f.vp = vp
	f.rows = append([]string(nil), rows...)
	f.mu.Unlock()
}

func TestExecutorViewportSentinelSkipsFullDumpOnHotTicks(t *testing.T) {
	if _, ok := reflect.TypeFor[ptyTerm]().MethodByName("History"); ok {
		t.Fatal("哨兵读取契约不得要求额外导出 History")
	}
	t.Run("bottom viewport hit never dumps history or full text", func(t *testing.T) {
		var term *fakePTYTerm
		exec := NewExecutorWithOptions(nil, ExecutorOptions{
			PollInterval:  10 * time.Millisecond,
			DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
			CreateTerm: func(dir string, extraEnv map[string]string) (ptyTerm, error) {
				term = newFakePTYTerm(dir, extraEnv)
				return term, nil
			},
		})
		res, err := exec.Run(context.Background(), bgjobs.TerminalRunOptions{
			SessionID:   "s-vp-hot",
			CWD:         "/repo",
			Command:     "echo ok",
			WaitForExit: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		sent := <-term.onSendCh
		m := sentinelTokenRe.FindStringSubmatch(sent)
		if len(m) != 2 {
			t.Fatalf("未发现哨兵 token：%q", sent)
		}
		token := m[1]
		term.SetViewportRows(
			mygoterm.Viewport{Rows: 6, Cols: 80, Total: 200, AtBottom: true},
			[]string{"line 1", "line 2", "line 3", "__PLUME_EXIT_" + token + "__:13", "$ ", ""},
		)
		select {
		case exitRes := <-res.Completion:
			if !exitRes.HasCode || exitRes.ExitCode != 13 {
				t.Fatalf("视口热扫退出码异常：%+v", exitRes)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("等待视口热扫哨兵超时")
		}
		if term.textCalls.Load() != 0 {
			t.Fatalf("视口直接命中时不应导出全量 Text()，实际调用 %d 次", term.textCalls.Load())
		}
		if term.rowTextCalls.Load() == 0 {
			t.Fatal("期望通过 RowText 扫描可见视口行")
		}
	})

	t.Run("narrow wrapped sentinel matches across adjacent viewport rows", func(t *testing.T) {
		var term *fakePTYTerm
		exec := NewExecutorWithOptions(nil, ExecutorOptions{
			PollInterval:  10 * time.Millisecond,
			DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
			CreateTerm: func(dir string, extraEnv map[string]string) (ptyTerm, error) {
				term = newFakePTYTerm(dir, extraEnv)
				return term, nil
			},
		})
		res, err := exec.Run(context.Background(), bgjobs.TerminalRunOptions{
			SessionID:   "s-vp-wrap",
			CWD:         "/repo",
			Command:     "echo wrap",
			WaitForExit: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		sent := <-term.onSendCh
		token := sentinelTokenRe.FindStringSubmatch(sent)[1]
		fullLine := "__PLUME_EXIT_" + token + "__:9"
		term.SetViewportRows(
			mygoterm.Viewport{Rows: 5, Cols: 24, Total: 5, AtBottom: true},
			[]string{"", "", fullLine[:24], fullLine[24:], "$ "},
		)
		select {
		case exitRes := <-res.Completion:
			if !exitRes.HasCode || exitRes.ExitCode != 9 {
				t.Fatalf("窄视口折行哨兵解析异常：%+v", exitRes)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("等待窄视口折行哨兵超时")
		}
		if term.textCalls.Load() != 0 {
			t.Fatalf("窄视口折行命中不应回退全量导出：text=%d", term.textCalls.Load())
		}
	})

	t.Run("natural exit reads final Text", func(t *testing.T) {
		var term *fakePTYTerm
		exec := NewExecutorWithOptions(nil, ExecutorOptions{
			PollInterval:  200 * time.Millisecond,
			DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
			CreateTerm: func(dir string, extraEnv map[string]string) (ptyTerm, error) {
				term = newFakePTYTerm(dir, extraEnv)
				return term, nil
			},
		})
		res, err := exec.Run(context.Background(), bgjobs.TerminalRunOptions{
			SessionID:   "s-vp-done",
			CWD:         "/repo",
			Command:     "exit 5",
			WaitForExit: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		sent := <-term.onSendCh
		token := sentinelTokenRe.FindStringSubmatch(sent)[1]
		term.SetViewportRows(
			mygoterm.Viewport{Rows: 4, Cols: 80, Total: 100, AtBottom: false},
			[]string{"old1", "old2", "old3", "old4"},
		)
		term.AppendOutput(strings.Repeat("log\n", 10) + "__PLUME_EXIT_" + token + "__:5")
		term.finish()
		select {
		case exitRes := <-res.Completion:
			if !exitRes.HasCode || exitRes.ExitCode != 5 {
				t.Fatalf("自然退出时 Text() 回退解析异常：%+v", exitRes)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("等待自然退出回退哨兵超时")
		}
		if got := term.textCalls.Load(); got != 1 {
			t.Fatalf("自然退出时应读取一次 Text()，实际 %d 次", got)
		}
	})
}

func TestExecutorSentinelLogicalLines(t *testing.T) {
	token := strings.Repeat("a", 24)
	needle := "__PLUME_EXIT_" + token + "__:"
	for _, tc := range []struct {
		name   string
		cols   int
		output string
		want   int
	}{
		{"宽屏", 80, "127\r\n", 127},
		{"退出码折行", 41, "127\r\n", 127},
		{"负号后折行", 41, "-127\r\n", -127},
		{"负数折行", 42, "-127\r\n", -127},
		{"硬换行后另起数字", 41, "1\r\n27\r\n", 1},
		{"前缀折行", 24, "127\r\n", 127},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, peer := net.Pipe()
			defer peer.Close()
			term, err := mygoterm.New(mygoterm.Options{Conn: conn})
			if err != nil {
				t.Fatal(err)
			}
			defer term.Close()
			term.Resize(tc.cols, 6)
			term.Feed([]byte(needle + tc.output[:1]))
			if code, ok, _ := checkViewportExitSentinel(term, token, needle); ok {
				t.Errorf("未完成的片段被识别为退出码 %d", code)
			}
			if code, ok := checkFullExitSentinel(term, token, needle); ok {
				t.Errorf("全量读取误报未完成的退出码 %d", code)
			}
			term.Feed([]byte(tc.output[1:]))
			if code, ok, _ := checkViewportExitSentinel(term, token, needle); !ok || code != tc.want {
				t.Fatalf("%d 列退出码 = (%d, %t)，期望 %d", tc.cols, code, ok, tc.want)
			}
		})
	}
}

func TestExecutorSentinelReadsAndCallback(t *testing.T) {
	token := strings.Repeat("a", 24)
	needle := "__PLUME_EXIT_" + token + "__:"
	for _, tc := range []struct {
		name   string
		vp     mygoterm.Viewport
		rows   []string
		closed bool
	}{
		{"行末歧义", mygoterm.Viewport{Rows: 3, Cols: 41, Total: 3, AtBottom: true}, []string{needle + "1", "27", ""}, false},
		{"备用屏幕", mygoterm.Viewport{Rows: 2, Cols: 80, Total: 2, AtBottom: true, Alt: true}, []string{needle + "1", ""}, false},
		{"关闭后不可读", mygoterm.Viewport{}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := newFakePTYTerm("", nil)
			term.SetViewportRows(tc.vp, tc.rows)
			term.AppendOutput(needle + "127\n")
			poll := time.Second
			want := 127
			if tc.closed {
				if err := term.Close(); err != nil {
					t.Fatal(err)
				}
				poll = defaultExitPollInterval
				want = -1
			}
			exec := NewExecutorWithOptions(nil, ExecutorOptions{PollInterval: poll})
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			out := make(chan bgjobs.TerminalExitResult, 1)
			var callbacks []int
			exec.watchExitSentinel(ctx, &managedTermTab{term: term}, token, func(_ string, code int) {
				callbacks = append(callbacks, code)
			}, out)
			result := <-out
			if result.Err != nil || result.HasCode == tc.closed || result.HasCode && result.ExitCode != want {
				t.Fatalf("哨兵退出结果异常 %+v", result)
			}
			if len(callbacks) != 1 || callbacks[0] != want {
				t.Fatalf("回调应仅一次并返回 %d，实际 %v", want, callbacks)
			}
			if got := term.textCalls.Load(); got != 1 {
				t.Fatalf("应读取一次 Text()，实际 %d 次", got)
			}
			if tc.vp.Alt && term.rowTextCalls.Load() != 0 {
				t.Fatal("备用屏幕不应读取视口行")
			}
		})
	}
}

func TestExecutorScrolledSentinel(t *testing.T) {
	token := strings.Repeat("a", 24)
	needle := "__PLUME_EXIT_" + token + "__:"
	for _, cols := range []int{41, 24, 80, 18} {
		conn, peer := net.Pipe()
		defer peer.Close()
		term, err := mygoterm.New(mygoterm.Options{Conn: conn})
		if err != nil {
			t.Fatal(err)
		}
		defer term.Close()
		term.Resize(cols, 6)
		term.Feed([]byte(strings.Repeat("line\r\n", 18)))
		term.ScrollToRow(0)
		term.Feed([]byte(needle + "1"))
		if code, ok := checkFullExitSentinel(term, token, needle); ok {
			t.Errorf("%d 列上滚时误识别未完成片段 %d", cols, code)
		}
		term.Feed([]byte("27\r\n"))
		vp := term.Viewport()
		if vp.Top != 0 || vp.AtBottom {
			t.Fatalf("%d 列未保持上滚位置 %+v", cols, vp)
		}
		if code, ok := checkFullExitSentinel(term, token, needle); !ok || code != 127 {
			t.Errorf("%d 列上滚时退出码 = (%d, %t)，期望 127", cols, code, ok)
		}
		if term.Viewport() != vp {
			t.Errorf("%d 列读取改变上滚视口", cols)
		}
	}
}

func TestExecutorSentinelLastLineAtExit(t *testing.T) {
	token := strings.Repeat("a", 24)
	needle := "__PLUME_EXIT_" + token + "__:"
	conn, peer := net.Pipe()
	defer peer.Close()
	term, err := mygoterm.New(mygoterm.Options{Conn: conn})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Resize(41, 6)
	term.Feed([]byte(strings.Repeat("line\r\n", 18)))
	term.ScrollToRow(3)
	term.Feed([]byte(needle + "127"))
	if code, ok := checkFullExitSentinel(term, token, needle); ok {
		t.Errorf("未换行且运行中误判退出码 %d", code)
	}
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-term.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("等待连接自然结束超时")
	}
	if code, ok := checkFullExitSentinel(term, token, needle); !ok || code != 127 {
		t.Fatalf("自然退出未换行的退出码 = (%d, %t)，期望 127", code, ok)
	}
}
