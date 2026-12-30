package transcript_test

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
)

func manualLookup(failed, done bool) *state.SessionView {
	now := time.Now()
	call := &statetranscript.ToolCallEntry{Id: "help-1", Name: "ui_help", Pending: !done, Done: done, IsError: failed, StartedAt: now}
	msgs := []*statetranscript.ChatMessage{
		{Id: 1, Mine: true, Text: "画一个单位圆", Done: true},
		{Id: 2, Done: done, ToolCalls: []*statetranscript.ToolCallEntry{call}},
	}
	v := &state.SessionView{}
	if done {
		call.FinishedAt = now
		msgs = append(msgs, &statetranscript.ChatMessage{Id: 3, Done: true, Text: "画好了，拖动圆上的点试试。"})
	} else {
		v.Cancel = func() {}
	}
	v.Messages = msgs
	return v
}

func TestManualLookupTakesNoRow(t *testing.T) {
	for _, tc := range []struct {
		name         string
		failed, done bool
		wantRow      bool
	}{
		{"正在查", false, false, false},
		{"查完了", false, true, false},
		{"查失败", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := manualLookup(tc.failed, tc.done)
			rows := 0
			for _, item := range chattranscript.SessionTranscriptItemsCachedForApp(&state.App{}, v, !tc.done, true, false) {
				if item.Kind == statetranscript.ItemToolGroup {
					rows++
				}
			}
			if (rows > 0) != tc.wantRow {
				t.Errorf("工具行数 = %d，应当显示 = %v", rows, tc.wantRow)
			}
			if tc.wantRow {
				return
			}
			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					chattranscript.BuildTranscript(&state.App{}, &chattranscript.Host{}, v)
				})
			}, 720, 320)
			t.Cleanup(tt.Close)
			for range 40 {
				tt.Frame()
				if text := strings.Join(tt.Texts(), "\n"); strings.Contains(text, "ui_help") {
					t.Fatalf("不该露出内部工具名：%q", text)
				}
			}
		})
	}
}

func TestPageBuildingNamedInPlainWords(t *testing.T) {
	call := &statetranscript.ToolCallEntry{Id: "page-1", Name: "preview", Pending: true}
	for running, want := range map[bool]string{true: "正在做页面", false: "做页面"} {
		if got := chattools.FormatToolCallLabel(call, running, ""); got.Verb != want || got.Subject != "" {
			t.Errorf("运行中=%v 时应写 %q，得到 %+v", running, want, got)
		}
	}
}
