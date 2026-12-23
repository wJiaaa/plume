// panel_terminal_sentinel_test.go 验证支持视口行读取的终端在哨兵热轮询时跳过全量 scrollback 导出，并在换行、上滚与退出边界正确回退。
package terminal

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mygoterm "github.com/egoist/mygo/plugins/terminal"

	"plume/internal/core/agent/runtime/bgjobs"
)

type viewportFakePTYTerm struct {
	*fakePTYTerm
	vp           mygoterm.Viewport
	rows         []string
	historyCalls atomic.Int64
	textCalls    atomic.Int64
	rowTextCalls atomic.Int64
}

func newViewportFakePTYTerm(dir string, env map[string]string, cols, rows int) *viewportFakePTYTerm {
	return &viewportFakePTYTerm{
		fakePTYTerm: newFakePTYTerm(dir, env),
		vp: mygoterm.Viewport{
			Rows:     rows,
			Cols:     cols,
			Total:    rows,
			AtBottom: true,
		},
		rows: make([]string, rows),
	}
}

func (f *viewportFakePTYTerm) History() []byte {
	f.historyCalls.Add(1)
	return f.fakePTYTerm.History()
}

func (f *viewportFakePTYTerm) Text() string {
	f.textCalls.Add(1)
	return f.fakePTYTerm.Text()
}

func (f *viewportFakePTYTerm) Viewport() mygoterm.Viewport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.vp
}

func (f *viewportFakePTYTerm) RowText(y int) string {
	f.rowTextCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if y < 0 || y >= len(f.rows) {
		return ""
	}
	return f.rows[y]
}

func (f *viewportFakePTYTerm) SetViewportRows(vp mygoterm.Viewport, rows []string) {
	f.mu.Lock()
	f.vp = vp
	f.rows = append([]string(nil), rows...)
	f.mu.Unlock()
}

func TestExecutorViewportSentinelSkipsFullDumpOnHotTicks(t *testing.T) {
	t.Run("bottom viewport hit never dumps history or full text", func(t *testing.T) {
		var term *viewportFakePTYTerm
		exec := NewExecutorWithOptions(nil, ExecutorOptions{
			PollInterval:  10 * time.Millisecond,
			DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
			CreateTerm: func(dir string, extraEnv map[string]string) (ptyTerm, error) {
				term = newViewportFakePTYTerm(dir, extraEnv, 80, 6)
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
		if term.historyCalls.Load() != 0 {
			t.Fatalf("支持视口读取的终端严禁调用 History()，实际调用 %d 次", term.historyCalls.Load())
		}
		if term.textCalls.Load() != 0 {
			t.Fatalf("视口直接命中时不应导出全量 Text()，实际调用 %d 次", term.textCalls.Load())
		}
		if term.rowTextCalls.Load() == 0 {
			t.Fatal("期望通过 RowText 扫描可见视口行")
		}
	})

	t.Run("narrow wrapped sentinel matches across adjacent viewport rows", func(t *testing.T) {
		var term *viewportFakePTYTerm
		exec := NewExecutorWithOptions(nil, ExecutorOptions{
			PollInterval:  10 * time.Millisecond,
			DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
			CreateTerm: func(dir string, extraEnv map[string]string) (ptyTerm, error) {
				term = newViewportFakePTYTerm(dir, extraEnv, 24, 5)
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
		if term.historyCalls.Load() != 0 || term.textCalls.Load() != 0 {
			t.Fatalf("窄视口折行命中不应回退全量导出：history=%d text=%d", term.historyCalls.Load(), term.textCalls.Load())
		}
	})

	t.Run("closed terminal falls back to Text without History", func(t *testing.T) {
		var term *viewportFakePTYTerm
		exec := NewExecutorWithOptions(nil, ExecutorOptions{
			PollInterval:  200 * time.Millisecond,
			DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
			CreateTerm: func(dir string, extraEnv map[string]string) (ptyTerm, error) {
				term = newViewportFakePTYTerm(dir, extraEnv, 80, 4)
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
		term.AppendOutput("", strings.Repeat("log\n", 10)+"__PLUME_EXIT_"+token+"__:5\n")
		_ = term.Close()
		select {
		case exitRes := <-res.Completion:
			if !exitRes.HasCode || exitRes.ExitCode != 5 {
				t.Fatalf("关闭时 Text() 回退解析异常：%+v", exitRes)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("等待关闭回退哨兵超时")
		}
		if term.historyCalls.Load() != 0 {
			t.Fatalf("关闭回退时仍严禁调用 History()，实际=%d", term.historyCalls.Load())
		}
		if term.textCalls.Load() == 0 {
			t.Fatal("关闭回退时应调用 Text() 检索完整文本")
		}
	})
}
